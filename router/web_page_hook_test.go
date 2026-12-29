package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestServePageAnswersOnlyBrowserAddresses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previous := common.GlobalWebRateLimitEnable
	common.GlobalWebRateLimitEnable = false
	t.Cleanup(func() { common.GlobalWebRateLimitEnable = previous })
	engine := gin.New()
	SetWebRouter(engine, WebAssets{
		IndexPage: []byte("shell"),
		ServePage: func(c *gin.Context, shell []byte) { c.String(http.StatusNotFound, "described "+string(shell)) },
	}, func(c *gin.Context) { c.Next() })

	for _, tc := range []struct {
		method, path string
		status       int
		described    bool
	}{
		{http.MethodGet, "/", http.StatusNotFound, true},
		{http.MethodGet, "/anything", http.StatusNotFound, true},
		{http.MethodHead, "/anything", http.StatusNotFound, true},
		{http.MethodPost, "/anything", http.StatusOK, false},
		{http.MethodGet, "/console", http.StatusFound, false},
		{http.MethodGet, "/static/js/missing.js", http.StatusNotFound, false},
		{http.MethodGet, "/api/missing", http.StatusNotFound, false},
		{http.MethodGet, "/v1/missing", http.StatusNotFound, false},
	} {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, nil))
		assert.Equal(t, tc.status, recorder.Code, tc.method+" "+tc.path)
		assert.Equal(t, tc.described, recorder.Body.String() == "described shell", tc.method+" "+tc.path)
		assert.Contains(t, recorder.Header().Get("Cache-Control"), "no-store", tc.path)
	}
}
