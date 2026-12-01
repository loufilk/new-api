// This module allows no third-party dependencies, so these tests use plain comparisons instead of the repository's testify rule.
package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/studio-storage/internal/httpapi"
	"github.com/QuantumNous/new-api/studio-storage/internal/store"
)

const (
	testToken       = "0123456789abcdef0123456789abcdef-test"
	testMaxRecord   = 64
	testMaxBlob     = 1024
	testUserQuota   = 2048
	pngContentType  = "image/png"
	jsonContentType = "application/json"
)

type service struct {
	t       *testing.T
	url     string
	dataDir string
}

// newService starts the service over dataDir, as a restart of the container
// over the same volume would.
func newService(t *testing.T, dataDir string) *service {
	t.Helper()
	st, err := store.Open(store.Config{Dir: dataDir, MaxBlobBytes: testMaxBlob, UserQuotaBytes: testUserQuota})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	server := httptest.NewServer(httpapi.New(st, testToken, testMaxRecord))
	t.Cleanup(func() {
		server.Close()
		st.Close()
	})
	return &service{t: t, url: server.URL, dataDir: dataDir}
}

type response struct {
	status int
	header http.Header
	body   []byte
}

// do sends an authenticated request. A body that is not a *bytes.Reader or
// *strings.Reader goes out chunked, without a Content-Length.
func (s *service) do(method, path string, body io.Reader, header map[string]string) response {
	s.t.Helper()
	merged := map[string]string{"Authorization": "Bearer " + testToken}
	for name, value := range header {
		merged[name] = value
	}
	return s.doRaw(method, path, body, merged)
}

func (s *service) doRaw(method, path string, body io.Reader, header map[string]string) response {
	s.t.Helper()
	req, err := http.NewRequest(method, s.url+path, body)
	if err != nil {
		s.t.Fatalf("build request %s %s: %v", method, path, err)
	}
	for name, value := range header {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		s.t.Fatalf("read %s %s: %v", method, path, err)
	}
	return response{status: resp.StatusCode, header: resp.Header, body: data}
}

func (s *service) usage(uid string) int64 {
	s.t.Helper()
	resp := s.do(http.MethodGet, "/v1/users/"+uid+"/usage", nil, nil)
	if resp.status != http.StatusOK {
		s.t.Fatalf("usage status = %d, body %s", resp.status, resp.body)
	}
	var usage struct {
		Bytes int64 `json:"bytes"`
		Limit int64 `json:"limit"`
	}
	if err := json.Unmarshal(resp.body, &usage); err != nil {
		s.t.Fatalf("usage body %s: %v", resp.body, err)
	}
	if usage.Limit != testUserQuota {
		s.t.Fatalf("usage limit = %d, want %d", usage.Limit, testUserQuota)
	}
	return usage.Bytes
}

// records returns the collection's records as compact JSON, sorted.
func (s *service) records(uid, collection string) []string {
	s.t.Helper()
	resp := s.do(http.MethodGet, "/v1/users/"+uid+"/records/"+collection, nil, nil)
	if resp.status != http.StatusOK {
		s.t.Fatalf("list status = %d, body %s", resp.status, resp.body)
	}
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(resp.body, &list); err != nil {
		s.t.Fatalf("list body %s: %v", resp.body, err)
	}
	if list.Items == nil {
		s.t.Fatalf("list body %s has no items array", resp.body)
	}
	items := []string{}
	for _, item := range list.Items {
		items = append(items, string(item))
	}
	slices.Sort(items)
	return items
}

// storedFiles lists every file under the data directory.
func (s *service) storedFiles() []string {
	s.t.Helper()
	files := []string{}
	err := filepath.WalkDir(s.dataDir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		s.t.Fatalf("walk data dir: %v", err)
	}
	return files
}

func errorCode(t *testing.T, resp response) string {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(resp.body, &body); err != nil {
		t.Fatalf("error body %q: %v", resp.body, err)
	}
	if body.Error.Message == "" {
		t.Fatalf("error body %q has no message", resp.body)
	}
	return body.Error.Code
}

