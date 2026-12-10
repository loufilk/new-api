package controller

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TEST_POSTGRES_DSN must allow creating a temporary database. Use a dedicated
// loopback TEST_AUTH_REDIS_DSN since real reservations are keyed by account ID.
func TestRelaySpeedBillingPostgres(t *testing.T) {
	if os.Getenv("TEST_POSTGRES_DSN") == "" || os.Getenv("TEST_AUTH_REDIS_DSN") == "" {
		t.Skip("requires isolated TEST_POSTGRES_DSN and TEST_AUTH_REDIS_DSN")
	}
	const (
		role      = `data: {"id":"chat","choices":[{"index":0,"delta":{"role":"assistant"}}]}` + "\n\n"
		text      = `data: {"id":"chat","choices":[{"index":0,"delta":{"content":"some output"}}]}` + "\n\n"
		usage     = `data: {"id":"chat","choices":[],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}` + "\n\n"
		prompt    = `data: {"id":"chat","choices":[],"usage":{"prompt_tokens":7,"completion_tokens":0,"total_tokens":7}}` + "\n\n"
		total     = `data: {"id":"chat","choices":[],"usage":{"total_tokens":10}}` + "\n\n"
		tool      = `data: {"id":"chat","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"check_stock","arguments":"{}"}}]}}],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}` + "\n\n"
		created   = `data: {"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}` + "\n\n"
		delta     = `data: {"type":"response.output_text.delta","delta":"some output"}` + "\n\n"
		rejected  = `{"error":{"type":"invalid_request_error","code":"invalid_request","message":"refused"}}`
		streamErr = `data: {"error":{"type":"server_error","code":"upstream_error","message":"failed"},"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}` + "\n\n"
	)
	for _, tc := range []struct {
		name, body            string
		httpStatus            int
		stream, responses     bool
		pricing               string
		unknown, success      bool
		input, output, charge int
	}{
		{name: "http_rejection", body: rejected, httpStatus: http.StatusBadRequest},
		{name: "xai_rejection_with_fee_enabled", body: `{"error":{"type":"invalid_request_error","code":"safety_check_type_csam","message":"Request blocked"}}`, httpStatus: http.StatusBadRequest},
		{name: "stream_rejection", body: streamErr, stream: true},
		{name: "stream_error_after_usage", body: text + usage + streamErr, stream: true, input: 7, output: 3, charge: 13},
		{name: "interrupted_without_usage", body: role, stream: true, unknown: true},
		{name: "interrupted_without_native_counts", body: text, stream: true, unknown: true},
		{name: "interrupted_total_only", body: total, stream: true, unknown: true},
		{name: "interrupted_prompt_only", body: prompt + text, stream: true, input: 7, charge: 7},
		{name: "interrupted_partial_and_replay", body: text + usage + usage, stream: true, input: 7, output: 3, charge: 13},
		{name: "interrupted_tool_only", body: tool + tool, stream: true, charge: 20},
		{name: "legacy_price_with_output", body: text, stream: true, pricing: "legacy", charge: 50},
		{name: "responses_audio_per_call", body: created + delta, stream: true, responses: true, pricing: "audio", charge: 50},
		{name: "responses_fixed_prelude", body: created, stream: true, responses: true, pricing: "fixed", unknown: true},
		{name: "responses_fixed_output", body: created + delta, stream: true, responses: true, pricing: "fixed", charge: 50},
		{name: "responses_unpriced_output", body: created + delta, stream: true, responses: true, unknown: true},
		{name: "success_without_native_counts", body: text + "data: [DONE]\n\n", stream: true, success: true, output: 3, charge: 6},
		{name: "success", body: `{"id":"chat","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":5,"total_tokens":16}}`, success: true, input: 11, output: 5, charge: 21},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The relay fixture initializes process-wide clients and billing factories.
			if runStalePaymentFixtureChild(t) {
				return
			}
			audit, err := os.CreateTemp(t.TempDir(), "relay-*.log")
			require.NoError(t, err)
			previous := gin.DefaultErrorWriter
			gin.DefaultErrorWriter = io.MultiWriter(previous, audit)
			t.Cleanup(func() {
				gin.DefaultErrorWriter = previous
				require.NoError(t, audit.Close())
			})
			f, prefix, drained := newSpeedRelayFixture(t)
			if tc.name == "xai_rejection_with_fee_enabled" {
				f.channel.Type = constant.ChannelTypeXai
				settings := model_setting.GetGrokSettings()
				settings.ViolationDeductionEnabled, settings.ViolationDeductionAmount = true, 0.001
			}
			// The fixture disables input estimation. Each output token costs
			// 2 units, so the 64-token limit reserves 128 units.
			held := 128
			switch tc.pricing {
			case "audio":
				f.modelName = "gpt-4o-audio-speed-test"
				f.channel.Models = f.modelName
				require.NoError(t, f.db.Create(&model.Model{ModelName: f.modelName, Status: 1, BonusEligible: common.GetPointer(true)}).Error)
				require.NoError(t, f.db.Create(&model.Ability{Group: "default", Model: f.modelName, ChannelId: f.channel.Id, Enabled: true}).Error)
				fallthrough
			case "legacy":
				require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(fmt.Sprintf(`{"%s":0.0001}`, f.modelName)))
				held = 50
			case "fixed":
				prices, ok := config.GlobalConfig.Get("billing_setting").(*billing_setting.BillingSetting)
				require.True(t, ok)
				prices.BillingMode[f.modelName] = billing_setting.BillingModeTieredExpr
				prices.BillingExpr[f.modelName] = `tier("request", fixed(0.0001))`
				held = 50
			}
			path, format := "/v1/chat/completions", types.RelayFormatOpenAI
			body := fmt.Sprintf(`{"model":"%s","stream":%t,"max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`, f.modelName, tc.stream)
			if tc.responses {
				path, format = "/v1/responses", types.RelayFormatOpenAIResponses
				body = fmt.Sprintf(`{"model":"%s","stream":true,"max_output_tokens":64,"input":"hello"}`, f.modelName)
			}
			var calls atomic.Int32
			var observed atomic.Value
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, path, r.URL.Path)
				holds, readErr := common.RDB.HGetAll(r.Context(), prefix+"amounts").Result()
				assert.NoError(t, readErr)
				observed.Store(holds)
				if tc.stream {
					w.Header().Set("Content-Type", "text/event-stream")
				} else {
					w.Header().Set("Content-Type", "application/json")
				}
				if tc.httpStatus != 0 {
					w.WriteHeader(tc.httpStatus)
				}
				_, _ = io.WriteString(w, tc.body) // A truncated stream ends without [DONE].
			}))
			defer upstream.Close()
			f.channel.BaseURL = common.GetPointer(upstream.URL)
			engine := gin.New()
			engine.Use(middleware.RequestId())
			engine.POST(path, func(c *gin.Context) {
				f.context(c)
				require.Nil(t, middleware.SetupContextForSelectedChannel(c, &f.channel, f.modelName))
				Relay(c, format)
				assert.Equal(t, tc.unknown, relay.RequestBillingDeliveryUnknown(c))
			})
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			id := rec.Header().Get(common.RequestIdKey)
			require.NotEmpty(t, id)
			require.EqualValues(t, 1, calls.Load(), rec.Body.String())
			require.Equal(t, map[string]string{id: fmt.Sprintf("%d|wallet|%d", held, f.token.Id)}, observed.Load())
			if tc.unknown {
				logs, err := os.ReadFile(audit.Name())
				require.NoError(t, err)
				event := fmt.Sprintf("event=speed_billing_delivery_unknown request_id=%q", id)
				assert.Equal(t, 1, strings.Count(string(logs), event), "one review record across repeated failure processing")
			}
			if tc.success {
				assert.Equal(t, http.StatusOK, rec.Code)
				assert.NotContains(t, rec.Body.String(), `"error"`)
				if tc.stream {
					assert.Contains(t, rec.Body.String(), "[DONE]")
				} else {
					assert.Contains(t, rec.Body.String(), `"ok"`)
				}
			} else {
				assert.Contains(t, rec.Body.String(), `"error"`)
			}
			ctx := t.Context()
			// Wait for the real Redis consumer to commit and acknowledge any
			// events before asserting the absence of a debit.
			require.Eventually(t, drained, 5*time.Second, 10*time.Millisecond)
			var receipts []model.SpeedBillingReceipt
			require.NoError(t, f.db.Find(&receipts).Error)
			want := tc.charge
			if want > 0 {
				// Replay the committed payload as if an acknowledgement was lost.
				require.Len(t, receipts, 1)
				var event model.SpeedBillingEvent
				require.NoError(t, common.UnmarshalJsonStr(receipts[0].Payload, &event))
				require.NoError(t, model.EnqueueSpeedBilling(ctx, event))
				require.Eventually(t, drained, 5*time.Second, 10*time.Millisecond)
				require.NoError(t, f.db.Find(&receipts).Error)
			}
			stream := common.SpeedBillingConfigSnapshot().Stream
			delivery, err := common.RDB.XInfoStream(ctx, stream).Result()
			require.NoError(t, err)
			dead, err := common.RDB.XLen(ctx, stream+":dead").Result()
			require.NoError(t, err)
			assert.Zero(t, dead)
			var user model.User
			var key model.Token
			var ledger []model.BalanceLedger
			require.NoError(t, f.db.First(&user, f.user.Id).Error)
			require.NoError(t, f.db.First(&key, f.token.Id).Error)
			require.NoError(t, f.db.Find(&ledger).Error)
			t.Logf("request_id=%s held=%d wallet=%d key=%d receipts=%d ledger=%d", id, held, 1000-user.Quota, 1000-key.RemainQuota, len(receipts), len(ledger))
			assert.Equal(t, 1000-want, user.Quota)
			assert.Equal(t, 1000-want, user.QuotaPaid)
			assert.Equal(t, want, user.UsedQuota)
			assert.Equal(t, 1000-want, key.RemainQuota)
			assert.Equal(t, want, key.UsedQuota)
			if want == 0 {
				assert.Zero(t, delivery.EntriesAdded, "a release must not queue a spend")
				assert.Empty(t, receipts)
				assert.Empty(t, ledger)
				assert.Zero(t, user.RequestCount)
				return
			}
			assert.EqualValues(t, 2, delivery.EntriesAdded, "one finalization and one explicit replay")
			assert.Equal(t, 1, user.RequestCount)
			require.Len(t, receipts, 1)
			assert.Equal(t, id, receipts[0].RequestID)
			assert.Equal(t, f.token.Id, receipts[0].TokenID)
			assert.EqualValues(t, tc.input, receipts[0].PromptTokens)
			assert.EqualValues(t, tc.output, receipts[0].CompletionTokens)
			assert.Equal(t, want, receipts[0].Quota)
			require.Len(t, ledger, 1)
			assert.Equal(t, id, ledger[0].RequestId)
			assert.Equal(t, -want, ledger[0].Delta)
			assert.Equal(t, user.Quota, ledger[0].TotalAfter)
		})
	}
}

