package controller

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A read-only admin instance must observe the live stream even though it has
// never run a worker. Missing/unreachable queues must stay unknown, not zero.
func TestSpeedBillingStatusObservesSharedRedisQueue(t *testing.T) {
	dsn := os.Getenv("TEST_AUTH_REDIS_DSN")
	if dsn == "" {
		t.Skip("requires disposable TEST_AUTH_REDIS_DSN")
	}
	opts, err := redis.ParseURL(dsn)
	require.NoError(t, err)
	host, _, err := net.SplitHostPort(opts.Addr)
	require.NoError(t, err)
	require.True(t, net.ParseIP(host).IsLoopback())
	opts.ContextTimeoutEnabled, opts.MaxRetries = true, -1
	client := redis.NewClient(opts)
	require.NoError(t, client.Ping(t.Context()).Err())
	oldClient, oldEnabled := common.RDB, common.RedisEnabled
	oldCfg := common.SpeedBillingConfigSnapshot()
	cfg := common.DefaultSpeedBillingConfig()
	cfg.Stream = "newapi:speed:status-test:queue"
	common.RDB, common.RedisEnabled = client, true
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	require.NoError(t, client.Del(t.Context(), cfg.Stream, cfg.Stream+":dead").Err())
	t.Cleanup(func() {
		require.NoError(t, client.Del(context.Background(), cfg.Stream, cfg.Stream+":dead").Err())
		require.NoError(t, client.Close())
		common.RDB, common.RedisEnabled = oldClient, oldEnabled
		require.NoError(t, common.SetSpeedBillingConfig(oldCfg))
	})
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.GET("/status", GetSpeedBillingStatus)
	read := func() map[string]any {
		t.Helper()
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/status", nil))
		require.Equal(t, http.StatusOK, response.Code)
		var body struct {
			Success bool           `json:"success"`
			Data    map[string]any `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
		require.True(t, body.Success)
		assert.EqualValues(t, 131072, body.Data["configuration"].(map[string]any)["output_estimate_tokens"])
		return body.Data["queue"].(map[string]any)
	}
	missing := read()
	assert.Equal(t, false, missing["available"])
	assert.Equal(t, "consumer_group_missing", missing["error"])
	assert.Nil(t, missing["pending"])
	require.NoError(t, client.XGroupCreateMkStream(t.Context(), cfg.Stream, cfg.Group, "0").Err())
	for range 2 {
		require.NoError(t, client.XAdd(t.Context(), &redis.XAddArgs{Stream: cfg.Stream, Values: map[string]any{"payload": "synthetic"}}).Err())
	}
	require.NoError(t, client.XReadGroup(t.Context(), &redis.XReadGroupArgs{Group: cfg.Group, Consumer: "other-node", Streams: []string{cfg.Stream, ">"}, Count: 1, Block: -1}).Err())
	require.NoError(t, client.XAdd(t.Context(), &redis.XAddArgs{Stream: cfg.Stream + ":dead", Values: map[string]any{"payload": "synthetic"}}).Err())
	actual := read()
	assert.Equal(t, true, actual["available"])
	assert.EqualValues(t, 2, actual["stream_length"])
	assert.EqualValues(t, 1, actual["pending"])
	assert.EqualValues(t, 1, actual["dead_letters"])
	assert.GreaterOrEqual(t, int64(actual["sampled_at"].(float64)), time.Now().Unix()-2)
	common.RedisEnabled = false
	disabled := read()
	assert.Equal(t, "redis_disabled", disabled["error"])
	assert.Nil(t, disabled["stream_length"])
	closed := redis.NewClient(opts)
	require.NoError(t, closed.Close())
	common.RDB, common.RedisEnabled = closed, true
	unavailable := read()
	assert.Equal(t, "redis_queue_unavailable", unavailable["error"])
	assert.Equal(t, false, unavailable["available"])
	assert.Nil(t, unavailable["dead_letters"])
}