func TestBearerTokenIsRequired(t *testing.T) {
	svc := newService(t, t.TempDir())

	rejected := []struct {
		name          string
		authorization string
	}{
		{"missing", ""},
		{"wrong token", "Bearer " + strings.Repeat("x", len(testToken))},
		{"token without scheme", testToken},
		{"other scheme", "Basic " + testToken},
		{"token prefix", "Bearer " + testToken[:len(testToken)-1]},
		{"token with suffix", "Bearer " + testToken + "x"},
		{"empty bearer", "Bearer "},
		{"lowercase scheme", "bearer " + testToken},
	}
	paths := []struct{ method, path string }{
		{http.MethodGet, "/v1/users/1/usage"},
		{http.MethodGet, "/v1/users/1/records/assets"},
		{http.MethodPut, "/v1/users/1/records/assets/a"},
		{http.MethodDelete, "/v1/users/1/blobs/k"},
		{http.MethodGet, "/v1/unknown"},
	}
	for _, tc := range rejected {
		for _, route := range paths {
			t.Run(tc.name+" "+route.method+" "+route.path, func(t *testing.T) {
				header := map[string]string{}
				if tc.authorization != "" {
					header["Authorization"] = tc.authorization
				}
				resp := svc.doRaw(route.method, route.path, strings.NewReader(`{}`), header)
				if resp.status != http.StatusUnauthorized {
					t.Fatalf("status = %d, want 401", resp.status)
				}
				if code := errorCode(t, resp); code != "unauthorized" {
					t.Fatalf("error code = %q, want unauthorized", code)
				}
			})
		}
	}
	if files := svc.storedFiles(); len(files) != 0 {
		t.Fatalf("rejected requests stored %v", files)
	}

	health := svc.doRaw(http.MethodGet, "/healthz", nil, nil)
	if health.status != http.StatusOK || strings.TrimSpace(string(health.body)) != `{"status":"ok"}` {
		t.Fatalf("healthz without token = %d %s", health.status, health.body)
	}
	if resp := svc.do(http.MethodGet, "/v1/users/1/usage", nil, nil); resp.status != http.StatusOK {
		t.Fatalf("usage with the token = %d", resp.status)
	}
}

func TestRecordRoundTripIsPerUser(t *testing.T) {
	svc := newService(t, t.TempDir())

	if got := svc.records("1", "assets"); len(got) != 0 {
		t.Fatalf("empty collection lists %v", got)
	}
	puts := []struct{ path, body string }{
		{"/v1/users/1/records/assets/asset:1", `{"id":"asset:1","v":1}`},
		{"/v1/users/1/records/assets/asset:2", `{"id":"asset:2"}`},
		{"/v1/users/1/records/canvases/asset:1", `{"canvas":true}`},
		{"/v1/users/2/records/assets/asset:1", `{"owner":2}`},
	}
	for _, put := range puts {
		resp := svc.do(http.MethodPut, put.path, strings.NewReader(put.body), map[string]string{"Content-Type": jsonContentType})
		if resp.status != http.StatusNoContent {
			t.Fatalf("PUT %s = %d %s", put.path, resp.status, resp.body)
		}
	}
	// Replacing keeps one record under the id.
	resp := svc.do(http.MethodPut, "/v1/users/1/records/assets/asset:1", strings.NewReader(`{"id":"asset:1","v":2}`), nil)
	if resp.status != http.StatusNoContent {
		t.Fatalf("replace = %d %s", resp.status, resp.body)
	}

	want := []string{`{"id":"asset:1","v":2}`, `{"id":"asset:2"}`}
	if got := svc.records("1", "assets"); !slices.Equal(got, want) {
		t.Fatalf("user 1 assets = %v, want %v", got, want)
	}
	if got := svc.records("1", "canvases"); !slices.Equal(got, []string{`{"canvas":true}`}) {
		t.Fatalf("user 1 canvases = %v", got)
	}
	if got := svc.records("2", "assets"); !slices.Equal(got, []string{`{"owner":2}`}) {
		t.Fatalf("user 2 assets = %v", got)
	}
	wantUsage := int64(len(`{"id":"asset:1","v":2}`) + len(`{"id":"asset:2"}`) + len(`{"canvas":true}`))
	if got := svc.usage("1"); got != wantUsage {
		t.Fatalf("user 1 usage = %d, want %d", got, wantUsage)
	}

	// Deleting twice is fine, and touches only that user's record.
	for range 2 {
		resp := svc.do(http.MethodDelete, "/v1/users/1/records/assets/asset:1", nil, nil)
		if resp.status != http.StatusNoContent {
			t.Fatalf("delete = %d %s", resp.status, resp.body)
		}
	}
	if got := svc.records("1", "assets"); !slices.Equal(got, []string{`{"id":"asset:2"}`}) {
		t.Fatalf("user 1 assets after delete = %v", got)
	}
	if got := svc.records("2", "assets"); !slices.Equal(got, []string{`{"owner":2}`}) {
		t.Fatalf("user 2 assets after user 1 delete = %v", got)
	}
}

