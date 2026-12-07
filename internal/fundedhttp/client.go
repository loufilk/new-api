// Package fundedhttp owns the single HTTP/1 send used by funded billing.
// Its receipt acknowledges successful writes to the actual plaintext connection,
// including the final Transport buffer flush, before releasing a billing fence.
package fundedhttp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"hash"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxBodyBytes = 1 << 20
const maxHeaderBytes = 64 << 10

var errReceipt = errors.New("funded HTTP write receipt unavailable")

type receiptKey struct{}

type writeReceipt struct {
	ctx        context.Context
	body       []byte
	digest     [sha256.Size]byte
	onWritten  func(error) error
	used       atomic.Bool
	bound      atomic.Bool
	aborted    atomic.Bool
	finishing  atomic.Bool
	conn       atomic.Pointer[wireConn]
	done       chan struct{}
	result     error // published by closing done
	requestURI string
	host       string
}

// WithWriteReceipt binds one immutable body to one actual network attempt.
// onWritten runs once: nil means the whole request reached Conn.Write with no
// error and its body matched frozen. It must finish its transaction and return
// its commit result. An error consumes the attempt; it never permits a retry.
func WithWriteReceipt(ctx context.Context, frozen []byte, onWritten func(error) error) (context.Context, error) {
	if ctx == nil || ctx.Err() != nil || ctx.Value(receiptKey{}) != nil || len(frozen) == 0 || len(frozen) > maxBodyBytes || onWritten == nil {
		return nil, errReceipt
	}
	copy := bytes.Clone(frozen)
	receipt := &writeReceipt{ctx: ctx, body: copy, digest: sha256.Sum256(copy), onWritten: onWritten, done: make(chan struct{})}
	return context.WithValue(ctx, receiptKey{}, receipt), nil
}

func (r *writeReceipt) finish(writeErr error) error {
	if r.finishing.CompareAndSwap(false, true) {
		func() {
			defer func() {
				if recover() != nil {
					r.result = errReceipt
				}
				close(r.done)
			}()
			r.result = errors.Join(writeErr, r.onWritten(writeErr))
		}()
	}
	<-r.done
	return r.result
}

// abort closes the connection, then joins any actual Write before delivering
// the failed receipt. No later socket write can outlive a rolled-back fence.
func (r *writeReceipt) abort(cause error) error {
	r.aborted.Store(true)
	if conn := r.conn.Load(); conn != nil {
		conn.abortReceipt(r)
	}
	return r.finish(cause)
}

var sharedTransport = sync.OnceValue(func() *ownedTransport { return newOwnedTransport(nil, nil) })

// Client shares a private connection pool while returning an independent client
// configuration. It uses HTTP/1, normal certificate verification, no proxy and
// no redirects. The RoundTripper also enforces a one-use request receipt.
func Client() *http.Client {
	return &http.Client{Transport: sharedTransport(), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type ownedTransport struct{ transport *http.Transport }

// The optional dial function and trust roots are private test dependencies.
// Production always uses the system verifier and the standard context dialer.
func newOwnedTransport(dial func(context.Context, string, string) (net.Conn, error), roots *x509.CertPool) *ownedTransport {
	if dial == nil {
		dial = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	transport := &http.Transport{
		Proxy: nil, Protocols: protocols,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := dial(ctx, network, address)
			if err != nil {
				return nil, err
			}
			return &wireConn{Conn: conn}, nil
		},
		DialTLSContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			conn, err := dial(ctx, network, address)
			if err != nil {
				return nil, err
			}
			secure := tls.Client(conn, &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host, RootCAs: roots, NextProtos: []string{"http/1.1"}})
			bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			trace := httptrace.ContextClientTrace(ctx)
			if trace != nil && trace.TLSHandshakeStart != nil {
				trace.TLSHandshakeStart()
			}
			err = secure.HandshakeContext(bounded)
			state := secure.ConnectionState()
			if trace != nil && trace.TLSHandshakeDone != nil {
				trace.TLSHandshakeDone(state, err)
			}
			if err != nil || state.NegotiatedProtocol != "" && state.NegotiatedProtocol != "http/1.1" {
				_ = conn.Close()
				if err != nil {
					return nil, err
				}
				return nil, errReceipt
			}
			// Wrap outside TLS: these writes contain actual plaintext HTTP, not
			// handshake records or encrypted bytes that cannot prove body identity.
			return &wireConn{Conn: secure}, nil
		},
		ResponseHeaderTimeout: 120 * time.Second,
		MaxIdleConns:          128,
		MaxIdleConnsPerHost:   128,
		IdleConnTimeout:       90 * time.Second,
	}
	return &ownedTransport{transport: transport}
}

