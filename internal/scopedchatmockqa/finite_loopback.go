//go:build scoped_chat_original_pg_qa

// Package scopedchatmockqa implements the single canonical buffered case of
// the audited finite loopback mock, enabled only for explicitly tagged QA.
// It is not a model tokenizer, production provider or authority issuer.
package scopedchatmockqa

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/internal/paidlanebound"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
)

const (
	Model         = "newapi-loopback-text-v1"
	Group         = "newapi-loopback-isolated"
	PolicyVersion = 1
	Channel       = 73
	OutputLimit   = 12
	Wire          = `{"model":"newapi-loopback-text-v1","messages":[{"role":"user","content":"fixture text"}],"max_completion_tokens":12}`
	meteredPrompt = "fixture-v1:<user>" + "fixture text" + "</user><assistant>"
	meteredOutput = "xxxxxxxxxxxx"
)

var errFixture = errors.New("finite scoped Chat QA loopback contract refused")

// Plan is opaque and independently pinned to this fixture's exact owner,
// request, wire, price, and privately allocated endpoint. Only the tagged
// owned transport can send this fixed request; callers cannot supply a URL,
// HTTP client, body, usage, or alternate account data.
type Plan struct{ state *planState }
type planState struct {
	listener    net.Listener
	certificate tls.Certificate
	leaf        *x509.Certificate
	endpoint    string
	sent        atomic.Bool
	requests    atomic.Int32
	stop        func() bool
	ctx         context.Context
	closed      atomic.Bool
	target      paidlanebound.Target
	quote       paidlanequote.Quote
	urlDigest   [sha256.Size]byte
}

// Pin reserves a loopback socket and creates an ephemeral certificate identity
// but never starts serving it. The isolated PG Claim fixture must never send.
// The caller supplies an owner hash independently derived from its own original
// paid wallet and finite Key, not a verifier's result.
func Pin(ctx context.Context, requestID string, owner [sha256.Size]byte) (*Plan, error) {
	if ctx == nil || ctx.Err() != nil || owner == [sha256.Size]byte{} || !validID(requestID) {
		return nil, errFixture
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, errFixture
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "scoped-original-qa"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Minute), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, priv)
	if err != nil {
		return nil, errFixture
	}
	cfg := net.ListenConfig{}
	listener, err := cfg.Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errFixture
	}
	fail := func() (*Plan, error) { _ = listener.Close(); return nil, errFixture }
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok || addr.IP.String() != "127.0.0.1" || addr.Port <= 0 || ctx.Err() != nil {
		return fail()
	}
	endpoint := (&url.URL{Scheme: "https", Host: addr.String(), Path: "/v1/chat/completions"}).String()
	quote := paidlanequote.Quote{Version: 1, Model: Model, Group: Group, GroupConfigVersion: PolicyVersion, ChannelID: Channel,
		ModelRatio: .5, CompletionRatio: 2, GroupRatio: 1, OutputLimit: OutputLimit, OutboundDigest: sha256.Sum256([]byte(Wire))}
	_, qhash, err := paidlanequote.Canonical(quote)
	if err != nil || len(meteredOutput) != quote.OutputLimit {
		return fail()
	}
	route := sha256.Sum256([]byte(fmt.Sprintf("%s\n%x", endpoint, sha256.Sum256(der))))
	policy := sha256.Sum256([]byte(fmt.Sprintf("newapi-loopback-native-chat-ascii-v1/canonical-buffered\n%d\n%x\n%s\n%s", PolicyVersion, qhash, meteredPrompt, meteredOutput)))
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return fail()
	}
	s := &planState{listener: listener, certificate: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, leaf: leaf, endpoint: endpoint, ctx: ctx, quote: quote, urlDigest: sha256.Sum256([]byte("POST\n" + endpoint)),
		target: paidlanebound.Target{Scope: paidlanebound.Scope{RequestID: requestID, OwnerCommitment: owner, RouteAccountCommitment: route,
			BillingPolicyCommitment: policy}, QuoteDigest: qhash, OutboundDigest: quote.OutboundDigest}}
	s.stop = context.AfterFunc(ctx, func() { _ = listener.Close() })
	return &Plan{state: s}, nil
}

func (p *Plan) Close() {
	if p != nil && p.state != nil && p.state.closed.CompareAndSwap(false, true) {
		p.state.stop()
		_ = p.state.listener.Close()
	}
}

func (p *Plan) Bind(held int, requestID string, owner [sha256.Size]byte, body []byte) (paidlanequote.Quote, [sha256.Size]byte, error) {
	if p == nil || p.state == nil || p.state.ctx.Err() != nil || p.state.closed.Load() || !bytes.Equal(body, []byte(Wire)) {
		return paidlanequote.Quote{}, [sha256.Size]byte{}, errFixture
	}
	s := p.state
	scope := s.target.Scope
	scope.RequestID, scope.OwnerCommitment = requestID, owner
	verify := func(target paidlanebound.Target) (paidlanebound.Coverage, error) {
		if target != s.target || s.ctx.Err() != nil || s.closed.Load() {
			return paidlanebound.Coverage{}, paidlanebound.ErrUnproven
		}
		return paidlanebound.Coverage{Target: s.target, MaxBilledInputTokens: len(meteredPrompt), PlainNativeOpenAIText: true, CoversAllBilledInput: true,
			EnforcedBilledOutputCap: len(meteredOutput) == s.quote.OutputLimit, OnlyFrozenTextRatioFees: true}, nil
	}
	if err := paidlanebound.CheckHold(held, scope, s.quote, body, verify); err != nil {
		return paidlanequote.Quote{}, [sha256.Size]byte{}, err
	}
	return s.quote, s.urlDigest, nil
}

func validID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, b := range []byte(s) {
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-' || b == '_') {
			return false
		}
	}
	return true
}
