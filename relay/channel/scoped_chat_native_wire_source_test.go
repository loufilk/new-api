package channel

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/require"
)

const scopedChatNativeFixtureBody = `{"model":"gpt-4.1","messages":[{"role":"user","content":"https://invalid.example/synthetic-plain-text"}],"max_tokens":24}`
const scopedChatNativeFixtureStream = `{"model":"gpt-4.1","messages":[{"role":"user","content":[{"type":"text","text":"fixture"}]}],"max_completion_tokens":24,"stream":true,"stream_options":{"include_usage":true}}`

func TestScopedChatNativeWireSourceConstructionOwnsDirectNoRedirectClient(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:3128")
	t.Setenv("https_proxy", "http://127.0.0.1:3129")
	source := newScopedChatNativeWireSource()
	target, roots, err := source.target()
	require.NoError(t, err)
	require.Nil(t, roots)
	require.Equal(t, "https://api.openai.com/v1/chat/completions", target.String())

	client, err := source.newDirectClient()
	require.NoError(t, err)
	require.NotSame(t, http.DefaultClient, client)
	transport, ok := client.Transport.(*http.Transport)
	require.True(t, ok)
	require.NotSame(t, http.DefaultTransport, transport)
	require.Nil(t, transport.Proxy)
	require.Nil(t, transport.Dial)
	require.Nil(t, transport.DialTLS)
	require.Nil(t, transport.DialTLSContext)
	require.NotNil(t, transport.DialContext)
	require.Nil(t, transport.TLSClientConfig.RootCAs)
	require.False(t, transport.TLSClientConfig.InsecureSkipVerify)
	require.Equal(t, uint16(tls.VersionTLS12), transport.TLSClientConfig.MinVersion)
	require.True(t, transport.Protocols.HTTP1())
	require.False(t, transport.Protocols.HTTP2())
	require.False(t, transport.Protocols.UnencryptedHTTP2())
	require.False(t, transport.ForceAttemptHTTP2)
	require.Nil(t, client.Jar)
	require.NotNil(t, client.CheckRedirect)
	// Call only the redirect decision, never Client.Do, a listener, or a dialer.
	redirect := &http.Request{URL: &url.URL{Scheme: "https", Host: "invalid.example"}}
	require.ErrorIs(t, client.CheckRedirect(redirect, []*http.Request{{Method: http.MethodPost}}), http.ErrUseLastResponse)
	next, err := source.newDirectClient()
	require.NoError(t, err)
	require.NotSame(t, client.Transport, next.Transport)
}

func TestScopedChatNativeWireSourceRendersExactOwnedCanonicalRequest(t *testing.T) {
	source := newScopedChatNativeWireSource()
	for _, input := range []struct {
		body, accept string
		stream       bool
	}{
		{"  " + scopedChatNativeFixtureBody + "\n", "application/json", false},
		{scopedChatNativeFixtureStream, "text/event-stream", true},
	} {
		expected := scopedChatNativeWireExpectation{"gpt-4.1", 24, input.stream}
		caller := []byte(input.body)
		receipt, err := source.prepareWire(caller, expected)
		require.NoError(t, err)
		require.Equal(t, sha256.Sum256([]byte(input.body)), receipt.digest)
		caller[0] = 'x'
		ctx, cancel := context.WithCancel(context.Background())
		req, err := source.renderRequest(ctx, receipt, expected)
		require.NoError(t, err)
		require.Equal(t, ctx, req.Context())
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "https://api.openai.com/v1/chat/completions", req.URL.String())
		require.Equal(t, "api.openai.com", req.Host)
		require.Equal(t, http.Header{"Content-Type": {"application/json"}, "Accept": {input.accept}}, req.Header)
		require.Nil(t, req.GetBody)
		require.Equal(t, int64(len(input.body)), req.ContentLength)

		// The concrete outgoing reader is a separate bounded copy. Even internal
		// fixture-side corruption after rendering cannot modify that reader.
		receipt.decoded[0] = 'z'
		encoded, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		require.NoError(t, req.Body.Close())
		require.Equal(t, input.body, string(encoded))
		_, err = source.renderRequest(ctx, receipt, expected)
		require.ErrorIs(t, err, errScopedChatNativeWireUnqualified)
		cancel()
	}
}