func (t *ownedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request == nil {
		return nil, errReceipt
	}
	bodyClosed := false
	defer func() {
		if !bodyClosed && request.Body != nil {
			_ = request.Body.Close()
		}
	}()
	r, ok := request.Context().Value(receiptKey{}).(*writeReceipt)
	if !ok || r == nil || !r.used.CompareAndSwap(false, true) {
		return nil, errReceipt
	}
	if err := validateRequest(request, r); err != nil {
		_ = r.finish(err)
		return nil, err
	}
	// Freeze the actual reader before acquiring a connection. A fabricated
	// GetBody or a replaced body cannot borrow the original receipt.
	body, err := io.ReadAll(io.LimitReader(request.Body, maxBodyBytes+1))
	closeErr := request.Body.Close()
	bodyClosed = true
	if err != nil || closeErr != nil || !bytes.Equal(body, r.body) || request.Context().Err() != nil {
		failure := errors.Join(errReceipt, err, closeErr, request.Context().Err())
		_ = r.finish(failure)
		return nil, failure
	}
	r.requestURI, r.host = request.URL.RequestURI(), request.URL.Host
	if request.Host != "" {
		r.host = request.Host
	}
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		conn, owned := info.Conn.(*wireConn)
		if !owned || !r.bound.CompareAndSwap(false, true) {
			_ = info.Conn.Close()
			_ = r.finish(errReceipt)
			return
		}
		r.conn.Store(conn)
		if err := conn.bind(r); err != nil {
			_ = conn.Close()
			_ = r.finish(err)
		}
	}}
	outbound := request.Clone(httptrace.WithClientTrace(request.Context(), trace))
	outbound.Body = io.NopCloser(bytes.NewReader(r.body))
	outbound.GetBody = nil
	response, transportErr := t.transport.RoundTrip(outbound)
	if transportErr != nil {
		ackErr := r.abort(transportErr)
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return nil, errors.Join(transportErr, ackErr)
	}
	// A fast provider can return headers on the read goroutine while the final
	// write goroutine still waits for the database ACK. Never expose that race.
	select {
	case <-r.done:
		err = r.result
	case <-request.Context().Done():
		err = errors.Join(request.Context().Err(), r.abort(request.Context().Err()))
	}
	if err != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return nil, err
	}
	return response, nil
}

func (t *ownedTransport) CloseIdleConnections() { t.transport.CloseIdleConnections() }

func validateRequest(request *http.Request, receipt *writeReceipt) error {
	if receipt.ctx.Err() != nil || request.Context().Err() != nil || request.URL == nil || request.URL.User != nil ||
		request.URL.Opaque != "" || request.URL.Fragment != "" || request.URL.Host == "" ||
		(request.URL.Scheme != "http" && request.URL.Scheme != "https") || request.Method != http.MethodPost ||
		request.RequestURI != "" || request.Body == nil || request.Body == http.NoBody || request.GetBody != nil ||
		request.ContentLength != int64(len(receipt.body)) || len(request.TransferEncoding) != 0 || len(request.Trailer) != 0 ||
		request.Host != "" && request.Host != request.URL.Host {
		return errReceipt
	}
	// Leave ample room for the fixed fields added by net/http. Actual headers
	// are independently checked at the plaintext socket boundary below.
	size := len(request.URL.Host) + len(request.URL.RequestURI()) + 1024
	for name, values := range request.Header {
		switch strings.ToLower(name) {
		case "idempotency-key", "x-idempotency-key", "expect", "trailer", "transfer-encoding", "upgrade":
			return errReceipt
		}
		for _, value := range values {
			size += len(name) + len(value) + 4
		}
	}
	if size > maxHeaderBytes/2 {
		return errReceipt
	}
	return nil
}

type wireConn struct {
	net.Conn
	mu      sync.Mutex // Serialize binding/writing; Close must remain unblocked.
	ownerMu sync.Mutex // Never held while waiting for a socket write or ACK.
	owner   *writeReceipt
	closed  bool
	active  *wireWrite
}

type wireWrite struct {
	receipt   *writeReceipt
	header    []byte
	headDone  bool
	bodyBytes int
	digest    hash.Hash
}

