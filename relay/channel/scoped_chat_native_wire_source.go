package channel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
)

const (
	scopedChatNativeWireHost = "api.openai.com"
	scopedChatNativeWirePath = "/v1/chat/completions"
)

var errScopedChatNativeWireUnqualified = errors.New("scoped Chat native wire candidate is unqualified")

// The only non-test policy implementation returns a code-owned literal target.
// There is no constructor that takes a URL, client, caller headers, or setting.
type scopedChatNativeTargetPolicy interface {
	scopedChatNativeTarget() (url.URL, *x509.CertPool)
}

type scopedChatNativeOpenAITarget struct{}

func (scopedChatNativeOpenAITarget) scopedChatNativeTarget() (url.URL, *x509.CertPool) {
	return url.URL{Scheme: "https", Host: scopedChatNativeWireHost, Path: scopedChatNativeWirePath}, nil
}

// This source owns a frozen wire candidate, not send authority. Only the
// private one-shot attempt consumes its prepared bytes; no public route is
// wired. The source pointer is its private issuer identity; a copy or another
// source cannot render the receipt.
type scopedChatNativeWireSource struct {
	policy scopedChatNativeTargetPolicy
}

func newScopedChatNativeWireSource() *scopedChatNativeWireSource {
	return &scopedChatNativeWireSource{policy: scopedChatNativeOpenAITarget{}}
}

type scopedChatNativeWireExpectation struct {
	model     string
	outputCap uint64
	stream    bool
}

type scopedChatNativeWireReceipt struct {
	issuer   *scopedChatNativeWireSource
	target   string
	expected scopedChatNativeWireExpectation
	decoded  []byte
	digest   [sha256.Size]byte
}

func (s *scopedChatNativeWireSource) target() (url.URL, *x509.CertPool, error) {
	if s == nil || s.policy == nil {
		return url.URL{}, nil, errScopedChatNativeWireUnqualified
	}
	target, roots := s.policy.scopedChatNativeTarget()
	if target != (url.URL{Scheme: "https", Host: target.Host, Path: scopedChatNativeWirePath}) || target.Host == "" {
		return url.URL{}, nil, errScopedChatNativeWireUnqualified
	}
	// A zero-option normal CA policy is only for the literal built-in host.
	// A separate _test.go-only loopback-TLS constructor supplies fixture roots.
	// This does not express or verify any runtime capsule or egress policy.
	if roots == nil {
		if target.Host != scopedChatNativeWireHost {
			return url.URL{}, nil, errScopedChatNativeWireUnqualified
		}
	} else {
		host, port, splitErr := net.SplitHostPort(target.Host)
		number, portErr := strconv.ParseUint(port, 10, 16)
		if splitErr != nil || host != "127.0.0.1" || portErr != nil || number == 0 ||
			port != strconv.FormatUint(number, 10) || target.Host != net.JoinHostPort(host, port) {
			return url.URL{}, nil, errScopedChatNativeWireUnqualified
		}
	}
	return target, roots, nil
}

// newDirectClient constructs its own restricted, unshared client rather than
// accepting a proxy-setting boolean or inspecting arbitrary RoundTrippers.
// In particular, cloning the existing "direct" client would retain
// ProxyFromEnvironment. Only the private one-shot attempt consumes this client;
// constructing it neither opens a connection nor authorizes future I/O.
func (s *scopedChatNativeWireSource) newDirectClient() (*http.Client, error) {
	_, roots, err := s.target()
	if err != nil {
		return nil, err
	}
	if roots != nil {
		roots = roots.Clone()
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		// Proxy is deliberately nil, not a function reading process env.
		DialContext:         dialer.DialContext,
		Protocols:           protocols,
		TLSHandshakeTimeout: 10 * time.Second,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
	}
	return &http.Client{
		Transport:     transport,
		CheckRedirect: keepUpstreamRedirectResponse,
	}, nil
}

