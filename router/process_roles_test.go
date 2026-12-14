package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/chuanapi"
	"github.com/QuantumNous/new-api/extension"
	"github.com/QuantumNous/new-api/modules/canvaslink"
	"github.com/QuantumNous/new-api/modules/imagegen"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func standaloneRouterFixture(t *testing.T, role extension.ProcessRole) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previousRegistry, previousDispatcher := jsplugin.DefaultRegistry, defaultPluginDispatcher
	jsplugin.DefaultRegistry = jsplugin.NewRegistry()
	defaultPluginDispatcher = &pluginRouteDispatcher{registry: jsplugin.DefaultRegistry}
	t.Cleanup(func() { jsplugin.DefaultRegistry, defaultPluginDispatcher = previousRegistry, previousDispatcher })
	reg := extension.NewRegistry()
	require.NoError(t, chuanapi.Register(reg))
	require.NoError(t, imagegen.Register(reg, lifecycle.NewGroup()))
	require.NoError(t, canvaslink.Register(reg))
	require.NoError(t, reg.Freeze())
	engine := gin.New()
	require.NoError(t, setProcessRouterWithRegistry(engine, WebAssets{Disabled: true}, role, reg))
	return engine
}

func TestStandaloneProcessesMountTheirActualRouteFamilies(t *testing.T) {
	for _, role := range []extension.ProcessRole{extension.ProcessGateway, extension.ProcessAdmin, extension.ProcessWorker} {
		t.Run(string(role), func(t *testing.T) {
			engine := standaloneRouterFixture(t, role)
			routes := map[string]bool{}
			for _, route := range engine.Routes() {
				routes[route.Method+" "+route.Path] = true
			}
			assert.True(t, routes["GET /api/healthz"])
			assert.True(t, routes["HEAD /api/readyz"])
			assert.Equal(t, role == extension.ProcessGateway, routes["POST /v1/chat/completions"])
			assert.Equal(t, role == extension.ProcessGateway, routes["POST /v1/images/tasks/generations"])
			assert.Equal(t, role == extension.ProcessAdmin, routes["POST /api/user/login"])
			assert.Equal(t, role == extension.ProcessAdmin, routes["GET /api/support/tickets"])
			assert.Equal(t, role == extension.ProcessAdmin, routes["GET /api/user/auth/canvas-link/config"])
			assert.Equal(t, role == extension.ProcessAdmin, routes["POST /api/canvas-link/exchange"])
			assert.Equal(t, role == extension.ProcessAdmin, routes["GET /api/billing/speed/mode"])
			assert.Equal(t, role == extension.ProcessAdmin, routes["PUT /api/billing/speed/mode"])
			for _, endpoint := range []string{
				"GET /api/user/usdt/options", "GET /api/user/usdt/orders",
				"GET /api/user/usdt/orders/:id", "GET /api/user/usdt/order-requests/:key",
				"POST /api/user/usdt/orders", "POST /api/user/usdt/notify",
				"GET /api/option/usdt", "PUT /api/option/usdt", "GET /api/option/usdt/orders",
			} {
				assert.Equal(t, role == extension.ProcessAdmin, routes[endpoint], endpoint)
			}
			if role == extension.ProcessWorker {
				assert.Len(t, routes, 4)
			}
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/healthz", nil))
			assert.Equal(t, http.StatusOK, response.Code)
			assert.Contains(t, response.Header().Get("Cache-Control"), "no-store")
			if role != extension.ProcessGateway {
				response = httptest.NewRecorder()
				engine.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
				assert.Equal(t, http.StatusNotFound, response.Code)
			}
		})
	}
}

func TestStandaloneAdminRejectsPaidDispatchBeforeAnyHandler(t *testing.T) {
	engine := standaloneRouterFixture(t, extension.ProcessAdmin)
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/user/key-diagnostics/runs"},
		{http.MethodPost, "/api/user/playground/chat"},
		{http.MethodGet, "/api/channel/test/1"},
		{http.MethodPost, "/api/plugin/task/vendor/dryrun"},
		{http.MethodPost, "/api/request_plugin/dry_run"},
	} {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
		assert.Equal(t, http.StatusServiceUnavailable, response.Code, tc.path)
		assert.Contains(t, response.Body.String(), "standalone_dispatch_unavailable")
	}
}

func TestStandaloneGatewayNeverFallsThroughControlPathsToPlugins(t *testing.T) {
	engine := standaloneRouterFixture(t, extension.ProcessGateway)
	var fallbackCalls int
	engine.NoRoute(func(c *gin.Context) { fallbackCalls++; c.Status(http.StatusNoContent) })
	for _, path := range []string{"/api/user/login", "/api", "/public-api/status", "/api/user/%6cogin"} {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(http.MethodPost, path, nil))
		assert.Equal(t, http.StatusNotFound, response.Code, path)
	}
	assert.Zero(t, fallbackCalls)
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/vendor/api/v3/jobs", nil))
	assert.Equal(t, http.StatusNoContent, response.Code)
	assert.Equal(t, 1, fallbackCalls, "the plugin's explicit namespace remains available")
}