func TestRecordMustBeAJSONObject(t *testing.T) {
	svc := newService(t, t.TempDir())
	for _, body := range []string{``, `[1]`, `"text"`, `{"a":`, `{} {}`} {
		resp := svc.do(http.MethodPut, "/v1/users/1/records/assets/a", strings.NewReader(body), nil)
		if resp.status != http.StatusBadRequest || errorCode(t, resp) != "invalid_json" {
			t.Errorf("body %q = %d %s, want 400 invalid_json", body, resp.status, resp.body)
		}
	}
	if files := svc.storedFiles(); len(files) != 0 {
		t.Fatalf("invalid records stored %v", files)
	}
}

func TestInvalidIdentifiersAreRejected(t *testing.T) {
	svc := newService(t, t.TempDir())
	long := strings.Repeat("a", 129)

	cases := []struct{ name, method, path string }{
		{"uid zero", http.MethodGet, "/v1/users/0/usage"},
		{"uid negative", http.MethodGet, "/v1/users/-1/usage"},
		{"uid signed", http.MethodGet, "/v1/users/+1/usage"},
		{"uid not a number", http.MethodGet, "/v1/users/abc/usage"},
		{"uid leading zero", http.MethodGet, "/v1/users/01/usage"},
		{"uid hex", http.MethodGet, "/v1/users/0x1/usage"},
		{"uid overflow", http.MethodGet, "/v1/users/99999999999999999999/usage"},
		{"uid dot dot", http.MethodGet, "/v1/users/../usage"},
		{"uid encoded dot dot", http.MethodGet, "/v1/users/%2e%2e/usage"},
		{"uid encoded slash", http.MethodGet, "/v1/users/1%2F2/usage"},

		{"collection unknown", http.MethodGet, "/v1/users/1/records/secrets"},
		{"collection case", http.MethodGet, "/v1/users/1/records/Assets"},
		{"collection dot dot", http.MethodGet, "/v1/users/1/records/.."},
		{"collection encoded dot dot", http.MethodGet, "/v1/users/1/records/%2e%2e"},
		{"collection unknown on put", http.MethodPut, "/v1/users/1/records/blobs/a"},
		{"collection dot dot on put", http.MethodPut, "/v1/users/1/records/../a"},
		{"collection dot dot on delete", http.MethodDelete, "/v1/users/1/records/%2e%2e/a"},

		{"id dot", http.MethodPut, "/v1/users/1/records/assets/."},
		{"id dot dot", http.MethodPut, "/v1/users/1/records/assets/.."},
		{"id encoded dot dot", http.MethodPut, "/v1/users/1/records/assets/%2e%2e"},
		{"id upper encoded dot dot", http.MethodPut, "/v1/users/1/records/assets/%2E%2E"},
		{"id slash", http.MethodPut, "/v1/users/1/records/assets/a/b"},
		{"id encoded slash", http.MethodPut, "/v1/users/1/records/assets/a%2Fb"},
		{"id encoded traversal", http.MethodPut, "/v1/users/1/records/assets/..%2F..%2Fx"},
		{"id backslash", http.MethodPut, "/v1/users/1/records/assets/a%5Cb"},
		{"id space", http.MethodPut, "/v1/users/1/records/assets/a%20b"},
		{"id nul", http.MethodPut, "/v1/users/1/records/assets/a%00b"},
		{"id too long", http.MethodPut, "/v1/users/1/records/assets/" + long},
		{"id empty", http.MethodPut, "/v1/users/1/records/assets/"},
		{"id dot dot on delete", http.MethodDelete, "/v1/users/1/records/assets/.."},

		{"key dot dot", http.MethodPut, "/v1/users/1/blobs/.."},
		{"key encoded dot dot", http.MethodPut, "/v1/users/1/blobs/%2e%2e"},
		{"key slash", http.MethodPut, "/v1/users/1/blobs/a/b"},
		{"key encoded slash", http.MethodPut, "/v1/users/1/blobs/a%2Fb"},
		{"key encoded traversal", http.MethodPut, "/v1/users/1/blobs/..%2F..%2F..%2Fetc%2Fpasswd"},
		{"key too long", http.MethodPut, "/v1/users/1/blobs/" + long},
		{"key empty", http.MethodPut, "/v1/users/1/blobs/"},
		{"key unicode", http.MethodPut, "/v1/users/1/blobs/%E4%B8%87"},
		{"key dot dot on get", http.MethodGet, "/v1/users/1/blobs/.."},
		{"key encoded dot dot on get", http.MethodGet, "/v1/users/1/blobs/%2e%2e"},
		{"key slash on get", http.MethodGet, "/v1/users/1/blobs/a/b"},
		{"key dot dot on delete", http.MethodDelete, "/v1/users/1/blobs/.."},
		{"key encoded slash on delete", http.MethodDelete, "/v1/users/1/blobs/a%2Fb"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body io.Reader
			header := map[string]string{}
			if tc.method == http.MethodPut {
				body = strings.NewReader(`{}`)
				header["Content-Type"] = pngContentType
			}
			resp := svc.do(tc.method, tc.path, body, header)
			if resp.status != http.StatusBadRequest {
				t.Fatalf("status = %d %s, want 400", resp.status, resp.body)
			}
			errorCode(t, resp)
		})
	}
	if files := svc.storedFiles(); len(files) != 0 {
		t.Fatalf("rejected requests stored %v", files)
	}

	// The longest and most punctuated names the contract allows do work.
	edge := strings.Repeat("a", 120) + "_.:-A9.."
	resp := svc.do(http.MethodPut, "/v1/users/1/records/assets/"+edge, strings.NewReader(`{}`), nil)
	if resp.status != http.StatusNoContent {
		t.Fatalf("128-char id = %d %s", resp.status, resp.body)
	}
	resp = svc.do(http.MethodPut, "/v1/users/1/blobs/"+edge, strings.NewReader("x"), map[string]string{"Content-Type": pngContentType})
	if resp.status != http.StatusNoContent {
		t.Fatalf("128-char key = %d %s", resp.status, resp.body)
	}
}

