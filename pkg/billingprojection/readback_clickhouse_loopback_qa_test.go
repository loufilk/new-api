//go:build clickhouse_readback_loopback_qa

package billingprojection

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// This file cannot enter an application binary. It has no configuration,
// credentials, caller-supplied URL, transport or resolver hook. Only an
// explicitly selected tagged test can create the fixture and send its request.
const (
	loopbackReadbackQAHost       = "127.0.0.1"
	loopbackReadbackQATimeout    = 3 * time.Second
	loopbackReadbackQAHeaderCap  = 8 << 10
	loopbackReadbackQARequestCap = 16 << 10
)

var (
	errLoopbackReadbackScope     = errors.New("isolated ClickHouse readback fixture rejected request scope")
	errLoopbackReadbackTransport = errors.New("isolated ClickHouse readback fixture transport not confirmed")
)

type loopbackReadbackScenario uint8

const (
	loopbackReadbackGood loopbackReadbackScenario = iota
	loopbackReadbackRedirect
	loopbackReadbackWrongQueryID
	loopbackReadbackExceptionTrailer
	loopbackReadbackOversizeHeader
	loopbackReadbackOversizeBody
	loopbackReadbackTruncatedBody
	loopbackReadbackStalledBody
	loopbackReadbackWrongPeer
)

func loopbackReadbackCertificate(t *testing.T) (tls.Certificate, *x509.CertPool, [sha256.Size]byte) {
	t.Helper()
	rootPublic, rootPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal("fixture CA key generation failed")
	}
	leafPublic, leafPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal("fixture HTTPS key generation failed")
	}
	now := time.Now()
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ephemeral loopback readback fixture CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(5 * time.Minute),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign}
	rootDER, err := x509.CreateCertificate(rand.Reader, root, root, rootPublic, rootPrivate)
	if err != nil {
		t.Fatal("fixture CA creation failed")
	}
	parsedRoot, err := x509.ParseCertificate(rootDER)
	if err != nil {
		t.Fatal("fixture CA could not be loaded")
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "ephemeral loopback readback fixture leaf"}, NotBefore: root.NotBefore, NotAfter: root.NotAfter,
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, parsedRoot, leafPublic, rootPrivate)
	if err != nil {
		t.Fatal("fixture certificate creation failed")
	}
	trusted := x509.NewCertPool()
	trusted.AddCert(parsedRoot)
	return tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafPrivate}, trusted, sha256.Sum256(leafDER)
}

// The stalled-body case proves cancellation occurs after headers have been
// flushed and at least one real body read has completed, while the server
// withholds the remainder. The bounded waits also cover failed fixtures.
type loopbackReadbackStallWitness struct {
	headerFlushed, bodyStarted, serverCancelled, handlerDone chan struct{}
}

type loopbackReadbackObservedReader struct {
	source io.Reader
	first  chan struct{}
}

func (r *loopbackReadbackObservedReader) Read(p []byte) (int, error) {
	n, err := r.source.Read(p)
	if n > 0 && r.first != nil {
		close(r.first)
		r.first = nil
	}
	return n, err
}

