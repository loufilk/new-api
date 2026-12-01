package router

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const studioStorageTestToken = "studio-storage-test-token-0123456789abcdef"

// studioStorageUpstreamCall is one request the stand-in storage service got.
type studioStorageUpstreamCall struct {
	method string
	uri    string
	header http.Header
	body   string
}

// studioStorageUpstream stands in for the storage service and records what
// the gateway sent it.
type studioStorageUpstream struct {
	server *httptest.Server

	mu    sync.Mutex
	calls []studioStorageUpstreamCall
}

func (u *studioStorageUpstream) recorded() []studioStorageUpstreamCall {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]studioStorageUpstreamCall(nil), u.calls...)
}

// newStudioStorageGateway returns the studio storage routes as the signed-in
// user userID, configured to forward to a stand-in service that answers with
// respond.
func newStudioStorageGateway(t *testing.T, userID int, respond http.HandlerFunc) (*gin.Engine, *studioStorageUpstream) {
	t.Helper()
	upstream := &studioStorageUpstream{}
	upstream.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		upstream.mu.Lock()
		upstream.calls = append(upstream.calls, studioStorageUpstreamCall{
			method: r.Method, uri: r.RequestURI, header: r.Header.Clone(), body: string(body),
		})
		upstream.mu.Unlock()
		respond(w, r)
	}))
	t.Cleanup(upstream.server.Close)

	savedURL, savedToken, savedMax := common.StudioStorageURL, common.StudioStorageToken, common.StudioStorageMaxRecordBytes
	savedMode := gin.Mode()
	t.Cleanup(func() {
		common.StudioStorageURL, common.StudioStorageToken, common.StudioStorageMaxRecordBytes = savedURL, savedToken, savedMax
		gin.SetMode(savedMode)
	})
	common.StudioStorageURL, common.StudioStorageToken = upstream.server.URL, studioStorageTestToken
	common.StudioStorageMaxRecordBytes = 64

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/api/studio/storage")
	// Stands in for middleware.UserAuth, which sets the same context value.
	group.Use(func(c *gin.Context) { c.Set("id", userID) })
	registerStudioStorageRoutes(group)
	return engine, upstream
}

func studioStorageRequest(engine *gin.Engine, method, target string, body io.Reader, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	for name, value := range header {
		req.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)
	return recorder
}

func studioStorageErrorCode(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Success *bool  `json:"success"`
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &body), "body: %s", recorder.Body.String())
	require.NotNil(t, body.Success)
	assert.False(t, *body.Success)
	assert.NotEmpty(t, body.Message)
	return body.Code
}

func TestStudioStorageForwardsAsTheAuthenticatedUser(t *testing.T) {
	engine, upstream := newStudioStorageGateway(t, 42, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/usage"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"bytes":10,"limit":100}`)
		case r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"items":[{"id":"a"}]}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})

	cases := []struct {
		name        string
		method      string
		target      string
		body        string
		contentType string
		wantStatus  int
		wantBody    string
		wantURI     string
	}{
		{"list records", http.MethodGet, "/api/studio/storage/records/assets", "", "", http.StatusOK, `{"items":[{"id":"a"}]}`, "/v1/users/42/records/assets"},
		{"put record", http.MethodPut, "/api/studio/storage/records/canvases/canvas:1", `{"id":"canvas:1"}`, "application/json", http.StatusNoContent, "", "/v1/users/42/records/canvases/canvas:1"},
		{"delete record", http.MethodDelete, "/api/studio/storage/records/tasks/t-1", "", "", http.StatusNoContent, "", "/v1/users/42/records/tasks/t-1"},
		{"put preferences", http.MethodPut, "/api/studio/storage/records/preferences/studio", `{"welcomeSeen":true}`, "application/json", http.StatusNoContent, "", "/v1/users/42/records/preferences/studio"},
		{"put blob", http.MethodPut, "/api/studio/storage/blobs/asset:9", "\x89PNG-bytes", "image/png", http.StatusNoContent, "", "/v1/users/42/blobs/asset:9"},
		{"delete blob", http.MethodDelete, "/api/studio/storage/blobs/asset:9", "", "", http.StatusNoContent, "", "/v1/users/42/blobs/asset:9"},
		{"usage", http.MethodGet, "/api/studio/storage/usage", "", "", http.StatusOK, `{"bytes":10,"limit":100}`, "/v1/users/42/usage"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(upstream.recorded())
			header := map[string]string{
				// None of these may reach the storage service.
				"Cookie":          "session=browser-session",
				"Authorization":   "Bearer browser-credential",
				"New-Api-User":    "7",
				"X-Forwarded-For": "203.0.113.9",
			}
			if tc.contentType != "" {
				header["Content-Type"] = tc.contentType
			}
			recorder := studioStorageRequest(engine, tc.method, tc.target, strings.NewReader(tc.body), header)

			require.Equal(t, tc.wantStatus, recorder.Code, "body: %s", recorder.Body.String())
			assert.Equal(t, tc.wantBody, recorder.Body.String())
			assert.Equal(t, "private, no-store", recorder.Header().Get("Cache-Control"))
			assert.Equal(t, "nosniff", recorder.Header().Get("X-Content-Type-Options"))

			calls := upstream.recorded()
			require.Len(t, calls, before+1)
			call := calls[before]
			assert.Equal(t, tc.method, call.method)
			assert.Equal(t, tc.wantURI, call.uri)
			assert.Equal(t, tc.body, call.body)
			assert.Equal(t, "Bearer "+studioStorageTestToken, call.header.Get("Authorization"))
			assert.Equal(t, tc.contentType, call.header.Get("Content-Type"))
			for _, name := range []string{"Cookie", "New-Api-User", "X-Forwarded-For"} {
				assert.Empty(t, call.header.Get(name), "%s reached the storage service", name)
			}
		})
	}
}

