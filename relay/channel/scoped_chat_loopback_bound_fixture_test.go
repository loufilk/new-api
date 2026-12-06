//go:build newapi_scoped_chat_transport_qa

package channel

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/internal/paidlanebound"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
)

const (
	scopedChatLoopbackPolicyV1        = "newapi-loopback-native-chat-ascii-v1"
	scopedChatLoopbackModel           = "newapi-loopback-text-v1"
	scopedChatLoopbackGroup           = "newapi-loopback-isolated"
	scopedChatLoopbackQuoteVersion    = 1
	scopedChatLoopbackPolicyRevision  = 1
	scopedChatLoopbackChannel         = 73
	scopedChatLoopbackModelRatio      = 0.5
	scopedChatLoopbackCompletionRatio = 2.0
	scopedChatLoopbackGroupRatio      = 1.0
	scopedChatLoopbackMaxBody         = 384
	scopedChatLoopbackMaxPrompt       = 64
	scopedChatLoopbackMaxOutput       = 32
	// These provider-owned bytes are NOT supplied by the caller or pushed into
	// actual requests. They model the entire billed implicit prompt/framing of
	// this deliberately finite fixture. Each decoded ASCII byte is one unit.
	scopedChatLoopbackInputPrefix    = "fixture-v1:<user>"
	scopedChatLoopbackInputSuffix    = "</user><assistant>"
	scopedChatLoopbackOutputAlphabet = "x"
)

type scopedChatLoopbackWire struct {
	prompt string
	output int
	stream bool
}

// This is the exact finite grammar implemented by the controlled HTTP mock,
// not an approximation to any upstream model's token framing or text tokenizer.
// Only one decoded printable ASCII user string, one integer completion cap,
// and the canonical native stream usage switch are admitted. No delegation,
// SDK login, route preference, real credentials or external request exists.
func parseScopedChatLoopbackWire(raw []byte) (scopedChatLoopbackWire, bool) {
	var zero scopedChatLoopbackWire
	if len(raw) == 0 || len(raw) > scopedChatLoopbackMaxBody {
		return zero, false
	}
	for _, b := range raw {
		if b > 0x7f {
			return zero, false
		}
	}
	value, ok := decodeScopedChatSSEJSON(raw)
	body, object := value.(map[string]any)
	if !ok || !object || !scopedChatSSEFields(body, "model", "messages", "max_completion_tokens", "stream", "stream_options") || body["model"] != scopedChatLoopbackModel {
		return zero, false
	}
	output, ok := scopedChatSSECount(body["max_completion_tokens"])
	if !ok || output <= 0 || output > scopedChatLoopbackMaxOutput {
		return zero, false
	}
	messages, ok := body["messages"].([]any)
	if !ok || len(messages) != 1 {
		return zero, false
	}
	message, ok := messages[0].(map[string]any)
	if !ok || len(message) != 2 || message["role"] != "user" {
		return zero, false
	}
	prompt, ok := message["content"].(string)
	if !ok || len(prompt) == 0 || len(prompt) > scopedChatLoopbackMaxPrompt {
		return zero, false
	}
	for i := range len(prompt) {
		if prompt[i] < 0x20 || prompt[i] > 0x7e {
			return zero, false
		}
	}
	var stream bool
	if value, present := body["stream"]; present {
		stream, ok = value.(bool)
		if !ok {
			return zero, false
		}
	}
	options, present := body["stream_options"]
	if stream {
		fields, ok := options.(map[string]any)
		if !present || !ok || len(fields) != 1 || fields["include_usage"] != true {
			return zero, false
		}
	} else if present {
		return zero, false
	}
	return scopedChatLoopbackWire{prompt: prompt, output: output, stream: stream}, true
}

func (w scopedChatLoopbackWire) inputUnits() int {
	return len(scopedChatLoopbackInputPrefix) + len(w.prompt) + len(scopedChatLoopbackInputSuffix)
}

func (w scopedChatLoopbackWire) outputCeiling() int {
	return w.output * len(scopedChatLoopbackOutputAlphabet)
}

// The qualifier and handler both implement this versioned provider contract;
// a different framing, grammar, output unit or price requires a new policy.
func scopedChatLoopbackPolicyCommitment() [sha256.Size]byte {
	wire := fmt.Sprintf("%s\n%s\n%s\n%d\n%d\n%d\n%d\n%d\n%d\n%g\n%g\n%g\n%s\n%s\n%s",
		scopedChatLoopbackPolicyV1, scopedChatLoopbackModel, scopedChatLoopbackGroup,
		scopedChatLoopbackQuoteVersion, scopedChatLoopbackPolicyRevision, scopedChatLoopbackChannel, scopedChatLoopbackMaxBody,
		scopedChatLoopbackMaxPrompt, scopedChatLoopbackMaxOutput,
		scopedChatLoopbackModelRatio, scopedChatLoopbackCompletionRatio, scopedChatLoopbackGroupRatio,
		scopedChatLoopbackInputPrefix, scopedChatLoopbackInputSuffix, scopedChatLoopbackOutputAlphabet)
	return sha256.Sum256([]byte(wire))
}