func TestRecordOverLimitIsRejected(t *testing.T) {
	svc := newService(t, t.TempDir())
	atLimit := `{"p":"` + strings.Repeat("a", testMaxRecord-8) + `"}`
	overLimit := `{"p":"` + strings.Repeat("a", testMaxRecord-7) + `"}`

	resp := svc.do(http.MethodPut, "/v1/users/1/records/assets/a", strings.NewReader(atLimit), nil)
	if resp.status != http.StatusNoContent {
		t.Fatalf("record at the limit = %d %s", resp.status, resp.body)
	}
	bodies := map[string]io.Reader{
		"with content length": strings.NewReader(overLimit),
		"chunked":             io.MultiReader(strings.NewReader(overLimit)),
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			resp := svc.do(http.MethodPut, "/v1/users/1/records/assets/a", body, nil)
			if resp.status != http.StatusRequestEntityTooLarge || errorCode(t, resp) != "record_too_large" {
				t.Fatalf("status = %d %s, want 413 record_too_large", resp.status, resp.body)
			}
		})
	}
	// The earlier record is intact.
	if got := svc.records("1", "assets"); !slices.Equal(got, []string{atLimit}) {
		t.Fatalf("records = %v", got)
	}
}

func TestBlobRoundTripKeepsContentType(t *testing.T) {
	svc := newService(t, t.TempDir())
	payload := []byte("\x89PNG\r\n\x1a\n0123456789abcdefghijklmnopqrstuvwxyz")

	if resp := svc.do(http.MethodGet, "/v1/users/1/blobs/asset:1", nil, nil); resp.status != http.StatusNotFound {
		t.Fatalf("missing blob = %d, want 404", resp.status)
	}
	resp := svc.do(http.MethodPut, "/v1/users/1/blobs/asset:1", bytes.NewReader(payload), map[string]string{"Content-Type": pngContentType})
	if resp.status != http.StatusNoContent {
		t.Fatalf("put blob = %d %s", resp.status, resp.body)
	}
	resp = svc.do(http.MethodPut, "/v1/users/1/blobs/clip", io.MultiReader(strings.NewReader("chunked video")), map[string]string{"Content-Type": `video/mp4; codecs="avc1.42E01E"`})
	if resp.status != http.StatusNoContent {
		t.Fatalf("put chunked blob = %d %s", resp.status, resp.body)
	}

	got := svc.do(http.MethodGet, "/v1/users/1/blobs/asset:1", nil, nil)
	if got.status != http.StatusOK || !bytes.Equal(got.body, payload) {
		t.Fatalf("get blob = %d %q", got.status, got.body)
	}
	if contentType := got.header.Get("Content-Type"); contentType != pngContentType {
		t.Fatalf("Content-Type = %q, want %q", contentType, pngContentType)
	}
	if nosniff := got.header.Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", nosniff)
	}
	if disposition := got.header.Get("Content-Disposition"); disposition != "" {
		t.Fatalf("Content-Disposition = %q, want none", disposition)
	}
	clip := svc.do(http.MethodGet, "/v1/users/1/blobs/clip", nil, nil)
	if string(clip.body) != "chunked video" || clip.header.Get("Content-Type") != `video/mp4; codecs=avc1.42E01E` {
		t.Fatalf("clip = %q with Content-Type %q", clip.body, clip.header.Get("Content-Type"))
	}

	// Another user has no such blob.
	if resp := svc.do(http.MethodGet, "/v1/users/2/blobs/asset:1", nil, nil); resp.status != http.StatusNotFound {
		t.Fatalf("other user's read = %d, want 404", resp.status)
	}
	if resp := svc.do(http.MethodDelete, "/v1/users/2/blobs/asset:1", nil, nil); resp.status != http.StatusNoContent {
		t.Fatalf("other user's delete = %d, want 204", resp.status)
	}
	if got := svc.do(http.MethodGet, "/v1/users/1/blobs/asset:1", nil, nil); !bytes.Equal(got.body, payload) {
		t.Fatalf("blob after other user's delete = %d %q", got.status, got.body)
	}

	for range 2 {
		if resp := svc.do(http.MethodDelete, "/v1/users/1/blobs/asset:1", nil, nil); resp.status != http.StatusNoContent {
			t.Fatalf("delete blob = %d", resp.status)
		}
	}
	if resp := svc.do(http.MethodGet, "/v1/users/1/blobs/asset:1", nil, nil); resp.status != http.StatusNotFound {
		t.Fatalf("deleted blob = %d, want 404", resp.status)
	}
	if got := svc.usage("1"); got != int64(len("chunked video")) {
		t.Fatalf("usage after delete = %d", got)
	}
}

