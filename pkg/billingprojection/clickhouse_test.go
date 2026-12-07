package billingprojection

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testProjectionEvent(t *testing.T) Event {
	t.Helper()
	e := Event{Namespace: "isolated_a", RequestID: "fixture-1", UserID: 7, Source: "wallet", ActualQuota: 14, SettledAt: 1764547501, Version: 1}
	require.NoError(t, e.Seal())
	return e
}

func testProjectionSink(t *testing.T, endpoint string) *Sink {
	t.Helper()
	u, err := url.Parse(endpoint)
	require.NoError(t, err)
	s, err := New(Config{Endpoint: endpoint, AllowedHostname: u.Hostname(), Database: "analytics", Table: "billing_events", Namespace: "isolated_a", AllowLoopbackHTTP: true, Timeout: time.Second})
	require.NoError(t, err)
	return s
}

func TestProjectionSinkValidation(t *testing.T) {
	for _, endpoint := range []string{"http://localhost:8123", "http://example.org", "https://u:p@example.org", "https://example.org/path", "https://example.org/?query=DROP", "https://example.org/#x"} {
		u, _ := url.Parse(endpoint)
		host := "example.org"
		if u != nil {
			host = u.Hostname()
		}
		_, err := New(Config{Endpoint: endpoint, AllowedHostname: host, Database: "a", Table: "b", Namespace: "c", AllowLoopbackHTTP: true, Timeout: time.Second})
		require.Error(t, err, endpoint)
	}
	_, err := New(Config{Endpoint: "https://example.org", AllowedHostname: "other.example", Database: "a", Table: "b", Namespace: "c", Timeout: time.Second})
	require.Error(t, err)
}

func TestProjectionSinkSynchronousConfirmationAndMinimizedPayload(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "1", r.URL.Query().Get("wait_end_of_query"))
		require.Equal(t, "0", r.URL.Query().Get("async_insert"))
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "token_id")
		require.NotContains(t, string(raw), "key")
		require.NotContains(t, string(raw), "prompt")
		var decoded Event
		require.NoError(t, json.Unmarshal(raw, &decoded))
		require.Equal(t, testProjectionEvent(t), decoded)
		w.Header().Set("X-ClickHouse-Query-Id", r.URL.Query().Get("query_id"))
		w.WriteHeader(200)
	}))
	defer server.Close()
	sink := testProjectionSink(t, server.URL)
	require.NoError(t, sink.Insert(t.Context(), []Event{testProjectionEvent(t)}))
	require.EqualValues(t, 1, calls.Load())
}

func TestProjectionSinkRejectsUnconfirmedAndDoesNotRedirect(t *testing.T) {
	for _, mode := range []string{"missing-id", "wrong-id", "body-error", "http-error", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("X-ClickHouse-Query-Id", r.URL.Query().Get("query_id"))
				switch mode {
				case "missing-id":
					w.Header().Del("X-ClickHouse-Query-Id")
				case "wrong-id":
					w.Header().Set("X-ClickHouse-Query-Id", "not-ours")
				case "body-error":
					io.WriteString(w, "Code: exception")
				case "http-error":
					w.WriteHeader(503)
				case "redirect":
					w.Header().Set("Location", "/redirect")
					w.WriteHeader(307)
				}
			}))
			defer server.Close()
			require.Error(t, testProjectionSink(t, server.URL).Insert(t.Context(), []Event{testProjectionEvent(t)}))
			require.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestProjectionExportHashIsOnlyWireFields(t *testing.T) {
	e := testProjectionEvent(t)
	changed := e
	changed.UserID++
	require.NoError(t, changed.Seal())
	require.NotEqual(t, e.PayloadHash, changed.PayloadHash)
	raw, err := json.Marshal(e)
	require.NoError(t, err)
	require.False(t, strings.Contains(string(raw), "TokenID"))
	bad := e
	bad.PayloadHash = strings.Repeat("a", 64)
	require.Error(t, testProjectionSink(t, "http://127.0.0.1:1").Insert(t.Context(), []Event{bad})) // Validation fails before dial.
}

func TestProjectionExportRejectsImpossibleChargeBeforeNetwork(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("X-ClickHouse-Query-Id", r.URL.Query().Get("query_id"))
	}))
	t.Cleanup(server.Close)
	sink := testProjectionSink(t, server.URL)
	for _, quota := range []int64{0, int64(common.MaxQuota)} {
		event := testProjectionEvent(t)
		event.ActualQuota = quota
		require.NoError(t, event.Seal())
		require.NoError(t, sink.Insert(t.Context(), []Event{event}))
	}
	assert.EqualValues(t, 2, calls.Load())
	for _, quota := range []int64{-1, int64(common.MaxQuota) + 1, math.MaxInt64} {
		event := testProjectionEvent(t)
		event.ActualQuota = quota
		require.Error(t, event.Seal(), "impossible committed single-request quota %d", quota)
		// A valid leading sibling must not be sent before the entire batch is checked.
		require.Error(t, sink.Insert(t.Context(), []Event{testProjectionEvent(t), event}))
	}
	assert.EqualValues(t, 2, calls.Load(), "invalid batch made no HTTP request")
}
