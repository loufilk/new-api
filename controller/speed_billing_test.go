package controller

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBillingModeAdmissionAllowsTargetCancellationWithBlockedAccounts(t *testing.T) {
	for _, test := range []struct {
		name     string
		accounts model.BillingModeGateSummary
		allowed  bool
	}{
		{"running account keeps old mode", model.BillingModeGateSummary{Waiting: 1, Reason: "accounts_waiting_for_existing_work"}, true},
		{"unknown account does not veto other accounts or cancellation", model.BillingModeGateSummary{Waiting: 1, Blocked: 1, Reason: "account_reconciliation_required"}, true},
		{"uninitialized shared admission cannot accept a new target", model.BillingModeGateSummary{Reason: "admission_gate_not_ready"}, false},
		{"lost shared state requires reconciliation", model.BillingModeGateSummary{Reason: "redis_continuity_unavailable"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.allowed, billingModeAdmissionAvailable(test.accounts))
		})
	}
}

func TestBillingModeUpdateRejectsInvalidRequestsBeforeMutation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.PUT("/mode", UpdateBillingMode)
	for _, test := range []struct {
		name, contentType, body, fetchSite string
		status                             int
	}{
		{"form input", "application/x-www-form-urlencoded", "target_mode=speed_first&expected_revision=0", "", http.StatusUnsupportedMediaType},
		{"cross-site", "application/json", `{"target_mode":"speed_first","expected_revision":0}`, "cross-site", http.StatusForbidden},
		{"missing revision", "application/json", `{"target_mode":"speed_first"}`, "", http.StatusBadRequest},
		{"invalid mode", "application/json", `{"target_mode":"other","expected_revision":0}`, "", http.StatusBadRequest},
		{"negative revision", "application/json", `{"target_mode":"strict","expected_revision":-1}`, "", http.StatusBadRequest},
		{"unknown authority field", "application/json", `{"target_mode":"speed_first","expected_revision":0,"runtime_ready":true}`, "", http.StatusBadRequest},
		{"multiple bodies", "application/json", `{"target_mode":"speed_first","expected_revision":0}{}`, "", http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPut, "/mode", strings.NewReader(test.body))
			request.Header.Set("Content-Type", test.contentType)
			request.Header.Set("Sec-Fetch-Site", test.fetchSite)
			response := httptest.NewRecorder()
			engine.ServeHTTP(response, request)
			assert.Equal(t, test.status, response.Code)
		})
	}
}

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
		assert.EqualValues(t, cfg.OutputEstimateTokens, body.Data["configuration"].(map[string]any)["output_estimate_tokens"])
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
