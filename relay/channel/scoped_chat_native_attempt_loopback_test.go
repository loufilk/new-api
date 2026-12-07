//go:build newapi_scoped_chat_transport_qa

package channel

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Opt-in isolated transport only: ACK callbacks are synthetic, never PG proof.
func scopedChatNativeLoopbackAttempt(t *testing.T, handler http.Handler) (*scopedChatNativeAttempt, *scopedChatNativeWireReceipt, *httptest.Server) {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.StartTLS()
	t.Cleanup(func() { server.CloseClientConnections(); server.Close() })
	target, err := url.Parse(server.URL + scopedChatNativeWirePath)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", target.Hostname())
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	source := &scopedChatNativeWireSource{policy: scopedChatNativeFixtureTarget{*target, roots}}
	receipt, err := source.prepareWire([]byte(scopedChatNativeFixtureBody), scopedChatNativeWireExpectation{"gpt-4.1", 24, false})
	require.NoError(t, err)
	attempt, err := newScopedChatNativeAttempt(source, receipt)
	require.NoError(t, err)
	return attempt, receipt, server
}

const scopedChatNativeLoopbackResponse = `{"id":"synthetic","object":"chat.completion","choices":[{"message":{"role":"assistant","content":"fixture"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":2,"total_tokens":11}}`

type scopedChatNativeLoopbackRequest struct {
	method, path, body, auth, accept, idempotency string
	readErr                                       error
}

func TestScopedChatNativeLoopbackExactBytesAndOneUse(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("https_proxy", "http://127.0.0.1:1")
	var sends, claims atomic.Int32
	requests := make(chan scopedChatNativeLoopbackRequest, 2)
	attempt, original, server := scopedChatNativeLoopbackAttempt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sends.Add(1)
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		requests <- scopedChatNativeLoopbackRequest{r.Method, r.URL.Path, string(body), r.Header.Get("Authorization"), r.Header.Get("Accept"), r.Header.Get("Idempotency-Key"), err}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, scopedChatNativeLoopbackResponse)
	}))
	original.decoded[0] = '!'
	original.target = "https://invalid.example/"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	copied := *attempt
	authorize := func(_ context.Context, binding scopedChatNativeDispatchBinding) error {
		claims.Add(1)
		require.Equal(t, "POST", binding.method)
		require.Equal(t, server.URL+scopedChatNativeWirePath, binding.target)
		require.Equal(t, sha256.Sum256([]byte(scopedChatNativeFixtureBody)), binding.body)
		return nil
	}
	result, err := attempt.send(ctx, authorize)
	require.NoError(t, err)
	require.True(t, result.ClaimAcknowledged)
	require.True(t, result.Entered)
	require.True(t, result.Completed)
	require.Equal(t, http.StatusOK, result.Status)
	require.Equal(t, []byte(scopedChatNativeLoopbackResponse), result.response.body)
	require.Equal(t, sha256.Sum256(result.response.body), result.response.digest)
	request := <-requests
	require.NoError(t, request.readErr)
	require.Equal(t, "POST", request.method)
	require.Equal(t, scopedChatNativeWirePath, request.path)
	require.Equal(t, scopedChatNativeFixtureBody, request.body)
	require.Empty(t, request.auth)
	require.Equal(t, "application/json", request.accept)
	require.Empty(t, request.idempotency)
	_, err = copied.send(ctx, authorize)
	require.ErrorIs(t, err, errScopedChatNativeAttempt)
	require.Equal(t, int32(1), sends.Load())
	require.Equal(t, int32(1), claims.Load())
}

func TestScopedChatNativeLoopbackConcurrentCopiedWrapperHasSingleSend(t *testing.T) {
	var sends, claims atomic.Int32
	attempt, _, _ := scopedChatNativeLoopbackAttempt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sends.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, scopedChatNativeLoopbackResponse)
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	copied := *attempt
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, wrapper := range []*scopedChatNativeAttempt{attempt, &copied} {
		go func(a *scopedChatNativeAttempt) {
			<-start
			_, err := a.send(ctx, func(context.Context, scopedChatNativeDispatchBinding) error { claims.Add(1); return nil })
			results <- err
		}(wrapper)
	}
	close(start)
	first, second := <-results, <-results
	require.True(t, (first == nil) != (second == nil))
	require.Equal(t, int32(1), claims.Load())
	require.Equal(t, int32(1), sends.Load())
}