func TestScopedChatNativeWireSourceRejectsUnsupportedFinalShape(t *testing.T) {
	source := newScopedChatNativeWireSource()
	expected := scopedChatNativeWireExpectation{"gpt-4.1", 24, false}
	for _, body := range []string{
		"",
		strings.Repeat("x", service.MaxScopedTextIngressBytes+1),
		strings.Replace(scopedChatNativeFixtureBody, "gpt-4.1", "gpt-4o", 1),
		strings.Replace(scopedChatNativeFixtureBody, "24", "25", 1),
		strings.Replace(scopedChatNativeFixtureBody, "24", "0", 1),
		strings.Replace(scopedChatNativeFixtureBody, "24", "24.0", 1),
		strings.Replace(scopedChatNativeFixtureBody, `,"max_tokens":24`, "", 1),
		strings.Replace(scopedChatNativeFixtureBody, `"model"`, `"model":"gpt-4.1","Model"`, 1),
		strings.Replace(scopedChatNativeFixtureBody, `"model"`, `"model":"gpt-4.1","\u006dodel"`, 1),
		strings.Replace(scopedChatNativeFixtureBody, `"max_tokens"`, `"max_completion_tokens":24,"max_tokens"`, 1),
		strings.Replace(scopedChatNativeFixtureBody, `"max_tokens"`, `"Max_Tokens"`, 1),
		strings.Replace(scopedChatNativeFixtureBody, `"max_tokens"`, `"tool_choice":"auto","max_tokens"`, 1),
		strings.Replace(scopedChatNativeFixtureBody, `"max_tokens"`, `"reasoning_effort":"high","max_tokens"`, 1),
		strings.Replace(scopedChatNativeFixtureBody, `"max_tokens"`, `"stream":true,"max_tokens"`, 1),
		strings.Replace(scopedChatNativeFixtureBody, `"max_tokens"`, `"n":1,"max_tokens"`, 1),
		strings.Replace(scopedChatNativeFixtureBody, `"https://invalid.example/synthetic-plain-text"`, `[{"type":"image_url","image_url":{"url":"https://invalid.example/synthetic.png"}}]`, 1),
		scopedChatNativeFixtureBody + "{}",
	} {
		receipt, err := source.prepareWire([]byte(body), expected)
		require.Nil(t, receipt)
		require.ErrorIs(t, err, errScopedChatNativeWireUnqualified)
	}
	for _, want := range []scopedChatNativeWireExpectation{
		{"", 24, false}, {"gpt-4.1", 0, false}, {"gpt-4.1", uint64(common.MaxRequestTokens) + 1, false},
	} {
		receipt, err := source.prepareWire([]byte(scopedChatNativeFixtureBody), want)
		require.Nil(t, receipt)
		require.ErrorIs(t, err, errScopedChatNativeWireUnqualified)
	}
}

func TestScopedChatNativeWireSourceMatchesCapValueAcrossCanonicalFields(t *testing.T) {
	source := newScopedChatNativeWireSource()
	expected := scopedChatNativeWireExpectation{"gpt-4.1", 24, false}
	body := []byte(strings.Replace(scopedChatNativeFixtureBody, "max_tokens", "max_completion_tokens", 1))
	receipt, err := source.prepareWire(body, expected)
	require.NoError(t, err)
	req, err := source.renderRequest(context.Background(), receipt, expected)
	require.NoError(t, err)
	got, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.NoError(t, req.Body.Close())
	require.Equal(t, body, got, "the proof compares cap value but never rewrites the rendered cap field")
}