func TestStudioStorageCannotReachAnotherUser(t *testing.T) {
	engine, upstream := newStudioStorageGateway(t, 42, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// Every attempt names user 7 somewhere. Whatever the gateway answers, the
	// storage service must only ever be asked about user 42.
	attempts := []struct {
		method string
		target string
		header map[string]string
	}{
		{http.MethodGet, "/api/studio/storage/records/assets?uid=7&user_id=7&id=7", nil},
		{http.MethodGet, "/api/studio/storage/usage?uid=7", nil},
		{http.MethodGet, "/api/studio/storage/usage", map[string]string{"New-Api-User": "7", "X-User-Id": "7", "X-Forwarded-User": "7"}},
		{http.MethodGet, "/api/studio/storage/blobs/..", nil},
		{http.MethodGet, "/api/studio/storage/blobs/%2e%2e", nil},
		{http.MethodGet, "/api/studio/storage/blobs/..%2F..%2F7%2Fblobs%2Fasset:1", nil},
		{http.MethodGet, "/api/studio/storage/blobs/../../7/blobs/asset:1", nil},
		{http.MethodGet, "/api/studio/storage/blobs/asset:1%3Fuid=7", nil},
		{http.MethodGet, "/api/studio/storage/blobs/asset:1%23", nil},
		{http.MethodGet, "/api/studio/storage/records/..%2F..%2F7%2Frecords%2Fassets", nil},
		{http.MethodGet, "/api/studio/storage/records/../../7/records/assets", nil},
		{http.MethodPut, "/api/studio/storage/records/assets/..%2F..%2F..%2F7%2Frecords%2Fassets%2Fa", nil},
		{http.MethodPut, "/api/studio/storage/records/assets/%2e%2e", nil},
		{http.MethodDelete, "/api/studio/storage/records/assets/..", nil},
		{http.MethodDelete, "/api/studio/storage/blobs/7%2Fblobs%2Fasset:1", nil},
		{http.MethodDelete, "/api/studio/storage/blobs/asset:1%00", nil},
		{http.MethodDelete, "/api/studio/storage/blobs/asset:1%0d%0aX-User:%207", nil},
	}
	for _, attempt := range attempts {
		recorder := studioStorageRequest(engine, attempt.method, attempt.target, strings.NewReader(`{}`), attempt.header)
		assert.NotEqual(t, http.StatusInternalServerError, recorder.Code, "%s %s", attempt.method, attempt.target)
	}

	calls := upstream.recorded()
	// The first three are well-formed requests with misleading extras and are
	// forwarded; the rest never leave the gateway.
	require.Len(t, calls, 3)
	assert.Equal(t, "/v1/users/42/records/assets", calls[0].uri)
	assert.Equal(t, "/v1/users/42/usage", calls[1].uri)
	assert.Equal(t, "/v1/users/42/usage", calls[2].uri)
	for _, call := range calls {
		for name := range call.header {
			assert.NotContains(t, []string{"New-Api-User", "X-User-Id", "X-Forwarded-User"}, name)
		}
	}
}

func TestStudioStorageRejectsInvalidNamesWithoutCallingUpstream(t *testing.T) {
	engine, upstream := newStudioStorageGateway(t, 42, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	long := strings.Repeat("a", 129)

	cases := []struct{ name, method, target string }{
		{"unknown collection", http.MethodGet, "/api/studio/storage/records/secrets"},
		{"collection case", http.MethodGet, "/api/studio/storage/records/Assets"},
		{"collection dot dot", http.MethodGet, "/api/studio/storage/records/%2e%2e"},
		{"unknown collection on put", http.MethodPut, "/api/studio/storage/records/blobs/a"},
		{"unknown collection on delete", http.MethodDelete, "/api/studio/storage/records/users/a"},
		{"id dot", http.MethodPut, "/api/studio/storage/records/assets/."},
		{"id dot dot", http.MethodPut, "/api/studio/storage/records/assets/.."},
		{"id encoded dot dot", http.MethodDelete, "/api/studio/storage/records/assets/%2e%2e"},
		{"id space", http.MethodPut, "/api/studio/storage/records/assets/a%20b"},
		{"id percent", http.MethodPut, "/api/studio/storage/records/assets/a%25b"},
		{"id too long", http.MethodPut, "/api/studio/storage/records/assets/" + long},
		{"key dot dot", http.MethodGet, "/api/studio/storage/blobs/.."},
		{"key encoded dot dot", http.MethodPut, "/api/studio/storage/blobs/%2e%2e"},
		{"key backslash", http.MethodGet, "/api/studio/storage/blobs/a%5Cb"},
		{"key unicode", http.MethodPut, "/api/studio/storage/blobs/%E4%B8%87"},
		{"key question mark", http.MethodDelete, "/api/studio/storage/blobs/a%3Fb"},
		{"key too long", http.MethodDelete, "/api/studio/storage/blobs/" + long},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := studioStorageRequest(engine, tc.method, tc.target, strings.NewReader(`{}`), map[string]string{"Content-Type": "image/png"})
			require.Equal(t, http.StatusBadRequest, recorder.Code, "body: %s", recorder.Body.String())
			assert.Equal(t, "studio_storage_invalid_name", studioStorageErrorCode(t, recorder))
		})
	}
	assert.Empty(t, upstream.recorded())

	// The longest and most punctuated name the contract allows is forwarded as is.
	edge := strings.Repeat("a", 120) + "_.:-A9.."
	recorder := studioStorageRequest(engine, http.MethodDelete, "/api/studio/storage/blobs/"+edge, nil, nil)
	require.Equal(t, http.StatusNoContent, recorder.Code)
	calls := upstream.recorded()
	require.Len(t, calls, 1)
	assert.Equal(t, "/v1/users/42/blobs/"+edge, calls[0].uri)
}