func TestBlobRangeRequest(t *testing.T) {
	svc := newService(t, t.TempDir())
	payload := "0123456789abcdefghij"
	resp := svc.do(http.MethodPut, "/v1/users/1/blobs/clip", strings.NewReader(payload), map[string]string{"Content-Type": "video/mp4"})
	if resp.status != http.StatusNoContent {
		t.Fatalf("put blob = %d %s", resp.status, resp.body)
	}

	cases := []struct {
		rangeHeader  string
		status       int
		body         string
		contentRange string
	}{
		{"bytes=0-3", http.StatusPartialContent, "0123", "bytes 0-3/20"},
		{"bytes=5-9", http.StatusPartialContent, "56789", "bytes 5-9/20"},
		{"bytes=15-", http.StatusPartialContent, "fghij", "bytes 15-19/20"},
		{"bytes=-4", http.StatusPartialContent, "ghij", "bytes 16-19/20"},
		{"bytes=40-50", http.StatusRequestedRangeNotSatisfiable, "", "bytes */20"},
	}
	for _, tc := range cases {
		t.Run(tc.rangeHeader, func(t *testing.T) {
			got := svc.do(http.MethodGet, "/v1/users/1/blobs/clip", nil, map[string]string{"Range": tc.rangeHeader})
			if got.status != tc.status {
				t.Fatalf("status = %d, want %d", got.status, tc.status)
			}
			if contentRange := got.header.Get("Content-Range"); contentRange != tc.contentRange {
				t.Fatalf("Content-Range = %q, want %q", contentRange, tc.contentRange)
			}
			if tc.status != http.StatusPartialContent {
				return
			}
			if string(got.body) != tc.body {
				t.Fatalf("body = %q, want %q", got.body, tc.body)
			}
			if contentType := got.header.Get("Content-Type"); contentType != "video/mp4" {
				t.Fatalf("Content-Type = %q", contentType)
			}
		})
	}
	whole := svc.do(http.MethodGet, "/v1/users/1/blobs/clip", nil, nil)
	if whole.header.Get("Accept-Ranges") != "bytes" || whole.header.Get("Content-Length") != "20" {
		t.Fatalf("full response headers = %v", whole.header)
	}
}