// Each case runs in a fresh child process with its own database and queue.
func newSpeedRelayFixture(t *testing.T) (*initialReservationHTTPFixture, string, func() bool) {
	t.Helper()
	f := newInitialReservationHTTPFixture(t, service.BillingSourceWallet)
	require.NoError(t, model.MigrateSpeedBilling(f.db))
	require.NoError(t, f.db.AutoMigrate(&model.TokenRoutingMetric{}))
	require.NoError(t, f.db.Model(&f.user).Updates(map[string]any{"quota_paid": 1000, "quota_reward": 0, "quota_bonus": 0}).Error)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString("{}"))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(fmt.Sprintf(`{"%s":1}`, f.modelName)))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(fmt.Sprintf(`{"%s":2}`, f.modelName)))
	operation_setting.SetToolPriceForTest("check_stock", 0.04) // 20 quota per call
	constant.StreamingTimeout = 10
	common.RetryTimes = 0
	service.InitHttpClient()
	opts, err := redis.ParseURL(os.Getenv("TEST_AUTH_REDIS_DSN"))
	require.NoError(t, err)
	host, _, err := net.SplitHostPort(opts.Addr)
	require.NoError(t, err)
	require.True(t, net.ParseIP(host).IsLoopback())
	rdb := redis.NewClient(opts)
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	ctx := t.Context()
	prefix := fmt.Sprintf("newapi:speed:hold:{user:%d}:", f.user.Id)
	holdKeys := []string{prefix + "amounts", prefix + "expiry", prefix + "totals"}
	n, err := rdb.Exists(ctx, holdKeys...).Result()
	require.NoError(t, err)
	require.Zero(t, n, "use an isolated Redis database")
	cfg := common.DefaultSpeedBillingConfig()
	cfg.Stream = "newapi:speed:test:" + common.NewRequestId()
	cfg.Workers, cfg.RedisTimeout, cfg.FlushInterval = 1, time.Second, 5*time.Millisecond
	common.RedisEnabled, common.RDB = true, rdb
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	require.NoError(t, rdb.XGroupCreateMkStream(ctx, cfg.Stream, cfg.Group, "0").Err())
	stop, err := model.StartSpeedBilling(ctx, true)
	require.NoError(t, err)
	t.Cleanup(func() {
		drain, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, stop(drain))
		waitTaskSubmissionFixtureQuiescence(t)
		require.NoError(t, rdb.Del(drain, append(holdKeys, cfg.Stream, cfg.Stream+":retries", cfg.Stream+":dead")...).Err())
	})

	drained := func() bool {
		keys, err := rdb.Exists(ctx, holdKeys...).Result()
		length, queueErr := rdb.XLen(ctx, cfg.Stream).Result()
		return err == nil && keys == 0 && queueErr == nil && length == 0
	}
	return f, prefix, drained
}

