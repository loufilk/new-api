package fundedhttp

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ownedRequest(t *testing.T, ctx context.Context, target, body string, ack func(error) error) *http.Request {
	t.Helper()
	ctx, err := WithWriteReceipt(ctx, []byte(body), ack)
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(body))
	require.NoError(t, err)
	req.GetBody = nil
	return req
}

func readResponse(t *testing.T, response *http.Response) string {
	t.Helper()
	require.NotNil(t, response)
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	return string(body)
}

type countedConn struct {
	net.Conn
	written *atomic.Int64
}

func (c *countedConn) Write(data []byte) (int, error) {
	n, err := c.Conn.Write(data)
	c.written.Add(int64(n))
	return n, err
}

func TestWriteReceiptWaitsForActualFlushAndCommit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	serverReplied := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Equal(t, "tiny", string(body))
		_, _ = io.WriteString(w, "ok")
		w.(http.Flusher).Flush()
		close(serverReplied)
	}))
	defer server.Close()
	var written atomic.Int64
	transport := newOwnedTransport(func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := new(net.Dialer).DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &countedConn{Conn: conn, written: &written}, nil
	}, nil)
	defer transport.CloseIdleConnections()
	weakHook, releaseWeak := make(chan struct{}), make(chan struct{})
	ackEntered, releaseACK := make(chan struct{}), make(chan struct{})
	var acknowledgements atomic.Int32
	req := ownedRequest(t, ctx, server.URL, "tiny", func(writeErr error) error {
		acknowledgements.Add(1)
		if writeErr != nil {
			return writeErr
		}
		assert.Positive(t, written.Load(), "the final socket write already returned")
		close(ackEntered)
		select {
		case <-releaseACK:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
		assert.NoError(t, info.Err)
		close(weakHook)
		select {
		case <-releaseWeak:
		case <-ctx.Done():
		}
	}}))
	type result struct {
		response *http.Response
		err      error
	}
	done := make(chan result, 1)
	go func() { response, err := (&http.Client{Transport: transport}).Do(req); done <- result{response, err} }()
	select {
	case <-weakHook:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	assert.Zero(t, written.Load(), "Go1.27.4 WroteRequest runs before the small request buffer is flushed")
	assert.Zero(t, acknowledgements.Load())
	close(releaseWeak)
	for _, signal := range []<-chan struct{}{ackEntered, serverReplied} {
		select {
		case <-signal:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	select {
	case premature := <-done:
		if premature.response != nil {
			_ = premature.response.Body.Close()
		}
		t.Fatal("headers were exposed before the commit acknowledgement")
	default:
	}
	close(releaseACK)
	resultValue := <-done
	require.NoError(t, resultValue.err)
	assert.Equal(t, "ok", readResponse(t, resultValue.response))
	assert.EqualValues(t, 1, acknowledgements.Load())
}

func TestWriteReceiptCompletesBeforeDelayedHeaders(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const concurrency = 6
	arrived, written := make(chan struct{}, concurrency), make(chan struct{}, concurrency)
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		arrived <- struct{}{}
		select {
		case <-release:
			_, _ = io.WriteString(w, "ok")
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	transport := newOwnedTransport(nil, nil)
	defer transport.CloseIdleConnections()
	done := make(chan error, concurrency)
	for range concurrency {
		req := ownedRequest(t, ctx, server.URL, "delayed headers", func(err error) error {
			if err == nil {
				written <- struct{}{}
			}
			return err
		})
		go func() {
			response, err := (&http.Client{Transport: transport}).Do(req)
			if err == nil {
				_, err = io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
			}
			done <- err
		}()
	}
	for range concurrency {
		for _, signal := range []<-chan struct{}{arrived, written} {
			select {
			case <-signal:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
	}
	assert.Empty(t, done, "every write receipt completes while all responses still wait")
	releaseOnce.Do(func() { close(release) })
	for range concurrency {
		require.NoError(t, <-done)
	}
}

func TestWriteReceiptConnectionReuseIsIsolated(t *testing.T) {
	var connections, requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = io.Copy(w, r.Body)
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	transport := newOwnedTransport(nil, nil)
	defer transport.CloseIdleConnections()
	var acknowledgements atomic.Int32
	var last *http.Request
	for index, body := range []string{"first", "second", "third"} {
		req := ownedRequest(t, t.Context(), server.URL, body, func(err error) error { acknowledgements.Add(1); return err })
		reused := false
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused }}))
		response, err := (&http.Client{Transport: transport}).Do(req)
		require.NoError(t, err)
		assert.Equal(t, body, readResponse(t, response))
		assert.Equal(t, index > 0, reused)
		last = req
	}
	assert.EqualValues(t, 1, connections.Load())
	assert.EqualValues(t, 3, requests.Load())
	assert.EqualValues(t, 3, acknowledgements.Load())
	_, err := (&http.Client{Transport: transport}).Do(last)
	require.Error(t, err)
	assert.EqualValues(t, 3, requests.Load())
	assert.EqualValues(t, 3, acknowledgements.Load(), "a receipt cannot acknowledge a second request")
	var failed int
	req := ownedRequest(t, t.Context(), server.URL, "stale connection", func(err error) error { failed++; assert.Error(t, err); return err })
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		assert.True(t, info.Reused)
		_ = info.Conn.Close()
	}}))
	_, err = (&http.Client{Transport: transport}).Do(req)
	require.Error(t, err)
	assert.Equal(t, 1, failed)
	assert.EqualValues(t, 1, connections.Load(), "even a stale reused connection cannot create another HTTP attempt")
	assert.EqualValues(t, 3, requests.Load())
}

