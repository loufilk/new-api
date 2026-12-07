//go:build scoped_chat_original_pg_qa

package scopedchatmockqa

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"sync/atomic"
	"time"
)

// Permit is only a tagged test-composition seam. The ledger adapter passes its
// actual committed claim, and later checks that exact same claim identity.
// Implementing this interface cannot mint a model-side terminal or money owner.
type Permit interface {
	Consume(context.Context, [sha256.Size]byte, [sha256.Size]byte) error
}

// Terminal can only be created by the fixed plan's complete owned HTTP receive.
// It exposes neither the response bytes nor an API accepting caller usage.
type Terminal struct{ state *terminalState }

type terminalState struct {
	plan   *planState
	ctx    context.Context
	permit Permit
	digest [sha256.Size]byte
	taken  atomic.Bool
}

func (*Terminal) String() string               { return "[scoped Chat QA owned terminal]" }
func (t *Terminal) GoString() string           { return t.String() }
func (t *Terminal) Format(s fmt.State, _ rune) { _, _ = s.Write([]byte(t.String())) }

func pointer(v any) bool {
	r := reflect.ValueOf(v)
	return r.IsValid() && r.Kind() == reflect.Pointer && !r.IsNil()
}

// Take verifies the exact receiver, invocation and consumed claim. The returned
// facts are not a general capability: callers cannot create a Terminal or bind
// an old response to another claim. A foreign attempt does not burn this one.
func (t *Terminal) Take(ctx context.Context, plan *Plan, permit Permit) ([sha256.Size]byte, int, int, bool) {
	if t == nil || t.state == nil || plan == nil || plan.state == nil {
		return [sha256.Size]byte{}, 0, 0, false
	}
	s := t.state
	if s.plan != plan.state || !pointer(ctx) || s.ctx != ctx || ctx.Err() != nil || !pointer(permit) || !pointer(s.permit) || s.permit != permit ||
		plan.state.closed.Load() || plan.state.ctx != ctx || plan.state.requests.Load() != 1 || !s.taken.CompareAndSwap(false, true) {
		return [sha256.Size]byte{}, 0, 0, false
	}
	return s.digest, len(meteredPrompt), len(meteredOutput), true
}

// SendOwned is absent from ordinary builds. It sends only the fixed canonical
// fixture to its own ephemeral TLS loopback listener, after the actual claim
// permits precisely that body/target. No injected client, proxy, redirect,
// credentials, retry, hostname, provider or arbitrary body is accepted.
func (p *Plan) SendOwned(ctx context.Context, permit Permit) (*Terminal, error) {
	if p == nil || p.state == nil || !pointer(ctx) || p.state.ctx != ctx || ctx.Err() != nil || !pointer(permit) || p.state.closed.Load() {
		return nil, errFixture
	}
	s := p.state
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > time.Minute || !s.sent.CompareAndSwap(false, true) {
		return nil, errFixture
	}
	if err := permit.Consume(ctx, s.quote.OutboundDigest, s.urlDigest); err != nil || ctx.Err() != nil {
		return nil, errFixture
	}
	expected := []byte(fmt.Sprintf(`{"id":"scoped-qa-response","object":"chat.completion","created":1,"model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"length"}],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}`, Model, meteredOutput, len(meteredPrompt), len(meteredOutput), len(meteredPrompt)+len(meteredOutput)))
	server := &http.Server{ReadHeaderTimeout: time.Second, ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := s.requests.Add(1)
		defer r.Body.Close()
		body, err := io.ReadAll(io.LimitReader(r.Body, int64(len(Wire)+1)))
		if n != 1 || err != nil || r.Method != http.MethodPost || r.URL.RequestURI() != "/v1/chat/completions" || r.Header.Get("X-Request-ID") != s.target.Scope.RequestID ||
			r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "" || !bytes.Equal(body, []byte(Wire)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(expected)
	})}
	listener := tls.NewListener(s.listener, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{s.certificate}})
	finished := make(chan struct{})
	go func() { defer close(finished); _ = server.Serve(listener) }()
	defer func() { _ = server.Close(); <-finished }()
	roots := x509.NewCertPool()
	roots.AddCert(s.leaf)
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	tr := &http.Transport{Protocols: protocols, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 8192,
		DialContext: (&net.Dialer{Timeout: time.Second}).DialContext, TLSHandshakeTimeout: time.Second, ResponseHeaderTimeout: 2 * time.Second,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: time.Until(deadline), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, io.NopCloser(bytes.NewReader([]byte(Wire))))
	if err != nil || req.GetBody != nil {
		return nil, errFixture
	}
	req.ContentLength = int64(len(Wire))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", s.target.Scope.RequestID)
	resp, err := client.Do(req)
	if err != nil || resp == nil || resp.Body == nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, errFixture
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, int64(len(expected)+1)))
	closeErr := resp.Body.Close()
	if readErr != nil || closeErr != nil || ctx.Err() != nil || s.closed.Load() || s.requests.Load() != 1 || resp.StatusCode != http.StatusOK ||
		len(resp.Header.Values("Content-Type")) != 1 || resp.Header.Get("Content-Type") != "application/json" ||
		len(resp.Header.Values("Content-Encoding")) != 0 || len(resp.Trailer) != 0 || !bytes.Equal(body, expected) {
		return nil, errFixture
	}
	return &Terminal{state: &terminalState{plan: s, ctx: ctx, permit: permit, digest: sha256.Sum256(body)}}, nil
}

func (p *Plan) RequestCount() int {
	if p == nil || p.state == nil {
		return 0
	}
	return int(p.state.requests.Load())
}
