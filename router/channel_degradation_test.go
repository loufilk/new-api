package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestChannelDegradationPermission(t *testing.T) {
	assertChannelRoutePermission(t, http.MethodGet, "/degradation", authz.ChannelRead, controller.GetChannelDegradation)
	engine := gin.New()
	registerChannelRoutes(engine.Group("/api"))
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/channel/degradation", nil))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.NotContains(t, w.Body.String(), "samples")
}