type reusedWriteConn struct {
	writes  atomic.Int32
	started chan struct{}
	release chan struct{}
	closed  chan struct{}
	once    sync.Once
	mu      sync.Mutex
	bytes   bytes.Buffer
}

func (c *reusedWriteConn) Read([]byte) (int, error) { <-c.closed; return 0, net.ErrClosed }
func (c *reusedWriteConn) Write(data []byte) (int, error) {
	if c.writes.Add(1) == 2 {
		close(c.started)
		select {
		case <-c.release:
		case <-c.closed:
			return 0, net.ErrClosed
		}
	}
	select {
	case <-c.closed:
		return 0, net.ErrClosed
	default:
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes.Write(data)
}
func (c *reusedWriteConn) Close() error                     { c.once.Do(func() { close(c.closed) }); return nil }
func (c *reusedWriteConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *reusedWriteConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *reusedWriteConn) SetDeadline(time.Time) error      { return nil }
func (c *reusedWriteConn) SetReadDeadline(time.Time) error  { return nil }
func (c *reusedWriteConn) SetWriteDeadline(time.Time) error { return nil }

func TestWriteReceiptOldCancellationDoesNotCloseReusedWriter(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	raw := &reusedWriteConn{started: make(chan struct{}), release: make(chan struct{}), closed: make(chan struct{})}
	defer raw.Close()
	conn := &wireConn{Conn: raw}
	const header = "POST /v1/chat/completions HTTP/1.1\r\nHost: owned.example\r\nContent-Length: 5\r\n\r\n"
	var oldCalls, newCalls atomic.Int32
	bind := func(body string, calls *atomic.Int32) *writeReceipt {
		bound, err := WithWriteReceipt(ctx, []byte(body), func(err error) error {
			calls.Add(1)
			return err
		})
		require.NoError(t, err)
		receipt := bound.Value(receiptKey{}).(*writeReceipt)
		receipt.host, receipt.requestURI = "owned.example", "/v1/chat/completions"
		receipt.conn.Store(conn)
		require.NoError(t, conn.bind(receipt))
		return receipt
	}
	oldReceipt := bind("first", &oldCalls)
	_, err := conn.Write([]byte(header + "first"))
	require.NoError(t, err)
	newReceipt := bind("later", &newCalls)
	newWrite := make(chan error, 1)
	go func() { _, err := conn.Write([]byte(header + "later")); newWrite <- err }()
	select {
	case <-raw.started:
	case <-ctx.Done():
		t.Fatal("reused connection did not start the new actual write")
	}
	// net/http can return a zero-body response to the idle pool before the
	// previous RoundTrip receives it. Its cancellation can therefore arrive
	// after a new receipt already owns this connection and is writing.
	oldAbort := make(chan error, 1)
	go func() { oldAbort <- oldReceipt.abort(context.Canceled) }()
	select {
	case err := <-oldAbort:
		require.NoError(t, err, "the old successful receipt keeps its acknowledged result")
	case <-ctx.Done():
		t.Fatal("the old receipt waited for another request's active write")
	}
	select {
	case <-raw.closed:
		t.Fatal("the old receipt closed another request's active connection")
	default:
	}
	assert.Zero(t, newCalls.Load(), "the new write still waits for its actual socket completion")
	close(raw.release)
	select {
	case err := <-newWrite:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("the new write did not complete")
	}
	require.NoError(t, newReceipt.finish(nil))
	assert.EqualValues(t, 1, oldCalls.Load())
	assert.EqualValues(t, 1, newCalls.Load())
	raw.mu.Lock()
	assert.Equal(t, header+"first"+header+"later", raw.bytes.String())
	raw.mu.Unlock()
}

func TestWriteReceiptTLSVerifiesServerAndOffersOnlyHTTP1(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"funded.example"},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	require.NoError(t, err)
	certificate, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	var hellos atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, 1, r.ProtoMajor)
		assert.Equal(t, "http/1.1", r.TLS.NegotiatedProtocol)
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, "verified")
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: private}}, NextProtos: []string{"h2", "http/1.1"},
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			hellos.Add(1)
			assert.Equal(t, "funded.example", hello.ServerName)
			assert.Equal(t, []string{"http/1.1"}, hello.SupportedProtos)
			return nil, nil
		}}
	server.StartTLS()
	defer server.Close()
	u, err := url.Parse(server.URL)
	require.NoError(t, err)
	target := "https://funded.example:" + u.Port()
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, server.Listener.Addr().String())
	}
	for _, trusted := range []bool{false, true} {
		var roots *x509.CertPool
		if trusted {
			roots = x509.NewCertPool()
			roots.AddCert(certificate)
		}
		transport := newOwnedTransport(dial, roots)
		var successful, failed atomic.Int32
		req := ownedRequest(t, t.Context(), target, "TLS plaintext body", func(err error) error {
			if err == nil {
				successful.Add(1)
			} else {
				failed.Add(1)
			}
			return err
		})
		response, err := (&http.Client{Transport: transport}).Do(req)
		if !trusted {
			require.Error(t, err)
			assert.Zero(t, successful.Load())
			assert.EqualValues(t, 1, failed.Load())
		} else {
			require.NoError(t, err)
			assert.Equal(t, "verified", readResponse(t, response))
			assert.EqualValues(t, 1, successful.Load())
			assert.Zero(t, failed.Load())
		}
		transport.CloseIdleConnections()
	}
	assert.EqualValues(t, 2, hellos.Load())
}

