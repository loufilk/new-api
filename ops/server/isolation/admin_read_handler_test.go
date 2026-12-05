//go:build newapi_admin_read_rehearsal

package isolation

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// These are source fixtures only until the deferred test phase. They use no
// listener, DB, Redis server, session/PAT fixture or stubbed AdminAuth. They do
// not prove authenticated reads, audit persistence, cancellation or drain.
func prepareAdminReadHandlerFixture(t *testing.T) {
	t.Helper()
	previousLimit, previousRedis := common.GlobalApiRateLimitEnable, common.RedisEnabled
	previousMode := gin.Mode()
	common.GlobalApiRateLimitEnable = false
	common.RedisEnabled = false
	gin.SetMode(gin.TestMode)
	t.Setenv("TRUSTED_PROXIES", "none")
	require.NoError(t, i18n.Init())
	t.Cleanup(func() {
		common.GlobalApiRateLimitEnable, common.RedisEnabled = previousLimit, previousRedis
		gin.SetMode(previousMode)
	})
}

func TestAdminReadHandlerDisabledAndUnmanagedLimiterRejected(t *testing.T) {
	prepareAdminReadHandlerFixture(t)
	for _, values := range [][2]string{
		{"", ""}, {"admin", adminReadPilotScope}, {"combined", adminReadPilotScope},
		{adminReadPilotRole, "production"}, {adminReadPilotRole, ""},
	} {
		handler, err := newAdminReadRehearsalHandler(values[0], values[1])
		require.ErrorIs(t, err, errAdminReadAdmission)
		require.Nil(t, handler)
	}
	common.GlobalApiRateLimitEnable = true
	handler, err := newAdminReadRehearsalHandler(adminReadPilotRole, adminReadPilotScope)
	require.ErrorIs(t, err, errAdminReadUnmanagedLimiter)
	require.Nil(t, handler)

	var unopened adminReadRehearsalHandler
	for _, disabled := range []*adminReadRehearsalHandler{nil, &unopened} {
		response := httptest.NewRecorder()
		disabled.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/log/", nil))
		require.Equal(t, http.StatusNotFound, response.Code)
		require.Empty(t, response.Header().Get("Location"))
	}
}

func TestAdminReadHandlerOnlyBindsManifestAndKeepsGuestDenial(t *testing.T) {
	prepareAdminReadHandlerFixture(t)
	handler, err := newAdminReadRehearsalHandler(adminReadPilotRole, adminReadPilotScope)
	require.NoError(t, err)
	require.Len(t, handler.engine.Routes(), len(handler.admission.handlersByPath))
	for path, identity := range handler.admission.handlersByPath {
		t.Run(path, func(t *testing.T) {
			require.Equal(t, identity, handler.registered[path])
			request := httptest.NewRequest(http.MethodGet, path+"?username=fixture&value=one%20two&route=%2F", nil)
			originalURI, originalQuery := request.RequestURI, request.URL.RawQuery
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			require.Equal(t, http.StatusUnauthorized, response.Code)
			require.Contains(t, response.Body.String(), "AUTH_UNAUTHORIZED")
			require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			require.Empty(t, response.Header().Get("Location"))
			require.Equal(t, originalURI, request.RequestURI)
			require.Equal(t, originalQuery, request.URL.RawQuery)
		})
	}
}

func TestAdminReadHandlerRejectsAliasesAndSpoofedRoutingBeforeGin(t *testing.T) {
	prepareAdminReadHandlerFixture(t)
	handler, err := newAdminReadRehearsalHandler(adminReadPilotRole, adminReadPilotScope)
	require.NoError(t, err)
	pluginCalls := 0
	handler.engine.GET("/api/fixture-plugin", func(c *gin.Context) {
		pluginCalls++
		c.Status(http.StatusOK)
	})
	paths := []string{"/api/fixture-plugin", "/api/status", "/api/healthz", "/api/user/login", "/v1/chat/completions", "/index.html", "/"}
	for path := range handler.admission.handlersByPath {
		paths = append(paths, "/"+path, "/."+path, strings.ToUpper(path), "/%61"+path[2:], strings.TrimRight(path, "/")+"/../log/")
		if strings.HasSuffix(path, "/") {
			paths = append(paths, strings.TrimSuffix(path, "/"))
		} else {
			paths = append(paths, path+"/")
		}
		for _, method := range []string{http.MethodHead, http.MethodOptions, http.MethodPost, http.MethodPut, http.MethodDelete} {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(method, path, nil))
			require.Equal(t, http.StatusNotFound, response.Code, method+" "+path)
			require.Empty(t, response.Header().Get("Location"))
		}
	}
	for _, path := range paths {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("X-Original-URL", "/api/log/")
		request.Header.Set("X-Forwarded-Prefix", "/api")
		request.Header.Set("X-Newapi-Handler", adminReadHandlerScope+"GetAllLogs")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		require.Equal(t, http.StatusNotFound, response.Code, path)
		require.Empty(t, response.Header().Get("Location"), path)
	}
	require.Zero(t, pluginCalls)
}

func TestAdminReadHandlerRejectsParsedAndRawURIDisagreement(t *testing.T) {
	prepareAdminReadHandlerFixture(t)
	handler, err := newAdminReadRehearsalHandler(adminReadPilotRole, adminReadPilotScope)
	require.NoError(t, err)
	for _, mutate := range []func(*http.Request){
		func(r *http.Request) { r.URL.Path = "/api/data/" },
		func(r *http.Request) { r.URL.RawPath = "/api/log/" },
		func(r *http.Request) { r.URL.RawQuery = "username=changed" },
		func(r *http.Request) { r.RequestURI = "/api/data/" },
		func(r *http.Request) { r.RequestURI = "" },
		func(r *http.Request) { r.URL.Scheme, r.URL.Host = "https", "example.invalid" },
		func(r *http.Request) { r.URL.User = url.User("fixture") },
		func(r *http.Request) { r.URL.Opaque = "//example.invalid/api/log/" },
		func(r *http.Request) { r.URL.Fragment = "ignored" },
		func(r *http.Request) { r.URL.RawFragment = "ignored" },
		func(r *http.Request) { r.URL = nil },
	} {
		request := httptest.NewRequest(http.MethodGet, "/api/log/?username=fixture", nil)
		mutate(request)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		require.Equal(t, http.StatusNotFound, response.Code)
		require.Empty(t, response.Header().Get("Location"))
	}
}