func TestScopedChatNativeLoopbackRedirectDoesNotReachSecondTarget(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var sends, redirected atomic.Int32
			second := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				redirected.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			t.Cleanup(second.Close)
			attempt, _, _ := scopedChatNativeLoopbackAttempt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sends.Add(1)
				w.Header().Set("Location", second.URL+scopedChatNativeWirePath)
				w.WriteHeader(status)
			}))
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			result, err := attempt.send(ctx, func(context.Context, scopedChatNativeDispatchBinding) error { return nil })
			require.ErrorIs(t, err, errScopedChatNativeAttempt)
			require.True(t, result.Entered)
			require.False(t, result.Completed)
			require.Equal(t, status, result.Status)
			require.Equal(t, int32(1), sends.Load())
			require.Zero(t, redirected.Load())
		})
	}
}

func TestScopedChatNativeLoopbackInvalidResponseNeverCompletes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(http.ResponseWriter)
	}{
		{"truncated", func(w http.ResponseWriter) { w.Header().Set("Content-Length", "1000"); _, _ = io.WriteString(w, `{}`) }},
		{"declared too large", func(w http.ResponseWriter) {
			w.Header().Set("Content-Length", strconv.Itoa(scopedChatNativeResponseLimit+1))
			_, _ = io.WriteString(w, `{}`)
		}},
		{"chunked too large", func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			chunk := []byte(strings.Repeat("x", 8192))
			for range scopedChatNativeResponseLimit/len(chunk) + 1 {
				if _, err := w.Write(chunk); err != nil {
					return
				}
			}
		}},
		{"trailer", func(w http.ResponseWriter) {
			w.Header().Set("Trailer", "X-Synthetic-Usage")
			_, _ = io.WriteString(w, scopedChatNativeLoopbackResponse)
			w.Header().Set("X-Synthetic-Usage", "11")
		}},
		{"compression", func(w http.ResponseWriter) {
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = io.WriteString(w, scopedChatNativeLoopbackResponse)
		}},
		{"wrong content type", func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, scopedChatNativeLoopbackResponse)
		}},
		{"two content types", func(w http.ResponseWriter) {
			w.Header().Add("Content-Type", "application/json")
			_, _ = io.WriteString(w, scopedChatNativeLoopbackResponse)
		}},
		{"empty", func(w http.ResponseWriter) { w.WriteHeader(http.StatusOK) }},
		{"upstream rejected", func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadRequest); _, _ = io.WriteString(w, `{}`) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sends atomic.Int32
			attempt, _, _ := scopedChatNativeLoopbackAttempt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sends.Add(1)
				w.Header().Set("Content-Type", "application/json")
				tc.write(w)
			}))
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			result, err := attempt.send(ctx, func(context.Context, scopedChatNativeDispatchBinding) error { return nil })
			require.ErrorIs(t, err, errScopedChatNativeAttempt)
			require.True(t, result.ClaimAcknowledged)
			require.True(t, result.Entered)
			require.False(t, result.Completed)
			require.Nil(t, result.response)
			require.Equal(t, int32(1), sends.Load())
		})
	}
}