func validScopedChatNativeWireBody(data []byte, expected scopedChatNativeWireExpectation) bool {
	if len(data) == 0 || len(data) > service.MaxScopedTextIngressBytes || expected.model == "" ||
		expected.outputCap == 0 || expected.outputCap > uint64(common.MaxRequestTokens) {
		return false
	}
	// The strict token walk precedes typed decode: duplicate/ambiguous fields,
	// unknown control keys, non-text content and invalid caps cannot be erased
	// by a JSON DTO decoder and thereby acquire proof.
	if service.ValidateScopedTextIngressShape(data, types.RelayFormatOpenAI) != nil {
		return false
	}
	var wire struct {
		Model               string  `json:"model"`
		MaxTokens           *uint64 `json:"max_tokens"`
		MaxCompletionTokens *uint64 `json:"max_completion_tokens"`
		Stream              bool    `json:"stream"`
	}
	if json.Unmarshal(data, &wire) != nil || wire.Model != expected.model || wire.Stream != expected.stream ||
		(wire.MaxTokens == nil) == (wire.MaxCompletionTokens == nil) {
		return false
	}
	cap := wire.MaxTokens
	if cap == nil {
		cap = wire.MaxCompletionTokens
	}
	return *cap == expected.outputCap
}

// prepareWire preserves exactly the already-rendered decoded JSON bytes.
// Matching expectation records only bounded shape/model/cap/stream; it is not
// original ingress, immutable pricing, an attempt, a hold or a send permit.
func (s *scopedChatNativeWireSource) prepareWire(data []byte, expected scopedChatNativeWireExpectation) (*scopedChatNativeWireReceipt, error) {
	target, _, err := s.target()
	if err != nil || len(data) == 0 || len(data) > service.MaxScopedTextIngressBytes {
		return nil, errScopedChatNativeWireUnqualified
	}
	owned := bytes.Clone(data)
	if !validScopedChatNativeWireBody(owned, expected) {
		return nil, errScopedChatNativeWireUnqualified
	}
	return &scopedChatNativeWireReceipt{
		issuer: s, target: target.String(), expected: expected,
		decoded: owned, digest: sha256.Sum256(owned),
	}, nil
}

// renderRequest is an owned rendering check. The rendered object is not
// a transport authorization: the private selected sender must keep it private,
// supply authenticated selected/attempt/original-hold proof, then validate the
// actual wire immediately before its owned send. It must not return this
// request to the generic sender or assume no post-render mutation.
func (s *scopedChatNativeWireSource) renderRequest(ctx context.Context, receipt *scopedChatNativeWireReceipt, expected scopedChatNativeWireExpectation) (*http.Request, error) {
	if ctx == nil || ctx.Err() != nil || receipt == nil || receipt.issuer != s || receipt.expected != expected ||
		len(receipt.decoded) == 0 || len(receipt.decoded) > service.MaxScopedTextIngressBytes {
		return nil, errScopedChatNativeWireUnqualified
	}
	target, _, err := s.target()
	if err != nil || receipt.target != target.String() {
		return nil, errScopedChatNativeWireUnqualified
	}
	// Render from a detached copy of the exact checked bytes, not a separately
	// supplied GetBody callback, a DTO re-marshal, or the shared input reader.
	owned := bytes.Clone(receipt.decoded)
	if receipt.digest != sha256.Sum256(owned) || !validScopedChatNativeWireBody(owned, expected) {
		return nil, errScopedChatNativeWireUnqualified
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), io.NopCloser(bytes.NewReader(owned)))
	if err != nil || req.URL == nil || *req.URL != target || req.Method != http.MethodPost {
		return nil, errScopedChatNativeWireUnqualified
	}
	req.ContentLength = int64(len(owned))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if expected.stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	// Never expose body replay or caller-supplied idempotency headers in this
	// candidate. Transport/application retry/delivery semantics still need
	// qualification at the actual isolated selected sender.
	return req, nil
}