// newLoopbackReadbackQA binds its own kernel-chosen IPv4 loopback port and its
// own temporary CA+leaf. Its only executable capability is a one-shot closure
// for this precompiled synthetic request; there is no ReadPort or adapter.
func newLoopbackReadbackQA(t *testing.T, scenario loopbackReadbackScenario, witness *loopbackReadbackStallWitness) (func(context.Context) (clickHouseReadbackCapture, error), func() int32, Event, Event) {
	t.Helper()
	if (scenario == loopbackReadbackStalledBody) != (witness != nil) || witness != nil &&
		(witness.headerFlushed == nil || witness.bodyStarted == nil || witness.serverCancelled == nil || witness.handlerDone == nil) {
		t.Fatal("fixture lacks bounded body cancellation coordination")
	}
	certificate, roots, peer := loopbackReadbackCertificate(t)
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal("fixture literal loopback listener unavailable")
	}
	t.Cleanup(func() { _ = listener.Close() })
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok || addr == nil || !addr.IP.Equal(net.IPv4(127, 0, 0, 1)) || addr.Zone != "" || addr.Port < 1 || addr.Port > 65535 {
		t.Fatal("fixture listener did not bind the exact allowed address")
	}
	authority := net.JoinHostPort(loopbackReadbackQAHost, strconv.Itoa(addr.Port))
	endpoint := url.URL{Scheme: "https", Host: authority, Path: "/"}
	config := Config{Endpoint: endpoint.String(), AllowedHostname: loopbackReadbackQAHost, Database: "readback_fixture",
		Table: "raw_billing_events", Namespace: "isolated_loopback_qa", Timeout: loopbackReadbackQATimeout}
	target, err := CanonicalClickHouseTarget(config)
	if err != nil {
		t.Fatal("fixture literal target validation failed")
	}
	const id = "synthetic-readback-1"
	cohort, err := NewVerifyCohort(VerifyOptions{Binding: VerifyBinding{SinkID: "isolated-loopback-qa", Namespace: target.Namespace(), DestinationHash: target.DestinationHash()}, RequestIDs: []string{id}})
	if err != nil {
		t.Fatal("fixture cohort validation failed")
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		t.Fatal("fixture correlation nonce unavailable")
	}
	plan, err := compileClickHouseReadback(config, cohort, nonce)
	if err != nil || plan.state == nil {
		t.Fatal("fixture fixed query did not compile")
	}

	query := make(url.Values, len(plan.state.settings)+len(plan.state.params)+2)
	for key, value := range plan.state.settings {
		query.Set(key, value)
	}
	for key, value := range plan.state.params {
		query.Set("param_"+key, value)
	}
	query.Set("query", plan.state.query)
	query.Set("query_id", plan.state.queryID)
	endpoint.RawQuery = query.Encode()
	if len(endpoint.RequestURI()) > loopbackReadbackQARequestCap {
		t.Fatal("fixture request exceeds its local cap")
	}

	original, a := readbackTestRow(t, config.Namespace, id, 17)
	variant, b := readbackTestRow(t, config.Namespace, id, 18)
	fixtureFrame := readbackTestFrame(t, plan, a, a, b)
	var calls atomic.Int32
	server := &http.Server{
		ReadHeaderTimeout: time.Second,
		ReadTimeout:       loopbackReadbackQATimeout,
		WriteTimeout:      loopbackReadbackQATimeout,
		MaxHeaderBytes:    loopbackReadbackQARequestCap,
		TLSNextProto:      map[string]func(*http.Server, *tls.Conn, http.Handler){},
		ErrorLog:          log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			// Any unexpected request gets a fixed denial, never a response
			// containing caller-supplied URLs, query text or credentials.
			if r.Method != http.MethodGet || r.TLS == nil || r.Host != authority || r.RequestURI != endpoint.RequestURI() || r.ContentLength != 0 ||
				len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Proxy-Authorization")) != 0 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=UTF-8")
			w.Header().Set("X-ClickHouse-Query-Id", plan.state.queryID)
			switch scenario {
			case loopbackReadbackRedirect:
				w.Header().Set("Location", "/not-the-approved-request")
				w.WriteHeader(http.StatusFound)
				return
			case loopbackReadbackWrongQueryID:
				originalID := plan.state.queryID
				wrongFinal := byte('0')
				if originalID[len(originalID)-1] == wrongFinal {
					wrongFinal = '1'
				}
				w.Header().Set("X-ClickHouse-Query-Id", originalID[:len(originalID)-1]+string(wrongFinal))
			case loopbackReadbackExceptionTrailer:
				w.Header().Set("Trailer", "X-ClickHouse-Exception-Code")
				_, _ = w.Write(fixtureFrame.state.body)
				w.Header().Set("X-ClickHouse-Exception-Code", "synthetic-trailer")
				return
			case loopbackReadbackOversizeHeader:
				w.Header().Set("X-Synthetic-Extra", strings.Repeat("h", loopbackReadbackQAHeaderCap*2))
			case loopbackReadbackOversizeBody:
				// Force chunked framing to exercise the pre-allocation body
				// limit, not just the Content-Length check.
				if err := http.NewResponseController(w).Flush(); err != nil {
					return
				}
				_, _ = io.WriteString(w, strings.Repeat("a", clickHouseReadbackMaxBytes+1))
				return
			case loopbackReadbackTruncatedBody:
				w.Header().Set("Content-Length", strconv.Itoa(len(fixtureFrame.state.body)+12))
			case loopbackReadbackStalledBody:
				defer close(witness.handlerDone)
				if _, err := io.WriteString(w, `{"meta":`); err != nil {
					return
				}
				if err := http.NewResponseController(w).Flush(); err != nil {
					return
				}
				close(witness.headerFlushed)
				// Never send the remainder. An independent timer ensures a
				// failure does not leave a blocked server handler indefinitely.
				patience := time.NewTimer(loopbackReadbackQATimeout)
				defer patience.Stop()
				select {
				case <-r.Context().Done():
					close(witness.serverCancelled)
				case <-patience.C:
				}
				return
			}
			_, _ = w.Write(fixtureFrame.state.body)
		}),
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = server.Serve(tls.NewListener(listener, &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}, Certificates: []tls.Certificate{certificate}}))
	}()
	t.Cleanup(func() {
		closed := make(chan struct{})
		go func() { defer close(closed); _ = server.Close() }()
		timeout := time.NewTimer(loopbackReadbackQATimeout)
		defer timeout.Stop()
		for _, done := range []<-chan struct{}{closed, stopped} {
			select {
			case <-done:
			case <-timeout.C:
				t.Error("fixture server teardown not proved before deadline")
				return
			}
		}
	})

	if scenario == loopbackReadbackWrongPeer {
		peer[0] ^= 0xff
	}
	var used, dialUsed atomic.Bool
	transport := &http.Transport{
		Proxy:                  nil,
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxConnsPerHost:        1,
		MaxResponseHeaderBytes: loopbackReadbackQAHeaderCap,
		TLSHandshakeTimeout:    time.Second,
		ResponseHeaderTimeout:  time.Second,
		TLSNextProto:           map[string]func(string, *tls.Conn) http.RoundTripper{},
		TLSClientConfig: &tls.Config{
			RootCAs: roots, ServerName: loopbackReadbackQAHost,
			MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"},
			VerifyConnection: func(state tls.ConnectionState) error {
				if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 || sha256.Sum256(state.PeerCertificates[0].Raw) != peer {
					return errLoopbackReadbackScope
				}
				return nil
			},
		},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != authority || !dialUsed.CompareAndSwap(false, true) {
				return nil, errLoopbackReadbackScope
			}
			return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp4", authority)
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: plan.state.timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	submit := func(ctx context.Context) (capture clickHouseReadbackCapture, resultErr error) {
		if !clickHouseReadbackBudget(ctx, plan.state.timeout) {
			return clickHouseReadbackCapture{}, errClickHouseReadbackBudget
		}
		if !used.CompareAndSwap(false, true) {
			return clickHouseReadbackCapture{}, errLoopbackReadbackScope
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
		if err != nil || req.URL.Scheme != "https" || req.URL.Host != authority || req.URL.Path != "/" || req.URL.User != nil {
			return clickHouseReadbackCapture{}, errLoopbackReadbackScope
		}
		req.Header.Set("Accept-Encoding", "identity")
		resp, err := client.Do(req)
		if err != nil { // Do not expose URL/parameters in underlying transport errors.
			return clickHouseReadbackCapture{}, errLoopbackReadbackTransport
		}
		defer func() {
			// Own the response body exactly once on every branch, and never
			// silently accept an otherwise successful read with a failed close.
			closeErr := resp.Body.Close()
			if resultErr == nil && (closeErr != nil || !clickHouseReadbackBudget(ctx, plan.state.timeout)) {
				capture, resultErr = clickHouseReadbackCapture{}, errLoopbackReadbackTransport
			}
		}()
		if resp.TLS == nil || resp.Uncompressed || resp.StatusCode != http.StatusOK {
			return clickHouseReadbackCapture{}, errClickHouseReadbackFrame
		}
		if resp.ContentLength > clickHouseReadbackMaxBytes {
			return clickHouseReadbackCapture{}, errClickHouseReadbackOverflow
		}
		var reader io.Reader = resp.Body
		if witness != nil {
			reader = &loopbackReadbackObservedReader{source: reader, first: witness.bodyStarted}
		}
		body, err := io.ReadAll(io.LimitReader(reader, clickHouseReadbackMaxBytes+1))
		if err != nil || resp.ContentLength >= 0 && int64(len(body)) != resp.ContentLength {
			return clickHouseReadbackCapture{}, errLoopbackReadbackTransport
		}
		if len(body) > clickHouseReadbackMaxBytes {
			return clickHouseReadbackCapture{}, errClickHouseReadbackOverflow
		}
		if !clickHouseReadbackBudget(ctx, plan.state.timeout) {
			return clickHouseReadbackCapture{}, errLoopbackReadbackTransport
		}
		// In this fixture no trailers are required, and a late exception or
		// alternative query identity in trailers must not be discarded.
		if len(resp.Trailer) != 0 {
			return clickHouseReadbackCapture{}, errClickHouseReadbackFrame
		}
		return scanClickHouseReadbackFrame(ctx, plan, clickHouseReadbackFrame{state: &clickHouseReadbackFrameState{
			status: resp.StatusCode, queryIDs: resp.Header.Values("X-ClickHouse-Query-Id"), contentTypes: resp.Header.Values("Content-Type"),
			encodings: resp.Header.Values("Content-Encoding"), exceptions: resp.Header.Values("X-ClickHouse-Exception-Code"), body: body,
		}})
	}
	return submit, calls.Load, original, variant
}

func TestClickHouseReadbackExplicitLoopbackBoundary(t *testing.T) {
	t.Run("positive remains opaque and unqualified", func(t *testing.T) {
		submit, calls, original, variant := newLoopbackReadbackQA(t, loopbackReadbackGood, nil)
		expired, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := submit(expired); !errors.Is(err, errClickHouseReadbackBudget) || calls() != 0 {
			t.Fatal("cancelled caller submitted a request")
		}
		ctx, stop := context.WithTimeout(context.Background(), loopbackReadbackQATimeout)
		defer stop()
		capture, err := submit(ctx)
		if err != nil || calls() != 1 || capture.state == nil || len(capture.state.rows) != 3 {
			t.Fatalf("bounded fixture readback did not preserve the opaque sample: %v", err)
		}
		if capture.state.rows[0] != original || capture.state.rows[1] != original || capture.state.rows[2] != variant {
			t.Fatal("transport lost a replay or a conflicting variant")
		}
		if _, ok := any(capture).(VerifyCHRead); ok {
			t.Fatal("fixture capture unexpectedly gained verification authority")
		}
		if _, ok := any(&capture).(VerifyCHReadPort); ok {
			t.Fatal("fixture unexpectedly constructed a read port")
		}
		if _, err := submit(ctx); !errors.Is(err, errLoopbackReadbackScope) || calls() != 1 {
			t.Fatal("sealed one-shot request was replayed")
		}
	})
	t.Run("cancellation during a stalled HTTP response body", func(t *testing.T) {
		witness := &loopbackReadbackStallWitness{
			headerFlushed: make(chan struct{}), bodyStarted: make(chan struct{}),
			serverCancelled: make(chan struct{}), handlerDone: make(chan struct{}),
		}
		submit, calls, _, _ := newLoopbackReadbackQA(t, loopbackReadbackStalledBody, witness)
		bounded, stop := context.WithTimeout(context.Background(), loopbackReadbackQATimeout)
		defer stop()
		call, cancel := context.WithCancel(bounded)
		defer cancel()
		type result struct {
			capture clickHouseReadbackCapture
			err     error
		}
		finished := make(chan result, 1)
		go func() {
			capture, err := submit(call)
			finished <- result{capture: capture, err: err}
		}()
		for _, ready := range []<-chan struct{}{witness.headerFlushed, witness.bodyStarted} {
			select {
			case <-ready:
			case <-bounded.Done():
				t.Fatal("fixture did not flush headers and begin body collection before cancellation")
			}
		}
		cancel()
		select {
		case got := <-finished:
			if !errors.Is(got.err, errLoopbackReadbackTransport) || got.capture.state != nil || calls() != 1 {
				t.Fatal("cancelled stalled body did not fail closed after exactly one request")
			}
		case <-bounded.Done():
			t.Fatal("cancelled stalled body did not join before deadline")
		}
		for _, done := range []<-chan struct{}{witness.serverCancelled, witness.handlerDone} {
			select {
			case <-done:
			case <-bounded.Done():
				t.Fatal("cancelled body did not release the loopback handler before deadline")
			}
		}
	})
	for _, test := range []struct {
		name     string
		scenario loopbackReadbackScenario
		want     error
		calls    int32
	}{
		{"never follows redirect", loopbackReadbackRedirect, errClickHouseReadbackFrame, 1},
		{"cannot use mismatched query ID", loopbackReadbackWrongQueryID, errClickHouseReadbackFrame, 1},
		{"rejects late exception", loopbackReadbackExceptionTrailer, errClickHouseReadbackFrame, 1},
		{"bounds response headers", loopbackReadbackOversizeHeader, errLoopbackReadbackTransport, 1},
		{"bounds chunked response body", loopbackReadbackOversizeBody, errClickHouseReadbackOverflow, 1},
		{"rejects clipped HTTP body", loopbackReadbackTruncatedBody, errLoopbackReadbackTransport, 1},
		{"rejects changed peer despite fixture CA", loopbackReadbackWrongPeer, errLoopbackReadbackTransport, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			submit, observed, _, _ := newLoopbackReadbackQA(t, test.scenario, nil)
			ctx, stop := context.WithTimeout(context.Background(), loopbackReadbackQATimeout)
			defer stop()
			capture, err := submit(ctx)
			if !errors.Is(err, test.want) || capture.state != nil || observed() != test.calls {
				t.Fatalf("fixture did not fail closed: %v", err)
			}
		})
	}
}