func TestBlobIsRevalidatedUntilItIsReplaced(t *testing.T) {
	svc := newService(t, t.TempDir())
	put := func(payload string) {
		t.Helper()
		resp := svc.do(http.MethodPut, "/v1/users/1/blobs/asset:1", strings.NewReader(payload), map[string]string{"Content-Type": pngContentType})
		if resp.status != http.StatusNoContent {
			t.Fatalf("put blob = %d %s", resp.status, resp.body)
		}
	}
	put("first version")

	first := svc.do(http.MethodGet, "/v1/users/1/blobs/asset:1", nil, nil)
	etag, modified := first.header.Get("ETag"), first.header.Get("Last-Modified")
	if first.status != http.StatusOK || etag == "" || modified == "" {
		t.Fatalf("first read = %d, ETag %q, Last-Modified %q", first.status, etag, modified)
	}
	if again := svc.do(http.MethodGet, "/v1/users/1/blobs/asset:1", nil, nil); again.header.Get("ETag") != etag {
		t.Fatalf("ETag changed between reads: %q then %q", etag, again.header.Get("ETag"))
	}
	for _, condition := range []map[string]string{{"If-None-Match": etag}, {"If-Modified-Since": modified}} {
		got := svc.do(http.MethodGet, "/v1/users/1/blobs/asset:1", nil, condition)
		if got.status != http.StatusNotModified || len(got.body) != 0 {
			t.Fatalf("%v = %d with %d body bytes, want an empty 304", condition, got.status, len(got.body))
		}
		if got.header.Get("ETag") != etag {
			t.Fatalf("304 ETag = %q, want %q", got.header.Get("ETag"), etag)
		}
	}

	// Same length, so only the write time tells the versions apart.
	put("other version")
	got := svc.do(http.MethodGet, "/v1/users/1/blobs/asset:1", nil, map[string]string{"If-None-Match": etag})
	if got.status != http.StatusOK || string(got.body) != "other version" {
		t.Fatalf("read after replace = %d %q, want the new blob", got.status, got.body)
	}
	if got.header.Get("ETag") == etag {
		t.Fatalf("ETag %q did not change when the blob was replaced", etag)
	}
}

