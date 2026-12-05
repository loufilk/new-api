package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The manifest is a rehearsal allowlist, not a process-role/auth policy. Keep
// it tied to actual host registrations before any Caddy routing experiment.
func TestControlPlaneReadManifestKeepsHostRoutesAndGuestDenial(t *testing.T) {
	data, err := os.ReadFile("../ops/server/isolation/admin-read-routes.json")
	require.NoError(t, err)
	var manifest struct {
		Routes []struct {
			Method  string `json:"method"`
			Path    string `json:"path"`
			Handler string `json:"handler"`
		} `json:"routes"`
	}
	require.NoError(t, json.Unmarshal(data, &manifest))
	require.Len(t, manifest.Routes, 6)

	previousLimit := common.GlobalApiRateLimitEnable
	common.GlobalApiRateLimitEnable = false
	t.Cleanup(func() { common.GlobalApiRateLimitEnable = previousLimit })
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetApiRouter(engine)
	registered := make(map[string]gin.RouteInfo)
	for _, route := range engine.Routes() {
		registered[route.Method+" "+route.Path] = route
	}
	seen := make(map[string]bool)
	for _, candidate := range manifest.Routes {
		t.Run(candidate.Path, func(t *testing.T) {
			require.Equal(t, http.MethodGet, candidate.Method)
			key := candidate.Method + " " + candidate.Path
			require.False(t, seen[key], "duplicate isolation route")
			seen[key] = true
			route, ok := registered[key]
			require.True(t, ok, "isolation cannot invent a route or alias")
			assert.True(t, strings.HasSuffix(route.Handler, "."+candidate.Handler), "wrong handler for %s: %s", key, route.Handler)

			// No DB, Redis, listener or service: missing credentials must be
			// rejected before query/export, rather than become an anonymous read.
			request := httptest.NewRequest(http.MethodGet, candidate.Path+"?user_id=1&username=fixture", nil)
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, request)
			assert.Equal(t, http.StatusUnauthorized, response.Code)
			assert.Contains(t, response.Body.String(), "AUTH_UNAUTHORIZED")
		})
	}
}