func TestScopedChatNativeWireSourceRejectsUnownedOrCorruptReceipt(t *testing.T) {
	source := newScopedChatNativeWireSource()
	expected := scopedChatNativeWireExpectation{"gpt-4.1", 24, false}
	receipt, err := source.prepareWire([]byte(scopedChatNativeFixtureBody), expected)
	require.NoError(t, err)
	tests := []struct {
		name   string
		mutate func(*scopedChatNativeWireReceipt)
	}{
		{"issuer", func(r *scopedChatNativeWireReceipt) { r.issuer = newScopedChatNativeWireSource() }},
		{"target", func(r *scopedChatNativeWireReceipt) { r.target += "?client=x" }},
		{"digest", func(r *scopedChatNativeWireReceipt) { r.digest[0] ^= 1 }},
		{"truncated bytes", func(r *scopedChatNativeWireReceipt) { r.decoded = r.decoded[1:] }},
		{"cap", func(r *scopedChatNativeWireReceipt) { r.expected.outputCap++ }},
		{"checksum changed with invalid body", func(r *scopedChatNativeWireReceipt) {
			r.decoded = []byte(`{"model":"gpt-4.1","max_tokens":24}`)
			r.digest = sha256.Sum256(r.decoded)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mutated := *receipt
			tc.mutate(&mutated)
			req, err := source.renderRequest(context.Background(), &mutated, expected)
			require.Nil(t, req)
			require.ErrorIs(t, err, errScopedChatNativeWireUnqualified)
		})
	}
	for _, invalid := range []*scopedChatNativeWireReceipt{nil, {}} {
		req, err := source.renderRequest(context.Background(), invalid, expected)
		require.Nil(t, req)
		require.ErrorIs(t, err, errScopedChatNativeWireUnqualified)
	}
	mistyped := *source
	for _, foreign := range []*scopedChatNativeWireSource{nil, {}, &mistyped, newScopedChatNativeWireSource()} {
		req, err := foreign.renderRequest(context.Background(), receipt, expected)
		require.Nil(t, req)
		require.ErrorIs(t, err, errScopedChatNativeWireUnqualified)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, invalidContext := range []context.Context{nil, ctx} {
		_, err := source.renderRequest(invalidContext, receipt, expected)
		require.ErrorIs(t, err, errScopedChatNativeWireUnqualified)
	}
}

// This entire constructor and policy exist only in _test.go. Creating the
// synthetic CA below does not start a service, listener, client or dialer.
type scopedChatNativeFixtureTarget struct {
	endpoint url.URL
	roots    *x509.CertPool
}

func (f scopedChatNativeFixtureTarget) scopedChatNativeTarget() (url.URL, *x509.CertPool) {
	return f.endpoint, f.roots
}

func scopedChatNativeFixtureTLSRoots(t *testing.T) *x509.CertPool {
	t.Helper()
	secret := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{32}, ed25519.SeedSize))
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "synthetic Chat wire source CA"},
		NotBefore: time.Unix(0, 0), NotAfter: time.Unix(1<<31, 0),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	encoded, err := x509.CreateCertificate(rand.Reader, template, template, secret.Public(), secret)
	require.NoError(t, err)
	certificate, err := x509.ParseCertificate(encoded)
	require.NoError(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(certificate)
	return roots
}

func TestScopedChatNativeWireSourceFixtureTLSNeverCrossesProduction(t *testing.T) {
	roots := scopedChatNativeFixtureTLSRoots(t)
	literal := url.URL{Scheme: "https", Host: "127.0.0.1:18443", Path: scopedChatNativeWirePath}
	fixture := &scopedChatNativeWireSource{policy: scopedChatNativeFixtureTarget{literal, roots}}
	production := newScopedChatNativeWireSource()
	expected := scopedChatNativeWireExpectation{"gpt-4.1", 24, false}
	fixtureReceipt, err := fixture.prepareWire([]byte(scopedChatNativeFixtureBody), expected)
	require.NoError(t, err)
	productionReceipt, err := production.prepareWire([]byte(scopedChatNativeFixtureBody), expected)
	require.NoError(t, err)
	require.NotEqual(t, fixtureReceipt.target, productionReceipt.target)
	for _, pair := range []struct {
		source  *scopedChatNativeWireSource
		receipt *scopedChatNativeWireReceipt
	}{{fixture, productionReceipt}, {production, fixtureReceipt}} {
		req, err := pair.source.renderRequest(context.Background(), pair.receipt, expected)
		require.Nil(t, req)
		require.ErrorIs(t, err, errScopedChatNativeWireUnqualified)
	}
	req, err := fixture.renderRequest(context.Background(), fixtureReceipt, expected)
	require.NoError(t, err)
	require.Equal(t, literal.String(), req.URL.String())
	require.NoError(t, req.Body.Close())

	client, err := fixture.newDirectClient()
	require.NoError(t, err)
	tr, ok := client.Transport.(*http.Transport)
	require.True(t, ok)
	require.NotNil(t, tr.TLSClientConfig.RootCAs)
	require.NotSame(t, roots, tr.TLSClientConfig.RootCAs)
	require.True(t, roots.Equal(tr.TLSClientConfig.RootCAs))
	require.False(t, tr.TLSClientConfig.InsecureSkipVerify)
	require.Nil(t, tr.Proxy)
}