func TestBlobOverLimitLeavesNothingOnDisk(t *testing.T) {
	bodies := map[string]func(int) io.Reader{
		"with content length": func(n int) io.Reader { return bytes.NewReader(make([]byte, n)) },
		"chunked":             func(n int) io.Reader { return io.MultiReader(bytes.NewReader(make([]byte, n))) },
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			svc := newService(t, t.TempDir())
			resp := svc.do(http.MethodPut, "/v1/users/1/blobs/big", body(testMaxBlob+1), map[string]string{"Content-Type": pngContentType})
			if resp.status != http.StatusRequestEntityTooLarge || errorCode(t, resp) != "blob_too_large" {
				t.Fatalf("status = %d %s, want 413 blob_too_large", resp.status, resp.body)
			}
			if files := svc.storedFiles(); len(files) != 0 {
				t.Fatalf("files left on disk: %v", files)
			}
			if got := svc.usage("1"); got != 0 {
				t.Fatalf("usage = %d, want 0", got)
			}
			if resp := svc.do(http.MethodGet, "/v1/users/1/blobs/big", nil, nil); resp.status != http.StatusNotFound {
				t.Fatalf("rejected blob is readable: %d", resp.status)
			}

			resp = svc.do(http.MethodPut, "/v1/users/1/blobs/big", body(testMaxBlob), map[string]string{"Content-Type": pngContentType})
			if resp.status != http.StatusNoContent {
				t.Fatalf("blob at the limit = %d %s", resp.status, resp.body)
			}
		})
	}
}

func TestUserQuota(t *testing.T) {
	bodies := map[string]func(int) io.Reader{
		"with content length": func(n int) io.Reader { return bytes.NewReader(make([]byte, n)) },
		"chunked":             func(n int) io.Reader { return io.MultiReader(bytes.NewReader(make([]byte, n))) },
	}
	png := map[string]string{"Content-Type": pngContentType}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			svc := newService(t, t.TempDir())
			// Two full-size blobs fill the 2048-byte quota exactly.
			for _, key := range []string{"a", "b"} {
				resp := svc.do(http.MethodPut, "/v1/users/1/blobs/"+key, body(testMaxBlob), png)
				if resp.status != http.StatusNoContent {
					t.Fatalf("put %s = %d %s", key, resp.status, resp.body)
				}
			}
			filesBefore := svc.storedFiles()

			resp := svc.do(http.MethodPut, "/v1/users/1/blobs/c", body(1), png)
			if resp.status != http.StatusInsufficientStorage || errorCode(t, resp) != "quota_exceeded" {
				t.Fatalf("blob over quota = %d %s, want 507 quota_exceeded", resp.status, resp.body)
			}
			resp = svc.do(http.MethodPut, "/v1/users/1/records/assets/r", strings.NewReader(`{}`), nil)
			if resp.status != http.StatusInsufficientStorage || errorCode(t, resp) != "quota_exceeded" {
				t.Fatalf("record over quota = %d %s, want 507 quota_exceeded", resp.status, resp.body)
			}
			if got := svc.usage("1"); got != testUserQuota {
				t.Fatalf("usage after rejected writes = %d, want %d", got, testUserQuota)
			}
			if files := svc.storedFiles(); !slices.Equal(files, filesBefore) {
				t.Fatalf("files changed by rejected writes: %v, before %v", files, filesBefore)
			}
			if resp := svc.do(http.MethodGet, "/v1/users/1/blobs/c", nil, nil); resp.status != http.StatusNotFound {
				t.Fatalf("rejected blob is readable: %d", resp.status)
			}

			// The quota is per user, and replacing in place still works.
			if resp := svc.do(http.MethodPut, "/v1/users/2/blobs/c", body(1), png); resp.status != http.StatusNoContent {
				t.Fatalf("other user's put = %d %s", resp.status, resp.body)
			}
			if resp := svc.do(http.MethodPut, "/v1/users/1/blobs/a", body(testMaxBlob), png); resp.status != http.StatusNoContent {
				t.Fatalf("same-size replace at quota = %d %s", resp.status, resp.body)
			}
			// Freeing space makes room again.
			if resp := svc.do(http.MethodDelete, "/v1/users/1/blobs/b", nil, nil); resp.status != http.StatusNoContent {
				t.Fatalf("delete = %d", resp.status)
			}
			if resp := svc.do(http.MethodPut, "/v1/users/1/blobs/c", body(1), png); resp.status != http.StatusNoContent {
				t.Fatalf("put after delete = %d %s", resp.status, resp.body)
			}
			if got := svc.usage("1"); got != testMaxBlob+1 {
				t.Fatalf("usage = %d, want %d", got, testMaxBlob+1)
			}
		})
	}
}