// A failed local insert after confirmed acceptance must keep the quoted
// submission amount. The same transport failure without an ID has no price.
func TestSpeedTaskDeliveryPostgres(t *testing.T) {
	if os.Getenv("TEST_POSTGRES_DSN") == "" || os.Getenv("TEST_AUTH_REDIS_DSN") == "" {
		t.Skip("requires isolated TEST_POSTGRES_DSN and TEST_AUTH_REDIS_DSN")
	}
	for _, tc := range []struct {
		name   string
		charge int
	}{
		{"ambiguous_send", 0},
		{"accepted_insert_failure", 37},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if runStalePaymentFixtureChild(t) {
				return
			}
			f, _, drained := newSpeedRelayFixture(t)
			c := taskSubmissionTestContext()
			f.context(c)
			info := taskSubmissionRelayInfo(nil)
			info.RequestId = common.NewRequestId()
			c.Set(common.RequestIdKey, info.RequestId)
			info.OriginModelName, info.UserId, info.TokenId, info.TokenKey = f.modelName, f.user.Id, f.token.Id, f.token.Key
			info.ChannelId = f.channel.Id
			info.UserSetting.BillingPreference = "wallet_only"
			info.PriceData.GroupRatioInfo.GroupRatio = 1
			f.channel.Type = constant.ChannelTypeTaskPlugin
			info.LockedChannel = &f.channel
			require.Nil(t, service.PreConsumeBilling(c, 128, info))
			require.True(t, service.IsSpeedBillingSession(info))
			if tc.charge > 0 {
				require.NoError(t, f.db.Migrator().DropTable(&model.Task{}))
			}
			calls := 0
			_, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
				calls++
				if tc.charge == 0 {
					return nil, &dto.TaskError{DeliveryUnknown: true, Code: "unknown", StatusCode: 502, LocalError: true}
				}
				return &relay.TaskSubmitResult{UpstreamTaskID: "accepted", Quota: tc.charge, Platform: "task_plugin"}, nil
			})
			require.Equal(t, 1, calls)
			require.NotNil(t, taskErr)
			if tc.charge > 0 {
				require.Equal(t, "task_insert_failed", taskErr.Code)
			} else {
				require.True(t, taskErr.DeliveryUnknown)
			}
			service.PreserveUnknownTaskDelivery(info)
			info.Billing.Refund(c)
			require.Eventually(t, drained, 5*time.Second, 10*time.Millisecond)
			var user model.User
			var key model.Token
			var receipts []model.SpeedBillingReceipt
			require.NoError(t, f.db.First(&user, f.user.Id).Error)
			require.NoError(t, f.db.First(&key, f.token.Id).Error)
			require.NoError(t, f.db.Find(&receipts).Error)
			assert.Equal(t, 1000-tc.charge, user.Quota)
			assert.Equal(t, 1000-tc.charge, key.RemainQuota)
			if tc.charge == 0 {
				assert.Empty(t, receipts)
				return
			}
			require.Len(t, receipts, 1)
			assert.Equal(t, info.RequestId, receipts[0].RequestID)
			assert.Equal(t, tc.charge, receipts[0].Quota)
		})
	}
}
