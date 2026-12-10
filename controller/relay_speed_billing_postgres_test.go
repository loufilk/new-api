package controller

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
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
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	relaydto "github.com/QuantumNous/new-api/relaykit/dto"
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

type billingFinalFrameFailureWriter struct {
	gin.ResponseWriter
	matched int
}

func (w *billingFinalFrameFailureWriter) WriteString(frame string) (int, error) {
	if frame == "data: [DONE]\n\n" {
		w.matched++
		return 0, io.ErrClosedPipe
	}
	return w.ResponseWriter.WriteString(frame)
}

// TEST_POSTGRES_DSN must allow creating a temporary database. Use a dedicated
// loopback TEST_AUTH_REDIS_DSN since real reservations are keyed by account ID.
func TestRelaySpeedBillingPostgres(t *testing.T) {
	if os.Getenv("TEST_POSTGRES_DSN") == "" || os.Getenv("TEST_AUTH_REDIS_DSN") == "" {
		t.Skip("requires isolated TEST_POSTGRES_DSN and TEST_AUTH_REDIS_DSN")
	}
	const (
		estimated = `data: {"choices":[],"usage":{"prompt_tokens":99,"completion_tokens":99,"billing_usage":{"source":"oai_chat","estimated":true,"openai_usage":{"prompt_tokens":99,"completion_tokens":99}}}}` + "\n\n"
		sidecar   = `data: {"choices":[],"usage":{"billing_usage":{"source":"oai_chat","openai_usage":{"prompt_tokens":99,"completion_tokens":99}}}}` + "\n\n"
		foreign   = `data: {"choices":[],"usage":{"input_tokens":99,"output_tokens":99}}` + "\n\n"
		scaffold  = `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"type":"function"}]}}]}` + "\n\n"
		deny      = `data: {"type":"response.failed","response":{"status":"failed","error":{"type":"server_error","code":"provider_denied","message":"fixture refused"}}}` + "\n\n"
		cancel    = `data: {"type":"response.cancelled","code":"provider_cancelled","response":{"status":"cancelled"}}` + "\n\n"
		resPrompt = `data: {"type":"response.in_progress","response":{"status":"in_progress","usage":{"input_tokens":7}}}` + "\n\n"
		role      = `data: {"id":"chat","choices":[{"index":0,"delta":{"role":"assistant"}}]}` + "\n\n"
		text      = `data: {"id":"chat","choices":[{"index":0,"delta":{"content":"some output"}}]}` + "\n\n"
		finish    = `data: {"id":"chat","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"
		done      = "data: [DONE]\n\n"
		usage     = `data: {"id":"chat","choices":[],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}` + "\n\n"
		output    = `data: {"choices":[],"usage":{"completion_tokens":3,"total_tokens":3}}` + "\n\n"
		noFeeTool = `data: {"type":"response.output_item.done","output_index":0,"item":{"id":"tool_unpriced","type":"file_search_call","status":"completed"}}` + "\n\n"
		feeReject = `data: {"type":"response.failed","response":{"status":"failed","error":{"type":"invalid_request_error","code":"safety_check_type_csam","message":"fixture refused"}}}` + "\n\n"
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
		failFinalWrite        bool
		viaResponses         bool
		input, output, charge int
	}{
		{name: "http_rejection", body: rejected, httpStatus: http.StatusBadRequest},
		{name: "xai_rejection_with_fee_enabled", body: `{"error":{"type":"invalid_request_error","code":"safety_check_type_csam","message":"Request blocked"}}`, httpStatus: http.StatusBadRequest},
		{name: "stream_rejection", body: streamErr, stream: true},
		{name: "unpriced_tool_on_mapped_xai_rejection", body: noFeeTool + feeReject, stream: true, responses: true},
		{name: "stream_error_after_usage", body: text + usage + streamErr, stream: true, input: 7, output: 3, charge: 13},
		{name: "interrupted_without_usage", body: role, stream: true, unknown: true},
		{name: "interrupted_without_native_counts", body: text, stream: true, unknown: true},
		{name: "interrupted_total_only", body: total, stream: true, unknown: true},
		{name: "estimated_wire_usage_has_no_spend", body: text + estimated, stream: true, unknown: true},
		{name: "only_wire_sidecar_has_no_spend", body: text + sidecar, stream: true, unknown: true},
		{name: "only_foreign_bucket_has_no_spend", body: text + foreign, stream: true, unknown: true},
		{name: "keep_independent_prompt_despite_later_estimate", body: text + prompt + estimated, stream: true, input: 7, charge: 7},
		{name: "fixed_price_empty_tool_scaffolding_has_no_spend", body: scaffold, stream: true, pricing: "fixed", unknown: true},
		{name: "fixed_price_meaningful_provider_tool", body: tool, stream: true, pricing: "fixed", charge: 70},
		{name: "unmeasured_hybrid_cannot_pick_fixed_leaf", body: text, stream: true, pricing: "hybrid", unknown: true},
		{name: "positive_output_does_not_prove_missing_hybrid_p", body: text + output, stream: true, pricing: "hybrid", unknown: true},
		{name: "measured_hybrid_uses_actual_p", body: text + prompt, stream: true, pricing: "hybrid", input: 7, charge: 7},
		{name: "hybrid_tool_fee_does_not_select_base", body: tool, stream: true, pricing: "hybrid", charge: 20},
		{name: "converted_provider_refusal_is_not_unknown", body: deny, stream: true, viaResponses: true},
		{name: "converted_provider_cancellation_is_not_unknown", body: cancel, stream: true, viaResponses: true},
		{name: "converted_provider_refusal_retains_earlier_measurement", body: resPrompt + deny, stream: true, viaResponses: true, input: 7, charge: 7},
		{name: "finish_without_done_without_usage", body: text + finish, stream: true, unknown: true},
		{name: "finish_without_done_measured", body: text + finish + prompt, stream: true, input: 7, charge: 7},
		{name: "finish_without_done_fixed_price_output", body: text + finish, stream: true, pricing: "fixed", charge: 50},
		{name: "downstream_final_write_without_usage", body: text + finish + done, stream: true, failFinalWrite: true, unknown: true},
		{name: "downstream_final_write_measured", body: text + finish + usage + done, stream: true, failFinalWrite: true, input: 7, output: 3, charge: 13},
		{name: "downstream_final_write_fixed_price_output", body: text + finish + done, stream: true, failFinalWrite: true, pricing: "fixed", charge: 50},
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
			if tc.name == "xai_rejection_with_fee_enabled" || tc.name == "unpriced_tool_on_mapped_xai_rejection" {
				f.channel.Type = constant.ChannelTypeXai
				settings := model_setting.GetGrokSettings()
				previousEnabled, previousAmount := settings.ViolationDeductionEnabled, settings.ViolationDeductionAmount
				t.Cleanup(func() { settings.ViolationDeductionEnabled, settings.ViolationDeductionAmount = previousEnabled, previousAmount })
				settings.ViolationDeductionEnabled, settings.ViolationDeductionAmount = true, 0.001
				if tc.name == "unpriced_tool_on_mapped_xai_rejection" {
					f.channel.StatusCodeMapping = common.GetPointer(`{"502":"400"}`)
					toolKey := relaydto.BuildInToolFileSearch + ":" + f.modelName + "*"
					prices, ok := config.GlobalConfig.Get("tool_price_setting").(*operation_setting.ToolPriceSetting)
					require.True(t, ok)
					previous, existed := prices.Prices[toolKey]
					operation_setting.SetToolPriceForTest(toolKey, 0)
					t.Cleanup(func() {
						if existed {
							operation_setting.SetToolPriceForTest(toolKey, previous)
						} else {
							operation_setting.DeleteToolPriceForTest(toolKey)
						}
					})
					assertFeeEligibleUnpricedFileSearchRejection(t, tc.body, f.modelName, f.channel.GetStatusCodeMapping())
				}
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
			case "fixed", "hybrid":
				prices, ok := config.GlobalConfig.Get("billing_setting").(*billing_setting.BillingSetting)
				require.True(t, ok)
				prices.BillingMode[f.modelName] = billing_setting.BillingModeTieredExpr
				prices.BillingExpr[f.modelName] = `tier("request", fixed(0.0001))`
				if tc.pricing == "hybrid" {
					prices.BillingExpr[f.modelName] = `p > 0 ? tier("token", p * 2) : tier("request", fixed(0.0001))`
				}
				held = 50
			}
			path, format := "/v1/chat/completions", types.RelayFormatOpenAI
			body := fmt.Sprintf(`{"model":"%s","stream":%t,"max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`, f.modelName, tc.stream)
			if tc.responses {
				path, format = "/v1/responses", types.RelayFormatOpenAIResponses
				body = fmt.Sprintf(`{"model":"%s","stream":true,"max_output_tokens":64,"input":"hello"}`, f.modelName)
			}
			expectedUpstreamPath := path
			if tc.viaResponses {
				settings := model_setting.GetGlobalSettings()
				before := settings.ChatCompletionsToResponsesPolicy
				settings.ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{
					Enabled: true, ChannelIDs: []int{f.channel.Id}, ModelPatterns: []string{"^" + regexp.QuoteMeta(f.modelName) + "$"},
				}
				t.Cleanup(func() { settings.ChatCompletionsToResponsesPolicy = before })
				expectedUpstreamPath = "/v1/responses"
			}
			var calls atomic.Int32
			var observed atomic.Value
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, expectedUpstreamPath, r.URL.Path)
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
				var writer *billingFinalFrameFailureWriter
				if tc.failFinalWrite {
					writer = &billingFinalFrameFailureWriter{ResponseWriter: c.Writer}
					c.Writer = writer
				}
				Relay(c, format)
				if writer != nil {
					assert.Equal(t, 1, writer.matched, "must exercise native downstream final write")
				}
				if tc.viaResponses || tc.name == "unpriced_tool_on_mapped_xai_rejection" {
					assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
				}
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
			if tc.unknown || tc.viaResponses || tc.name == "unpriced_tool_on_mapped_xai_rejection" {
				logs, err := os.ReadFile(audit.Name())
				require.NoError(t, err)
				event := fmt.Sprintf("event=speed_billing_delivery_unknown request_id=%q", id)
				want := 0
				if tc.unknown {
					want = 1
				}
				assert.Equal(t, want, strings.Count(string(logs), event), "only unknown delivery has one frozen-ID review record")
			}
			if tc.success {
				assert.Equal(t, http.StatusOK, rec.Code)
				assert.NotContains(t, rec.Body.String(), `"error"`)
				if tc.stream {
					assert.Contains(t, rec.Body.String(), "[DONE]")
				} else {
					assert.Contains(t, rec.Body.String(), `"ok"`)
				}
			} else if tc.failFinalWrite {
				assert.Contains(t, rec.Body.String(), "some output")
				assert.NotContains(t, rec.Body.String(), "[DONE]")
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
			cfg := common.SpeedBillingConfigSnapshot()
			require.Eventually(t, func() bool {
				pending, pendingErr := common.RDB.XPending(ctx, stream, cfg.Group).Result()
				return pendingErr == nil && pending != nil && pending.Count == 0
			}, 5*time.Second, 10*time.Millisecond, "consumer must acknowledge the final event")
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

// Probe the same local SSE body through the native decoder and price policy.
// The full controller request still verifies real Redis and PG.
func assertFeeEligibleUnpricedFileSearchRejection(t *testing.T, body, modelName, mapping string) {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx, err := common.PinRequestBillingMode(c.Request.Context(), common.RequestBillingModeSnapshot{Mode: common.BillingModeSpeedFirst})
	require.NoError(t, err)
	c.Request = c.Request.WithContext(ctx)
	info := &relaycommon.RelayInfo{
		IsStream: true, DisablePing: true, StartTime: time.Now(), OriginModelName: modelName,
		RelayFormat: types.RelayFormatOpenAIResponses, RelayMode: relayconstant.RelayModeResponses,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeXai, UpstreamModelName: modelName},
	}
	info.PriceData.GroupRatioInfo.GroupRatio = 1
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}
	usage, apiErr := openai.OaiResponsesStreamHandler(c, info, resp)
	require.NotNil(t, apiErr)
	require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
	require.NotNil(t, info.ResponsesUsageInfo)
	observed := info.ResponsesUsageInfo.BuiltInTools[relaydto.BuildInToolFileSearch]
	require.NotNil(t, observed)
	require.Equal(t, 1, observed.CallCount)
	require.True(t, info.HasObservedToolCalls())
	require.Zero(t, operation_setting.GetToolPriceForModel(relaydto.BuildInToolFileSearch, modelName))
	require.NotNil(t, service.InterruptedBillingUsage(info, usage))
	require.True(t, info.SpeedBillingToolFeesOnly)
	require.False(t, service.HasPayableInterruptedToolFees(c, info))

	require.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
	service.ResetStatusCode(apiErr, mapping)
	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	// Create an unflagged copy: the native stream error already skips retries.
	// With this exact provider error and mapped status, only fee normalization
	// can turn that flag on, proving selected xAI violation eligibility.
	policyErr := types.WithOpenAIError(apiErr.ToOpenAIError(), apiErr.StatusCode)
	require.False(t, types.IsSkipRetryError(policyErr))
	require.True(t, types.IsSkipRetryError(service.NormalizeViolationFeeError(policyErr, constant.ChannelTypeXai)))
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