func TestStudioStorageRecordCapIsEnforcedAtTheGateway(t *testing.T) {
	engine, upstream := newStudioStorageGateway(t, 42, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	atLimit := `{"p":"` + strings.Repeat("a", 64-8) + `"}`
	overLimit := `{"p":"` + strings.Repeat("a", 64-7) + `"}`

	recorder := studioStorageRequest(engine, http.MethodPut, "/api/studio/storage/records/assets/a", strings.NewReader(atLimit), nil)
	require.Equal(t, http.StatusNoContent, recorder.Code)

	// With a Content-Length, and chunked with none.
	for _, body := range []io.Reader{strings.NewReader(overLimit), io.MultiReader(strings.NewReader(overLimit))} {
		recorder := studioStorageRequest(engine, http.MethodPut, "/api/studio/storage/records/assets/a", body, nil)
		require.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code, "body: %s", recorder.Body.String())
		assert.Equal(t, "studio_storage_record_too_large", studioStorageErrorCode(t, recorder))
	}

	calls := upstream.recorded()
	require.Len(t, calls, 1)
	assert.Equal(t, atLimit, calls[0].body)

	// The record cap does not apply to blobs.
	blob := strings.Repeat("b", 4096)
	recorder = studioStorageRequest(engine, http.MethodPut, "/api/studio/storage/blobs/asset:1", io.MultiReader(strings.NewReader(blob)), map[string]string{"Content-Type": "video/mp4"})
	require.Equal(t, http.StatusNoContent, recorder.Code)
	calls = upstream.recorded()
	require.Len(t, calls, 2)
	assert.Equal(t, blob, calls[1].body)
	assert.Equal(t, "video/mp4", calls[1].header.Get("Content-Type"))
}