type scopedChatLoopbackBoundRecord struct {
	target            paidlanebound.Target
	inputCeiling      int
	outputCeiling     int
	quotedOutputLimit int
}

func (record scopedChatLoopbackBoundRecord) verify(target paidlanebound.Target) (paidlanebound.Coverage, error) {
	// No count or identity is lifted from the offered target. An independently
	// registered request/owner/provisioned TLS endpoint and frozen body/quote
	// are already fixed in this test-only receiver before any CheckHold call.
	if target != record.target || record.inputCeiling <= 0 || record.outputCeiling <= 0 || record.outputCeiling != record.quotedOutputLimit {
		return paidlanebound.Coverage{}, paidlanebound.ErrUnproven
	}
	return paidlanebound.Coverage{
		Target: record.target, MaxBilledInputTokens: record.inputCeiling,
		PlainNativeOpenAIText: true, CoversAllBilledInput: true, EnforcedBilledOutputCap: true, OnlyFrozenTextRatioFees: true,
	}, nil
}

type scopedChatLoopbackFixture struct {
	source  *scopedChatNativeWireSource
	receipt *scopedChatNativeWireReceipt
	mock    *scopedChatLoopbackMock
	server  *httptest.Server
	quote   paidlanequote.Quote
	scope   paidlanebound.Scope
	verify  paidlanebound.Verifier
}

// An integration test must pass the request ID and owner commitment from its
// OWN provisioned authenticated original owner. This test fixture does not
// authenticate, reserve, issue permits or create a financial observer. It
// owns the listener, TLS root, immutable bytes, finite token metering and
// verification scope. Neither URL nor account identity comes from a request.
func newScopedChatLoopbackFixture(t *testing.T, outbound []byte, requestID string, originalOwner [sha256.Size]byte) *scopedChatLoopbackFixture {
	t.Helper()
	// Reject every endpoint-independent binding error before opening a socket.
	// Pin a copy so validation, quote and later handler cannot use different
	// bytes if the caller reuses its original slice after registration.
	require.LessOrEqual(t, len(outbound), scopedChatLoopbackMaxBody)
	frozen := bytes.Clone(outbound)
	wire, qualified := parseScopedChatLoopbackWire(frozen)
	require.True(t, qualified, "fixture must declare precisely one supported native request")
	require.True(t, validScopedChatLoopbackRequestID(requestID), "fixture requires a valid original request identity")
	require.NotEqual(t, [sha256.Size]byte{}, originalOwner)
	expected := scopedChatNativeWireExpectation{scopedChatLoopbackModel, uint64(wire.output), wire.stream}
	require.True(t, validScopedChatNativeWireBody(frozen, expected), "provider grammar must also satisfy the exact wire renderer")
	quote := paidlanequote.Quote{
		Version: scopedChatLoopbackQuoteVersion, Model: scopedChatLoopbackModel, Group: scopedChatLoopbackGroup,
		GroupConfigVersion: scopedChatLoopbackPolicyRevision, ChannelID: scopedChatLoopbackChannel,
		ModelRatio: scopedChatLoopbackModelRatio, CompletionRatio: scopedChatLoopbackCompletionRatio,
		GroupRatio: scopedChatLoopbackGroupRatio, OutputLimit: wire.output, OutboundDigest: sha256.Sum256(frozen),
	}
	_, quoteDigest, err := paidlanequote.Canonical(quote)
	require.NoError(t, err)
	require.Equal(t, quote.OutputLimit, wire.outputCeiling(), "fixture output accounting must enforce the quoted cap")
	certificate := newScopedChatLoopbackTLSCertificate(t)
	require.NotNil(t, certificate.Leaf)

	// Deliberately own the only listener. The general httptest constructor
	// opens a listener before returning and can choose a different address.
	// No server is started until the endpoint-derived scope is complete.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	var server *httptest.Server
	t.Cleanup(func() {
		if server == nil {
			_ = listener.Close()
			return
		}
		server.CloseClientConnections()
		server.Close()
	})
	address, ok := listener.Addr().(*net.TCPAddr)
	require.True(t, ok)
	require.Equal(t, "127.0.0.1", address.IP.String())
	require.Positive(t, address.Port)
	ep := url.URL{Scheme: "https", Host: address.String(), Path: scopedChatNativeWirePath}
	roots := x509.NewCertPool()
	roots.AddCert(certificate.Leaf)
	source := &scopedChatNativeWireSource{policy: scopedChatNativeFixtureTarget{endpoint: ep, roots: roots}}
	receipt, err := source.prepareWire(frozen, expected)
	require.NoError(t, err)
	require.Equal(t, quote.OutboundDigest, receipt.digest)
	// Scope commits to this ephemeral TLS deployment, not merely a host label
	// or the same address after a restart, and separately to the exact policy.
	route := sha256.Sum256([]byte(fmt.Sprintf("%s\n%s\n%x", scopedChatLoopbackPolicyV1, ep.String(), sha256.Sum256(certificate.Leaf.Raw))))
	scope := paidlanebound.Scope{RequestID: requestID, OwnerCommitment: originalOwner,
		RouteAccountCommitment: route, BillingPolicyCommitment: scopedChatLoopbackPolicyCommitment()}
	record := scopedChatLoopbackBoundRecord{
		target:       paidlanebound.Target{Scope: scope, QuoteDigest: quoteDigest, OutboundDigest: receipt.digest},
		inputCeiling: wire.inputUnits(), outputCeiling: wire.outputCeiling(), quotedOutputLimit: quote.OutputLimit,
	}
	_, err = paidlanebound.MinimumHold(scope, quote, frozen, record.verify)
	require.NoError(t, err, "fixture must qualify its fully registered bound before serving")

	mock := &scopedChatLoopbackMock{host: ep.Host, body: frozen}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	server = &httptest.Server{
		Listener: listener,
		TLS:      &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}, NextProtos: []string{"http/1.1"}},
		Config: &http.Server{Handler: mock, Protocols: protocols, MaxHeaderBytes: 8 << 10,
			ReadHeaderTimeout: time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: time.Second},
	}
	server.Config.SetKeepAlivesEnabled(false)
	server.StartTLS()
	require.Equal(t, ep.String(), server.URL+scopedChatNativeWirePath)
	require.Equal(t, certificate.Leaf.Raw, server.Certificate().Raw)
	return &scopedChatLoopbackFixture{source: source, receipt: receipt, mock: mock, server: server, quote: quote, scope: scope, verify: record.verify}
}