func TestReplacingAdjustsUsageByTheDifference(t *testing.T) {
	dataDir := t.TempDir()
	svc := newService(t, dataDir)
	png := map[string]string{"Content-Type": pngContentType}

	steps := []struct {
		name      string
		method    string
		path      string
		body      string
		header    map[string]string
		wantUsage int64
	}{
		{"first blob", http.MethodPut, "/v1/users/1/blobs/a", strings.Repeat("x", 100), png, 100},
		{"grow blob", http.MethodPut, "/v1/users/1/blobs/a", strings.Repeat("x", 300), png, 300},
		{"shrink blob", http.MethodPut, "/v1/users/1/blobs/a", strings.Repeat("x", 40), png, 40},
		{"change type only", http.MethodPut, "/v1/users/1/blobs/a", strings.Repeat("x", 40), map[string]string{"Content-Type": "image/webp"}, 40},
		{"second blob", http.MethodPut, "/v1/users/1/blobs/b", strings.Repeat("x", 10), png, 50},
		{"record", http.MethodPut, "/v1/users/1/records/tasks/t", `{"state":"queued"}`, nil, 68},
		{"shrink record", http.MethodPut, "/v1/users/1/records/tasks/t", `{"s":1}`, nil, 57},
		{"delete blob", http.MethodDelete, "/v1/users/1/blobs/a", "", nil, 17},
		{"delete record", http.MethodDelete, "/v1/users/1/records/tasks/t", "", nil, 10},
	}
	for _, step := range steps {
		resp := svc.do(step.method, step.path, strings.NewReader(step.body), step.header)
		if resp.status != http.StatusNoContent {
			t.Fatalf("%s: status = %d %s", step.name, resp.status, resp.body)
		}
		if got := svc.usage("1"); got != step.wantUsage {
			t.Fatalf("%s: usage = %d, want %d", step.name, got, step.wantUsage)
		}
	}

	// A restart recomputes the same figure from the files.
	restarted := newService(t, dataDir)
	if got := restarted.usage("1"); got != 10 {
		t.Fatalf("usage after restart = %d, want 10", got)
	}
	if got := restarted.do(http.MethodGet, "/v1/users/1/blobs/b", nil, nil); string(got.body) != strings.Repeat("x", 10) {
		t.Fatalf("blob after restart = %d %q", got.status, got.body)
	}
}

func TestUnsupportedMediaType(t *testing.T) {
	svc := newService(t, t.TempDir())
	cases := []struct {
		contentType string
		status      int
	}{
		{"image/png", http.StatusNoContent},
		{"IMAGE/JPEG", http.StatusNoContent},
		{"video/mp4", http.StatusNoContent},
		{"audio/mpeg; rate=44100", http.StatusNoContent},
		{"", http.StatusUnsupportedMediaType},
		{"text/html", http.StatusUnsupportedMediaType},
		{"application/octet-stream", http.StatusUnsupportedMediaType},
		{"application/json", http.StatusUnsupportedMediaType},
		{"imagex/png", http.StatusUnsupportedMediaType},
		{"image", http.StatusUnsupportedMediaType},
		{"text/html, image/png", http.StatusUnsupportedMediaType},
	}
	for _, tc := range cases {
		t.Run(tc.contentType, func(t *testing.T) {
			header := map[string]string{}
			if tc.contentType != "" {
				header["Content-Type"] = tc.contentType
			}
			resp := svc.do(http.MethodPut, "/v1/users/9/blobs/k", strings.NewReader("data"), header)
			if resp.status != tc.status {
				t.Fatalf("status = %d %s, want %d", resp.status, resp.body, tc.status)
			}
			if tc.status == http.StatusUnsupportedMediaType && errorCode(t, resp) != "unsupported_media_type" {
				t.Fatalf("error body = %s", resp.body)
			}
		})
	}
	// The last accepted upload is what is stored; rejected ones changed nothing.
	got := svc.do(http.MethodGet, "/v1/users/9/blobs/k", nil, nil)
	if got.header.Get("Content-Type") != "audio/mpeg; rate=44100" || string(got.body) != "data" {
		t.Fatalf("stored blob = %q %q", got.header.Get("Content-Type"), got.body)
	}
}
