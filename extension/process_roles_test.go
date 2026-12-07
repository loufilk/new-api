package extension

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStandaloneManifestRejectsUnownedAndUnknownExtensions(t *testing.T) {
	for _, tc := range []struct {
		name, extension string
		owner           ProcessRole
	}{
		{"unowned", "known", ""},
		{"unknown extension", "unreviewed", ProcessGateway},
		{"worker ingress", "known", ProcessWorker},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewRegistry()
			require.NoError(t, reg.RegisterRouteSet(RouteSet{Extension: tc.extension, Name: "routes", Priority: PriorityBeforePlugin, Owner: tc.owner, Register: noopRoutes}))
			require.Error(t, reg.ValidateStandaloneManifest([]string{"known"}))
		})
	}
	reg := NewRegistry()
	require.NoError(t, reg.RegisterModelSet(ModelSet{Extension: "unknown_schema", Name: "models", Phase: PhaseAfterCoreModels, Models: []any{&struct{ ID uint }{}}}))
	require.Error(t, reg.ValidateStandaloneManifest([]string{"known"}), "schema-only extensions need a reviewed manifest too")
}

func TestStandaloneRoutesKeepScopesAndRejectLateUnownedContributions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	reg := NewRegistry()
	for _, owner := range []ProcessRole{ProcessGateway, ProcessAdmin} {
		require.NoError(t, reg.RegisterRouteSet(RouteSet{
			Extension: "known", Name: string(owner), Priority: PriorityBeforePlugin, Owner: owner,
			RegisterScoped: func(scopes RouteScopes) error {
				scopes.API.GET("/"+string(owner), func(c *gin.Context) { c.Status(http.StatusNoContent) })
				return nil
			},
		}))
	}
	require.NoError(t, reg.ValidateStandaloneManifest([]string{"known"}))
	engine := gin.New()
	var authCalls int
	api := engine.Group("/api", func(c *gin.Context) { authCalls++; c.Next() })
	require.NoError(t, reg.ApplyRoutesForProcess(RouteScopes{Engine: engine, API: api}, PriorityBeforePlugin, ProcessAdmin))
	for _, path := range []string{"/api/admin", "/api/gateway"} {
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if path == "/api/admin" {
			assert.Equal(t, http.StatusNoContent, response.Code)
		} else {
			assert.Equal(t, http.StatusNotFound, response.Code)
		}
	}
	assert.Equal(t, 1, authCalls, "retained routes must use the host's protected group")
	require.NoError(t, reg.RegisterRouteSet(RouteSet{Extension: "known", Name: "later", Priority: PriorityAfterPlugin, Register: noopRoutes}))
	other := gin.New()
	require.Error(t, reg.ApplyRoutesForProcess(RouteScopes{Engine: other, API: other.Group("/api")}, PriorityBeforePlugin, ProcessGateway))
	assert.Empty(t, other.Routes(), "validate the whole runtime manifest before applying a prefix")
}