func validScopedChatLoopbackRequestID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if c != '-' && c != '_' && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// httptest's default certificate is shared between servers. Generate a private
// root/leaf for each fixture so an ephemeral port reuse cannot recover the old
// route commitment or TLS trust, even within this isolated harness.
func newScopedChatLoopbackTLSCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(raw)
	require.NoError(t, err)
	return tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: private, Leaf: leaf}
}

type scopedChatLoopbackMock struct {
	host               string
	body               []byte
	received, billable atomic.Int64
}

func (m *scopedChatLoopbackMock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.received.Add(1)
	if r.TLS == nil || r.Host != m.host || r.Method != http.MethodPost || r.ProtoMajor != 1 || r.URL.Path != scopedChatNativeWirePath ||
		r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.Body == nil || r.ContentLength <= 0 || r.ContentLength > scopedChatLoopbackMaxBody ||
		r.Header.Get("Content-Type") != "application/json" || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Authorization")) != 0 ||
		scopedChatNativeHasContentEncoding(r.Header) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, scopedChatLoopbackMaxBody+1))
	if err != nil || int64(len(raw)) != r.ContentLength || !bytes.Equal(raw, m.body) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	wire, ok := parseScopedChatLoopbackWire(raw)
	accept := "application/json"
	if wire.stream {
		accept = "text/event-stream"
	}
	if !ok || len(r.Header.Values("Accept")) != 1 || r.Header.Get("Accept") != accept {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// Accounting mirrors the actual bytes emitted by the fixture, including
	// all implicit frames. There are no hidden reasoning/cache/tools/extra fees.
	// Do not deduplicate repeats in the provider; this counter exposes them.
	answer := strings.Repeat(scopedChatLoopbackOutputAlphabet, wire.output)
	usage := map[string]int{"prompt_tokens": wire.inputUnits(), "completion_tokens": len(answer), "total_tokens": wire.inputUnits() + len(answer)}
	m.billable.Add(1)
	w.Header().Set("Content-Type", accept)
	const resultID = "chatcmpl-loopback-native-v1"
	if !wire.stream {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": resultID, "object": "chat.completion", "model": scopedChatLoopbackModel, "created": 17,
			"choices": []any{map[string]any{"index": 0, "message": map[string]string{"role": "assistant", "content": answer}, "finish_reason": "stop"}},
			"usage":   usage,
		})
		return
	}
	frame := func(choices []any, usage any) {
		payload, _ := json.Marshal(map[string]any{"id": resultID, "object": "chat.completion.chunk", "model": scopedChatLoopbackModel, "created": 17, "choices": choices, "usage": usage})
		_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
	}
	choice := func(delta map[string]string, finish any) []any {
		return []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}
	}
	frame(choice(map[string]string{"role": "assistant"}, nil), nil)
	frame(choice(map[string]string{"content": answer}, nil), nil)
	frame(choice(map[string]string{}, "stop"), nil)
	frame([]any{}, usage)
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}