func TestScopedChatNativeLoopbackCancelDuringBodyRemainsUnknownAndDoesNotRetry(t *testing.T) {
	var sends atomic.Int32
	headers := make(chan struct{})
	stop := make(chan struct{})
	attempt, _, _ := scopedChatNativeLoopbackAttempt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sends.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"choices":[`)
		w.(http.Flusher).Flush()
		close(headers)
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	t.Cleanup(func() { close(stop) })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	type outcome struct {
		result scopedChatNativeAttemptResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := attempt.send(ctx, func(context.Context, scopedChatNativeDispatchBinding) error { return nil })
		done <- outcome{result, err}
	}()
	select {
	case <-headers:
	case <-ctx.Done():
		t.Fatal("synthetic server never received request")
	}
	cancel()
	select {
	case got := <-done:
		require.ErrorIs(t, got.err, errScopedChatNativeAttempt)
		require.True(t, got.result.Entered)
		require.False(t, got.result.Completed)
		require.Nil(t, got.result.response)
	case <-time.After(5 * time.Second):
		t.Fatal("canceled send did not finish")
	}
	require.Equal(t, int32(1), sends.Load())
}

func TestScopedChatNativeLoopbackAmbiguousCloseNeverReplays(t *testing.T) {
	var sends atomic.Int32
	received := make(chan scopedChatNativeLoopbackRequest, 2)
	attempt, _, _ := scopedChatNativeLoopbackAttempt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sends.Add(1)
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		received <- scopedChatNativeLoopbackRequest{method: r.Method, body: string(body), readErr: err}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := attempt.send(ctx, func(context.Context, scopedChatNativeDispatchBinding) error { return nil })
	require.ErrorIs(t, err, errScopedChatNativeAttempt)
	require.True(t, result.ClaimAcknowledged)
	require.True(t, result.Entered)
	require.False(t, result.Completed)
	require.Zero(t, result.Status)
	require.Equal(t, int32(1), sends.Load())
	request := <-received
	require.NoError(t, request.readErr)
	require.Equal(t, "POST", request.method)
	require.Equal(t, scopedChatNativeFixtureBody, request.body)
}

func scopedChatNativeLoopbackStream(t *testing.T, handler http.Handler) (*scopedChatNativeAttempt, *httptest.Server) {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.StartTLS()
	t.Cleanup(func() { server.CloseClientConnections(); server.Close() })
	target, err := url.Parse(server.URL + scopedChatNativeWirePath)
	require.NoError(t, err)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	source := &scopedChatNativeWireSource{policy: scopedChatNativeFixtureTarget{*target, roots}}
	receipt, err := source.prepareWire([]byte(scopedChatNativeFixtureStream), scopedChatNativeWireExpectation{"gpt-4.1", 24, true})
	require.NoError(t, err)
	attempt, err := newScopedChatNativeStreamAttempt(source, receipt)
	require.NoError(t, err)
	return attempt, server
}

func TestScopedChatNativeLoopbackStreamReceivesIncrementallyAndWithholdsDONE(t *testing.T) {
	var sends atomic.Int32
	firstObserved := make(chan struct{})
	var once sync.Once
	wire := scopedChatSSEFixture(scopedChatSSEStart, scopedChatSSEText, scopedChatSSEFinish, scopedChatSSEUsageFrame, "[DONE]")
	attempt, _ := scopedChatNativeLoopbackStream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sends.Add(1)
		body, _ := io.ReadAll(r.Body)
		if string(body) != scopedChatNativeFixtureStream || r.Header.Get("Accept") != "text/event-stream" {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(scopedChatSSEFixture(scopedChatSSEStart))
		w.(http.Flusher).Flush()
		select {
		case <-firstObserved:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write(scopedChatSSEFixture(scopedChatSSEText, scopedChatSSEFinish, scopedChatSSEUsageFrame, "[DONE]"))
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sink := &scopedChatSSERecordingSink{onFrame: func() { once.Do(func() { close(firstObserved) }) }}
	result, err := attempt.sendStream(ctx, func(context.Context, scopedChatNativeDispatchBinding) error { return nil }, sink)
	require.NoError(t, err)
	require.True(t, result.Completed)
	require.NotNil(t, result.stream)
	require.Same(t, attempt.state, result.stream.state.attempt)
	require.Equal(t, ctx, result.stream.state.context)
	require.Nil(t, result.stream.state.permit, "synthetic acknowledgement is not a real permit")
	require.Equal(t, sha256.Sum256(wire), result.stream.state.evidence.responseDigest)
	require.Len(t, sink.frames, 2)
	require.Equal(t, scopedChatSSEFixture(scopedChatSSEFinish, scopedChatSSEUsageFrame, "[DONE]"), result.stream.state.evidence.terminalFrames)
	require.Equal(t, int32(1), sends.Load())
}

func TestScopedChatNativeLoopbackStreamPartialAndCancelNeverReplay(t *testing.T) {
	for _, cancelClient := range []bool{false, true} {
		t.Run(strconv.FormatBool(cancelClient), func(t *testing.T) {
			var sends atomic.Int32
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			attempt, _ := scopedChatNativeLoopbackStream(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sends.Add(1)
				_, _ = io.ReadAll(r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write(scopedChatSSEFixture(scopedChatSSEStart))
				w.(http.Flusher).Flush()
				if cancelClient {
					<-r.Context().Done()
				}
			}))
			sink := &scopedChatSSERecordingSink{}
			if cancelClient {
				sink.onFrame = cancel
			}
			copied := *attempt
			authorize := func(context.Context, scopedChatNativeDispatchBinding) error { return nil }
			result, err := attempt.sendStream(ctx, authorize, sink)
			require.ErrorIs(t, err, errScopedChatNativeAttempt)
			require.True(t, result.Entered)
			require.False(t, result.Completed)
			require.Nil(t, result.stream)
			_, err = copied.sendStream(ctx, authorize, sink)
			require.ErrorIs(t, err, errScopedChatNativeAttempt)
			require.Equal(t, int32(1), sends.Load())
		})
	}
}