type memoryConn struct {
	bytes.Buffer
	short  bool
	closed bool
}

func (c *memoryConn) Write(data []byte) (int, error) {
	if c.short && len(data) > 0 {
		data = data[:len(data)-1]
	}
	return c.Buffer.Write(data)
}
func (c *memoryConn) Close() error                     { c.closed = true; return nil }
func (c *memoryConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *memoryConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *memoryConn) SetDeadline(time.Time) error      { return nil }
func (c *memoryConn) SetReadDeadline(time.Time) error  { return nil }
func (c *memoryConn) SetWriteDeadline(time.Time) error { return nil }

func TestWriteReceiptFragmentedActualWritesAndFailure(t *testing.T) {
	const body = "immutable body"
	const header = "POST /v1/chat/completions HTTP/1.1\r\nHost: owned.example\r\nContent-Length: 14\r\n\r\n"
	for _, failure := range []string{"", "short", "wrong_body", "ack", "duplicate_header", "extra_bytes"} {
		t.Run(failure, func(t *testing.T) {
			var calls int
			raw := &memoryConn{short: failure == "short"}
			ctx, err := WithWriteReceipt(t.Context(), []byte(body), func(err error) error {
				calls++
				if err == nil {
					assert.True(t, strings.HasSuffix(raw.String(), body))
				}
				if failure == "ack" {
					return errors.New("commit acknowledgement unavailable")
				}
				return err
			})
			require.NoError(t, err)
			receipt := ctx.Value(receiptKey{}).(*writeReceipt)
			receipt.host, receipt.requestURI = "owned.example", "/v1/chat/completions"
			conn := &wireConn{Conn: raw}
			require.NoError(t, conn.bind(receipt))
			wire := header + body
			switch failure {
			case "wrong_body":
				wire = header + "different body"
			case "duplicate_header":
				wire = strings.Replace(wire, "Content-Length: 14", "Content-Length: 14\r\nContent-Length: 14", 1)
			case "extra_bytes":
				wire += "x"
			}
			parts := []string{wire[:7], wire[7:25], wire[25 : len(wire)-3], wire[len(wire)-3:]}
			var writeErr error
			for index, part := range parts {
				_, writeErr = conn.Write([]byte(part))
				if writeErr != nil {
					break
				}
				if index < len(parts)-1 {
					assert.Zero(t, calls)
				}
			}
			if failure == "" {
				require.NoError(t, writeErr)
				assert.Equal(t, wire, raw.String())
			} else {
				require.Error(t, writeErr)
				assert.True(t, raw.closed)
			}
			assert.Equal(t, 1, calls)
			_, err = conn.Write([]byte("second attempt"))
			require.Error(t, err)
			assert.Equal(t, 1, calls)
		})
	}
}