func TestScopedChatNativeWireSourceRejectsNoncanonicalTargets(t *testing.T) {
	roots := scopedChatNativeFixtureTLSRoots(t)
	for _, bad := range []string{
		"http://127.0.0.1:443/v1/chat/completions",
		"https://localhost:443/v1/chat/completions",
		"https://[::1]:443/v1/chat/completions",
		"https://127.0.0.2:443/v1/chat/completions",
		"https://127.0.0.1:0/v1/chat/completions",
		"https://127.0.0.1:0443/v1/chat/completions",
		"https://127.0.0.1:65536/v1/chat/completions",
		"https://127.0.0.1/v1/chat/completions",
		"https://api.openai.com/v1/chat/completions",
		"https://127.0.0.1:443/v1/chat/completions?",
		"https://127.0.0.1:443/v1/chat/completions?override=1",
		"https://127.0.0.1:443/v1/chat/completions#fragment",
		"https://127.0.0.1:443/v1/chat/%63ompletions",
		"https://127.0.0.1:443/v1/responses",
		"https://synthetic@127.0.0.1:443/v1/chat/completions",
	} {
		parsed, err := url.Parse(bad)
		require.NoError(t, err)
		source := &scopedChatNativeWireSource{policy: scopedChatNativeFixtureTarget{*parsed, roots}}
		_, err = source.newDirectClient()
		require.ErrorIs(t, err, errScopedChatNativeWireUnqualified)
	}
	// Go's URL parser rejects bracketed IPv4 before it reaches the policy;
	// still exercise the policy with a directly constructed malformed URL.
	malformed := url.URL{Scheme: "https", Host: "[127.0.0.1]:443", Path: scopedChatNativeWirePath}
	source := &scopedChatNativeWireSource{policy: scopedChatNativeFixtureTarget{malformed, roots}}
	_, err := source.newDirectClient()
	require.ErrorIs(t, err, errScopedChatNativeWireUnqualified)
	for _, host := range []string{"", "API.OPENAI.COM", "api.openai.com:443", "127.0.0.1:443", "api.openai.com.invalid"} {
		ep := url.URL{Scheme: "https", Host: host, Path: scopedChatNativeWirePath}
		source := &scopedChatNativeWireSource{policy: scopedChatNativeFixtureTarget{ep, nil}}
		_, err := source.newDirectClient()
		require.ErrorIs(t, err, errScopedChatNativeWireUnqualified)
	}
}

func TestScopedChatNativeWireSourceBudgetEdge(t *testing.T) {
	expected := scopedChatNativeWireExpectation{"gpt-4.1", 24, false}
	base := []byte(scopedChatNativeFixtureBody)
	atLimit := append(slices.Clone(base), bytes.Repeat([]byte{' '}, service.MaxScopedTextIngressBytes-len(base))...)
	require.Len(t, atLimit, service.MaxScopedTextIngressBytes)
	source := newScopedChatNativeWireSource()
	receipt, err := source.prepareWire(atLimit, expected)
	require.NoError(t, err)
	req, err := source.renderRequest(context.Background(), receipt, expected)
	require.NoError(t, err)
	got, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.NoError(t, req.Body.Close())
	require.Equal(t, atLimit, got)
	_, err = source.prepareWire(append(atLimit, ' '), expected)
	require.ErrorIs(t, err, errScopedChatNativeWireUnqualified)
}
