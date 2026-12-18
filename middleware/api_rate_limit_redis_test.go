package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAPILimitRouter(t *testing.T) *gin.Engine {
	t.Helper()
	previous, num, duration := common.GlobalApiRateLimitEnable, common.GlobalApiRateLimitNum, common.GlobalApiRateLimitDuration
	common.GlobalApiRateLimitEnable, common.GlobalApiRateLimitNum, common.GlobalApiRateLimitDuration = true, 2, 60
	t.Cleanup(func() {
		CloseAPIRateLimitRedis()
		common.GlobalApiRateLimitEnable, common.GlobalApiRateLimitNum, common.GlobalApiRateLimitDuration = previous, num, duration
	})
	engine := gin.New()
	require.NoError(t, engine.SetTrustedProxies(nil))
	engine.GET("/api/groups", GlobalAPIRateLimit(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	engine.PUT("/api/channel", GlobalAPIRateLimit(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	engine.GET("/critical", rateLimitFactory(1, 30, "CT"), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	return engine
}

func TestDedicatedAPILimitIsolation(t *testing.T) {
	primary, client := useRateLimitMiniRedis(t)
	local := miniredis.RunT(t)
	apiLimitRedis = redis.NewClient(&redis.Options{Addr: local.Addr()})
	engine := newAPILimitRouter(t)
	const peer = "192.0.2.142:3000"
	assert.Equal(t, 204, performRateLimitRequest(engine, "/critical", peer).Code)
	assert.Equal(t, 429, performRateLimitRequest(engine, "/critical", peer).Code)
	assert.Empty(t, local.Keys())
	require.NoError(t, client.Close())
	assert.Equal(t, 204, performRateLimitRequest(engine, "/api/groups", peer).Code)
	assert.Equal(t, 204, performRateLimitRequest(engine, "/api/groups", peer).Code)
	response := performRateLimitRequest(engine, "/api/groups", peer)
	assert.Equal(t, 429, response.Code)
	assert.Equal(t, "60", response.Header().Get("Retry-After"))
	assert.Len(t, primary.Keys(), 1)
	local.FastForward(time.Minute)
	assert.Equal(t, 204, performRateLimitRequest(engine, "/api/groups", peer).Code)
	assert.Equal(t, 500, performRateLimitRequest(engine, "/critical", peer).Code)
}

func TestDedicatedAPILimitCutoverEnforcesExistingWindow(t *testing.T) {
	primary, _ := useRateLimitMiniRedis(t)
	engine := newAPILimitRouter(t)
	const peer = "192.0.2.143:3000"
	for range 2 {
		require.Equal(t, 204, performRateLimitRequest(engine, "/api/groups", peer).Code)
	}
	primary.FastForward(40 * time.Second)
	local := miniredis.RunT(t)
	apiLimitRedis = redis.NewClient(&redis.Options{Addr: local.Addr()})
	apiLimitOverlapUntil = time.Now().Add(time.Minute)
	response := performRateLimitRequest(engine, "/api/groups", peer)
	assert.Equal(t, 429, response.Code)
	assert.Equal(t, "20", response.Header().Get("Retry-After"))
	primary.FastForward(20 * time.Second)
	local.FastForward(20 * time.Second)
	assert.Equal(t, 204, performRateLimitRequest(engine, "/api/groups", peer).Code)
	apiLimitOverlapUntil = time.Unix(1, 0)
	assert.Equal(t, 429, performRateLimitRequest(engine, "/api/groups", peer).Code)
}

func TestDedicatedAPILimitFailureDoesNotReplayWrites(t *testing.T) {
	primary, _ := useRateLimitMiniRedis(t)
	engine := newAPILimitRouter(t)
	local := miniredis.RunT(t)
	apiLimitRedis = redis.NewClient(&redis.Options{Addr: local.Addr(), MaxRetries: -1})
	local.SetError("ERR unavailable")
	request := httptest.NewRequest(http.MethodPut, "/api/channel", nil)
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)
	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.Equal(t, "1", response.Header().Get("Retry-After"))
	assert.Contains(t, response.Header().Get("Cache-Control"), "no-store")
	assert.JSONEq(t, `{"success":false,"message":"Please try again later.","message_key":"Please try again later."}`, response.Body.String())
	assert.Empty(t, primary.Keys())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	response = httptest.NewRecorder()
	engine.ServeHTTP(response, request.WithContext(ctx))
	assert.Equal(t, 499, response.Code)
}

func TestDedicatedAPILimitRejectsInvalidConfig(t *testing.T) {
	useRateLimitMiniRedis(t)
	newAPILimitRouter(t)
	t.Setenv("GLOBAL_API_RATE_LIMIT_REDIS_SOCKET", filepath.Join(t.TempDir(), "missing.sock"))
	t.Setenv("GLOBAL_API_RATE_LIMIT_OVERLAP_UNTIL", "invalid")
	require.ErrorContains(t, InitAPIRateLimitRedis(), "deadline")
	t.Setenv("GLOBAL_API_RATE_LIMIT_OVERLAP_UNTIL", "")
	require.ErrorContains(t, InitAPIRateLimitRedis(), "unavailable")
}

func TestDedicatedAPILimitRealSocket(t *testing.T) {
	socket := os.Getenv("TEST_API_LIMIT_SOCKET")
	if socket == "" {
		t.Skip("requires an isolated Redis Unix socket")
	}
	_, client := useRateLimitMiniRedis(t)
	engine := newAPILimitRouter(t)
	t.Setenv("GLOBAL_API_RATE_LIMIT_REDIS_SOCKET", socket)
	t.Setenv("GLOBAL_API_RATE_LIMIT_OVERLAP_UNTIL", "2000-01-01T00:00:00Z")
	require.NoError(t, InitAPIRateLimitRedis())
	require.NoError(t, client.Close())
	const peer = "192.0.2.145:3000"
	for range 2 {
		require.Equal(t, 204, performRateLimitRequest(engine, "/api/groups", peer).Code)
	}
	CloseAPIRateLimitRedis()
	require.NoError(t, InitAPIRateLimitRedis())
	assert.Equal(t, 429, performRateLimitRequest(engine, "/api/groups", peer).Code)
}