type blockedWriteConn struct {
	started chan struct{}
	exited  chan struct{}
	closed  chan struct{}
	once    sync.Once
}

func (c *blockedWriteConn) Read([]byte) (int, error) { <-c.closed; return 0, net.ErrClosed }
func (c *blockedWriteConn) Write([]byte) (int, error) {
	close(c.started)
	<-c.closed
	close(c.exited)
	return 0, net.ErrClosed
}
func (c *blockedWriteConn) Close() error                     { c.once.Do(func() { close(c.closed) }); return nil }
func (c *blockedWriteConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *blockedWriteConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *blockedWriteConn) SetDeadline(time.Time) error      { return nil }
func (c *blockedWriteConn) SetReadDeadline(time.Time) error  { return nil }
func (c *blockedWriteConn) SetWriteDeadline(time.Time) error { return nil }

func TestWriteReceiptCancellationJoinsSocketWriter(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	conn := &blockedWriteConn{started: make(chan struct{}), exited: make(chan struct{}), closed: make(chan struct{})}
	var dials, calls atomic.Int32
	transport := newOwnedTransport(func(context.Context, string, string) (net.Conn, error) { dials.Add(1); return conn, nil }, nil)
	defer transport.CloseIdleConnections()
	req := ownedRequest(t, ctx, "http://owned.example", "bounded body", func(err error) error {
		calls.Add(1)
		assert.Error(t, err)
		select {
		case <-conn.exited:
		default:
			t.Error("fence released while a socket write was still active")
		}
		return err
	})
	done := make(chan error, 1)
	go func() { _, err := (&http.Client{Transport: transport}).Do(req); done <- err }()
	select {
	case <-conn.started:
	case <-time.After(3 * time.Second):
		t.Fatal("write did not start")
	}
	cancel()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled writer did not join")
	}
	assert.EqualValues(t, 1, dials.Load(), "a failed POST body cannot be retried")
	assert.EqualValues(t, 1, calls.Load())
}

func TestWriteReceiptRejectsReplayPoliciesBeforeDial(t *testing.T) {
	var dials atomic.Int32
	transport := newOwnedTransport(func(context.Context, string, string) (net.Conn, error) { dials.Add(1); return nil, errReceipt }, nil)
	for _, mutation := range []string{"method", "length", "get_body", "idempotency", "case_alias", "expect", "chunked", "trailer", "host", "body"} {
		t.Run(mutation, func(t *testing.T) {
			var calls int
			req := ownedRequest(t, t.Context(), "http://owned.example", "body", func(err error) error { calls++; assert.Error(t, err); return err })
			switch mutation {
			case "method":
				req.Method = http.MethodGet
			case "length":
				req.ContentLength--
			case "get_body":
				req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("body")), nil }
			case "idempotency":
				req.Header.Set("Idempotency-Key", "once")
			case "case_alias":
				req.Header["iDeMpOtEnCy-KeY"] = []string{"once"}
			case "expect":
				req.Header.Set("Expect", "100-continue")
			case "chunked":
				req.TransferEncoding = []string{"chunked"}
			case "trailer":
				req.Trailer = http.Header{"X-Trailer": []string{"value"}}
			case "host":
				req.Host = "other.example"
			case "body":
				req.Body = io.NopCloser(strings.NewReader("evil"))
			}
			_, err := (&http.Client{Transport: transport}).Do(req)
			require.Error(t, err)
			assert.Equal(t, 1, calls)
		})
	}
	assert.Zero(t, dials.Load())
}