func (c *wireConn) bind(receipt *writeReceipt) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ownerMu.Lock()
	defer c.ownerMu.Unlock()
	if c.closed || receipt.aborted.Load() || receipt.finishing.Load() || c.active != nil || c.owner != nil {
		return errReceipt
	}
	c.owner = receipt
	c.active = &wireWrite{receipt: receipt, digest: sha256.New()}
	return nil
}

func (c *wireConn) Close() error {
	c.ownerMu.Lock()
	c.closed = true
	c.ownerMu.Unlock()
	return c.Conn.Close()
}

func (c *wireConn) abortReceipt(receipt *writeReceipt) {
	c.ownerMu.Lock()
	// A zero-length response may have returned this connection to net/http's
	// pool before its old RoundTrip returns. An old cancellation must neither
	// close that reused connection nor wait for the next request's writer.
	owned := c.owner == receipt && !receipt.finishing.Load()
	if owned {
		c.closed = true // Prevent a new binding before Close/join below.
	}
	c.ownerMu.Unlock()
	if owned {
		_ = c.Conn.Close()
		c.mu.Lock()
		c.mu.Unlock()
	}
}

func (c *wireConn) Write(data []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	active := c.active
	if active == nil || active.receipt.aborted.Load() || active.receipt.finishing.Load() {
		return 0, errReceipt
	}
	n, writeErr := c.Conn.Write(data)
	if n < 0 || n > len(data) {
		n, writeErr = 0, errReceipt
	}
	complete, shapeErr := active.consume(data[:n])
	if writeErr == nil && n != len(data) {
		writeErr = io.ErrShortWrite
	}
	if active.receipt.aborted.Load() && writeErr == nil {
		writeErr = errReceipt
	}
	if writeErr != nil || shapeErr != nil {
		_ = c.Close()
		failure := errors.Join(writeErr, shapeErr)
		return n, errors.Join(failure, active.receipt.finish(failure))
	}
	if complete {
		if err := active.receipt.finish(nil); err != nil {
			_ = c.Close()
			return n, err
		}
		c.ownerMu.Lock()
		c.owner = nil
		c.ownerMu.Unlock()
		c.active = nil
	}
	return n, nil
}

func (w *wireWrite) consume(data []byte) (bool, error) {
	if !w.headDone {
		take := min(len(data), maxHeaderBytes-len(w.header))
		w.header = append(w.header, data[:take]...)
		data = data[take:]
		end := bytes.Index(w.header, []byte("\r\n\r\n"))
		if end < 0 {
			if len(w.header) == maxHeaderBytes {
				return false, errReceipt
			}
			return false, nil
		}
		if err := w.validateHeaders(w.header[:end]); err != nil {
			return false, err
		}
		w.headDone = true
		if err := w.consumeBody(w.header[end+4:]); err != nil {
			return false, err
		}
		w.header = nil
	}
	if err := w.consumeBody(data); err != nil {
		return false, err
	}
	if w.bodyBytes != len(w.receipt.body) {
		return false, nil
	}
	if !bytes.Equal(w.digest.Sum(nil), w.receipt.digest[:]) {
		return false, errReceipt
	}
	return true, nil
}

func (w *wireWrite) consumeBody(data []byte) error {
	if len(data) > len(w.receipt.body)-w.bodyBytes {
		return errReceipt
	}
	_, _ = w.digest.Write(data)
	w.bodyBytes += len(data)
	return nil
}

func (w *wireWrite) validateHeaders(raw []byte) error {
	lines := strings.Split(string(raw), "\r\n")
	if len(lines) < 2 || lines[0] != "POST "+w.receipt.requestURI+" HTTP/1.1" {
		return errReceipt
	}
	fields := make(map[string]string, len(lines)-1)
	for _, line := range lines[1:] {
		name, value, exists := strings.Cut(line, ":")
		if !exists || name == "" {
			return errReceipt
		}
		for _, ch := range name {
			if ch > 127 || !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", ch)) {
				return errReceipt
			}
		}
		for _, ch := range value {
			if ch < 32 && ch != '\t' || ch == 127 {
				return errReceipt
			}
		}
		name, value = strings.ToLower(name), strings.Trim(value, " \t")
		if _, duplicate := fields[name]; duplicate {
			return errReceipt
		}
		switch name {
		case "transfer-encoding", "trailer", "expect", "idempotency-key", "x-idempotency-key", "upgrade":
			return errReceipt
		}
		fields[name] = value
	}
	if fields["host"] != w.receipt.host || fields["content-length"] != strconv.Itoa(len(w.receipt.body)) ||
		strings.Contains(strings.ToLower(fields["connection"]), "upgrade") {
		return errReceipt
	}
	return nil
}