func TestStudioStorageDisabled(t *testing.T) {
	const token = studioStorageTestToken
	configs := []struct{ name, url, token string }{
		{"nothing configured", "", ""},
		{"url only", "http://127.0.0.1:1", ""},
		{"token only", "", token},
	}
	routes := []struct{ method, target string }{
		{http.MethodGet, "/api/studio/storage/records/assets"},
		{http.MethodPut, "/api/studio/storage/records/assets/a"},
		{http.MethodDelete, "/api/studio/storage/records/assets/a"},
		{http.MethodPut, "/api/studio/storage/blobs/asset:1"},
		{http.MethodGet, "/api/studio/storage/blobs/asset:1"},
		{http.MethodDelete, "/api/studio/storage/blobs/asset:1"},
		{http.MethodGet, "/api/studio/storage/usage"},
	}
	for _, config := range configs {
		t.Run(config.name, func(t *testing.T) {
			engine, upstream := newStudioStorageGateway(t, 42, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
			common.StudioStorageURL, common.StudioStorageToken = config.url, config.token

			status := studioStorageRequest(engine, http.MethodGet, "/api/studio/storage/status", nil, nil)
			require.Equal(t, http.StatusOK, status.Code)
			assert.JSONEq(t, `{"success":true,"message":"","data":{"enabled":false}}`, status.Body.String())

			for _, route := range routes {
				recorder := studioStorageRequest(engine, route.method, route.target, strings.NewReader(`{}`), nil)
				require.Equal(t, http.StatusServiceUnavailable, recorder.Code, "%s %s", route.method, route.target)
				assert.JSONEq(t, `{"success":false,"message":"Studio storage is not configured","code":"studio_storage_disabled"}`, recorder.Body.String())
			}
			assert.Empty(t, upstream.recorded())
		})
	}
}

func TestStudioStorageStatusEnabledIsNotProxied(t *testing.T) {
	engine, upstream := newStudioStorageGateway(t, 42, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	status := studioStorageRequest(engine, http.MethodGet, "/api/studio/storage/status", nil, nil)
	require.Equal(t, http.StatusOK, status.Code)
	assert.JSONEq(t, `{"success":true,"message":"","data":{"enabled":true}}`, status.Body.String())
	assert.Empty(t, upstream.recorded())
}

func TestStudioStorageUpstreamFailuresAnswer502(t *testing.T) {
	routes := []struct{ method, target string }{
		{http.MethodGet, "/api/studio/storage/records/assets"},
		{http.MethodPut, "/api/studio/storage/records/assets/a"},
		{http.MethodPut, "/api/studio/storage/blobs/asset:1"},
		{http.MethodGet, "/api/studio/storage/blobs/asset:1"},
		{http.MethodGet, "/api/studio/storage/usage"},
	}
	// A service that rejects the gateway's token or redirects is a gateway
	// configuration fault: the browser must not see 401 (which the dashboard
	// reads as an expired session) or be sent elsewhere.
	failures := []struct {
		name    string
		respond http.HandlerFunc
		down    bool
	}{
		{name: "service down", down: true},
		{name: "token rejected", respond: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"unauthorized","message":"got `+r.Header.Get("Authorization")+`"}}`)
		}},
		{name: "redirect", respond: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://elsewhere.invalid/steal", http.StatusTemporaryRedirect)
		}},
	}
	for _, failure := range failures {
		t.Run(failure.name, func(t *testing.T) {
			respond := failure.respond
			if respond == nil {
				respond = func(http.ResponseWriter, *http.Request) {}
			}
			engine, upstream := newStudioStorageGateway(t, 42, respond)
			if failure.down {
				upstream.server.Close()
			}
			for _, route := range routes {
				recorder := studioStorageRequest(engine, route.method, route.target, strings.NewReader(`{}`), map[string]string{"Content-Type": "image/png"})
				require.Equal(t, http.StatusBadGateway, recorder.Code, "%s %s: %s", route.method, route.target, recorder.Body.String())
				assert.Equal(t, "studio_storage_unavailable", studioStorageErrorCode(t, recorder))
				assert.NotContains(t, recorder.Body.String(), studioStorageTestToken)
				assert.NotContains(t, recorder.Body.String(), upstream.server.URL)
				assert.Empty(t, recorder.Header().Get("Location"))
			}
			for _, call := range upstream.recorded() {
				assert.NotContains(t, call.uri, "steal", "the gateway followed a redirect")
			}
		})
	}
}

func TestStudioStorageBlobHeadersBothWays(t *testing.T) {
	const payload = "0123456789abcdefghij"
	engine, upstream := newStudioStorageGateway(t, 42, func(w http.ResponseWriter, r *http.Request) {
		// Headers a storage service or a proxy in front of it might add.
		w.Header().Set("Set-Cookie", "upstream=1; Path=/")
		w.Header().Set("X-Upstream-Internal", "10.0.0.5")
		w.Header().Set("Server", "studio-storage")
		w.Header().Set("Content-Disposition", `inline; filename="x.html"`)
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Last-Modified", "Tue, 01 Dec 2026 10:00:00 GMT")
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Header.Get("Range") == "bytes=5-9" {
			w.Header().Set("Content-Range", "bytes 5-9/20")
			w.Header().Set("Content-Length", "5")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.WriteString(w, payload[5:10])
			return
		}
		w.Header().Set("Content-Length", "20")
		_, _ = io.WriteString(w, payload)
	})

	ranged := studioStorageRequest(engine, http.MethodGet, "/api/studio/storage/blobs/clip", nil, map[string]string{
		"Range":           "bytes=5-9",
		"Accept-Encoding": "gzip",
	})
	require.Equal(t, http.StatusPartialContent, ranged.Code)
	assert.Equal(t, "56789", ranged.Body.String())
	assert.Equal(t, "bytes 5-9/20", ranged.Header().Get("Content-Range"))
	assert.Equal(t, "5", ranged.Header().Get("Content-Length"))

	whole := studioStorageRequest(engine, http.MethodGet, "/api/studio/storage/blobs/clip", nil, nil)
	require.Equal(t, http.StatusOK, whole.Code)
	assert.Equal(t, payload, whole.Body.String())
	assert.Equal(t, "20", whole.Header().Get("Content-Length"))
	assert.Empty(t, whole.Header().Get("Content-Range"))

	calls := upstream.recorded()
	require.Len(t, calls, 2)
	assert.Equal(t, "bytes=5-9", calls[0].header.Get("Range"))
	assert.Empty(t, calls[1].header.Get("Range"))

	for _, recorder := range []*httptest.ResponseRecorder{ranged, whole} {
		header := recorder.Header()
		assert.Equal(t, "video/mp4", header.Get("Content-Type"))
		assert.Equal(t, "bytes", header.Get("Accept-Ranges"))
		assert.Equal(t, `"v1"`, header.Get("ETag"))
		assert.Equal(t, "Tue, 01 Dec 2026 10:00:00 GMT", header.Get("Last-Modified"))
		assert.Equal(t, "private, no-cache", header.Get("Cache-Control"))
		assert.Equal(t, "nosniff", header.Get("X-Content-Type-Options"))
		assert.Equal(t, "sandbox; default-src 'none'", header.Get("Content-Security-Policy"))
		assert.Empty(t, header.Get("Content-Encoding"))
		for _, name := range []string{"Set-Cookie", "X-Upstream-Internal", "Server", "Content-Disposition"} {
			assert.Empty(t, header.Get(name), "%s came back from the storage service", name)
		}
	}
}

func TestStudioStorageBlobIsRevalidatedInsteadOfDownloadedAgain(t *testing.T) {
	const payload = "0123456789abcdefghij"
	const etag, modified = `"v1"`, "Tue, 01 Dec 2026 10:00:00 GMT"
	engine, upstream := newStudioStorageGateway(t, 42, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/records/") {
			// A storage service never answers a record read this way.
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		w.Header().Set("Last-Modified", modified)
		if r.Header.Get("If-None-Match") == etag || r.Header.Get("If-Modified-Since") == modified {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, payload)
	})

	first := studioStorageRequest(engine, http.MethodGet, "/api/studio/storage/blobs/asset:1", nil, nil)
	require.Equal(t, http.StatusOK, first.Code)
	assert.Equal(t, payload, first.Body.String())
	assert.Equal(t, "private, no-cache", first.Header().Get("Cache-Control"))

	conditions := []map[string]string{
		{"If-None-Match": first.Header().Get("ETag")},
		{"If-Modified-Since": first.Header().Get("Last-Modified")},
	}
	for _, condition := range conditions {
		again := studioStorageRequest(engine, http.MethodGet, "/api/studio/storage/blobs/asset:1", nil, condition)
		require.Equal(t, http.StatusNotModified, again.Code, "%v", condition)
		assert.Empty(t, again.Body.String())
		assert.Equal(t, etag, again.Header().Get("ETag"))
		assert.Equal(t, modified, again.Header().Get("Last-Modified"))
		assert.Equal(t, "private, no-cache", again.Header().Get("Cache-Control"))
		assert.Equal(t, "sandbox; default-src 'none'", again.Header().Get("Content-Security-Policy"))
	}

	stale := studioStorageRequest(engine, http.MethodGet, "/api/studio/storage/blobs/asset:1", nil, map[string]string{"If-None-Match": `"v0"`})
	require.Equal(t, http.StatusOK, stale.Code)
	assert.Equal(t, payload, stale.Body.String())

	// Records are never cached, so their conditions stay at the gateway and a
	// 304 for one is a service fault.
	records := studioStorageRequest(engine, http.MethodGet, "/api/studio/storage/records/assets", nil, map[string]string{"If-None-Match": etag})
	require.Equal(t, http.StatusBadGateway, records.Code)

	calls := upstream.recorded()
	require.Len(t, calls, 5)
	assert.Empty(t, calls[0].header.Get("If-None-Match"))
	assert.Equal(t, etag, calls[1].header.Get("If-None-Match"))
	assert.Equal(t, modified, calls[2].header.Get("If-Modified-Since"))
	assert.Empty(t, calls[4].header.Get("If-None-Match"))
}

func TestStudioStoragePassesServiceErrorsThrough(t *testing.T) {
	const quotaBody = `{"error":{"code":"quota_exceeded","message":"The user's storage quota is exceeded."}}`
	engine, _ := newStudioStorageGateway(t, 42, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"The blob does not exist."}}`)
			return
		}
		w.WriteHeader(http.StatusInsufficientStorage)
		_, _ = io.WriteString(w, quotaBody)
	})

	put := studioStorageRequest(engine, http.MethodPut, "/api/studio/storage/blobs/asset:1", strings.NewReader("data"), map[string]string{"Content-Type": "image/png"})
	require.Equal(t, http.StatusInsufficientStorage, put.Code)
	assert.Equal(t, quotaBody, put.Body.String())
	assert.Equal(t, "application/json", put.Header().Get("Content-Type"))

	get := studioStorageRequest(engine, http.MethodGet, "/api/studio/storage/blobs/asset:1", nil, nil)
	require.Equal(t, http.StatusNotFound, get.Code)
	assert.JSONEq(t, `{"error":{"code":"not_found","message":"The blob does not exist."}}`, get.Body.String())
}

func TestStudioStorageRoutesAreRegistered(t *testing.T) {
	// The production router serves exactly the contract's routes.
	engine := newAccessTokenScopeTestEngine(t)
	want := map[string]bool{
		"GET /api/studio/storage/status":                     false,
		"GET /api/studio/storage/records/:collection":        false,
		"PUT /api/studio/storage/records/:collection/:id":    false,
		"DELETE /api/studio/storage/records/:collection/:id": false,
		"PUT /api/studio/storage/blobs/:key":                 false,
		"GET /api/studio/storage/blobs/:key":                 false,
		"DELETE /api/studio/storage/blobs/:key":              false,
		"GET /api/studio/storage/usage":                      false,
	}
	for _, route := range engine.Routes() {
		key := route.Method + " " + route.Path
		if _, ok := want[key]; ok {
			want[key] = true
		} else {
			assert.False(t, strings.HasPrefix(route.Path, "/api/studio/storage"), "undeclared studio storage route %s", key)
		}
	}
	for key, registered := range want {
		assert.True(t, registered, "%s is not registered", key)
	}
}
