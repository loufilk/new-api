package relay_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"weak"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	walletmodule "github.com/QuantumNous/new-api/modules/chuanapi/wallet"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/QuantumNous/new-api/pkg/walletport"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type earlyReleaseWatchWriter struct {
	*httptest.ResponseRecorder
	mu     sync.Mutex
	marker string
	seen   chan struct{}
	once   sync.Once
}

func (w *earlyReleaseWatchWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.ResponseRecorder.Write(p)
	hit := w.marker != "" && strings.Contains(w.ResponseRecorder.Body.String(), w.marker)
	w.mu.Unlock()
	if hit {
		w.once.Do(func() { close(w.seen) })
	}
	return n, err
}

func (w *earlyReleaseWatchWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func TestClientBodyEarlyReleaseCollectsMidStreamPostgres(t *testing.T) {
	const testModel = "early-release-pg-model"
	db, _ := convertedStreamAccountingDB(t, common.DatabaseTypePostgreSQL, "TEST_FIXED_POSTGRES_DSN", "TEST_FIXED_POSTGRES_LOG_DSN")

	oldRedis, oldMemory, oldBatch := common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled
	oldConsume, oldErrorLog := common.LogConsumeEnabled, constant.ErrorLogEnabled
	oldCount, oldTimeout, oldRetry := constant.CountToken, constant.StreamingTimeout, common.RetryTimes
	oldMode := gin.Mode()
	common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled = false, false, false
	common.LogConsumeEnabled, constant.ErrorLogEnabled = true, false
	constant.CountToken, constant.StreamingTimeout, common.RetryTimes = true, 30, 2
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() {
		common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled = oldRedis, oldMemory, oldBatch
		common.LogConsumeEnabled, constant.ErrorLogEnabled = oldConsume, oldErrorLog
		constant.CountToken, constant.StreamingTimeout, common.RetryTimes = oldCount, oldTimeout, oldRetry
		gin.SetMode(oldMode)
	})

	quotaSettings := operation_setting.GetQuotaSetting()
	prevQuota := *quotaSettings
	quotaSettings.TrustQuotaUSD = 0
	t.Cleanup(func() { *quotaSettings = prevQuota })

	modelRatios, completionRatios := ratio_setting.ModelRatio2JSONString(), ratio_setting.CompletionRatio2JSONString()
	groupRatios, err := common.Marshal(ratio_setting.GetGroupRatioCopy())
	require.NoError(t, err)
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"`+testModel+`":1}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"`+testModel+`":1}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(modelRatios))
		require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(completionRatios))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(string(groupRatios)))
	})

	policy, policyErr := walletport.Default()
	if errors.Is(policyErr, walletport.ErrNotConfigured) {
		require.NoError(t, walletmodule.RegisterRuntime())
	} else {
		require.NoError(t, policyErr)
		require.IsType(t, walletmodule.Policy{}, policy)
	}
	factories := moneyport.NewFactoryRegistry()
	require.NoError(t, service.RegisterHostFundingFactories(factories))
	require.NoError(t, walletmodule.RegisterFundingFactory(factories))
	if err := service.ConfigureFundingFactoryRegistry(factories); err != nil {
		require.EqualError(t, err, "service: funding factory registry already configured")
	}
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
	service.InitHttpClient()

	filler := strings.Repeat("hello world ", 130000)
	openaiStream := func(w http.ResponseWriter, flush func(), release <-chan struct{}, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"`+testModel+`","choices":[{"index":0,"delta":{"role":"assistant","content":"Hello"}}]}`+"\n\n")
		flush()
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"`+testModel+`","choices":[{"index":0,"delta":{"content":" world"}}]}`+"\n\n")
		flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl-1","object":"chat.completion.chunk","created":1,"model":"`+testModel+`","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`+"\n\ndata: [DONE]\n\n")
		flush()
	}
	claudeStream := func(w http.ResponseWriter, flush func(), release <-chan struct{}, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\""+testModel+"\",\"content\":[],\"stop_reason\":null,\"usage\":{\"input_tokens\":10,\"output_tokens\":1}}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello\"}}\n\n")
		flush()
		_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\" world\"}}\n\n")
		flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		_, _ = io.WriteString(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":5}}\n\n")
		_, _ = io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		flush()
	}
	responsesStream := func(w http.ResponseWriter, flush func(), release <-chan struct{}, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"type":"response.created","response":{"id":"resp_1","model":"`+testModel+`","status":"in_progress"}}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"type":"response.output_text.delta","delta":"Hello"}`+"\n\n")
		flush()
		_, _ = io.WriteString(w, `data: {"type":"response.output_text.delta","delta":" world"}`+"\n\n")
		flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, `data: {"type":"response.completed","response":{"id":"resp_1","model":"`+testModel+`","status":"completed","usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`+"\n\n")
		flush()
	}

	chatBody := `{"model":"` + testModel + `","stream":true,"stream_options":{"include_usage":true},` +
		`"messages":[{"role":"system","content":"sys"},{"role":"user","content":"` + filler + `"}],` +
		`"max_tokens":64,"temperature":0.5,"top_p":0.9,"n":1,"stop":["END","STOP"],` +
		`"user":"user-abc","reasoning_effort":"low","service_tier":"default","prompt_cache_key":"cache-key-1",` +
		`"safety_identifier":"safe-1","metadata":{"k":"v"},"seed":7,"parallel_tool_calls":true,"store":false,` +
		`"response_format":{"type":"json_schema","json_schema":{"name":"x","schema":{"type":"object","properties":{"a":{"type":"string"}}}}},` +
		`"tools":[{"type":"function","function":{"name":"get_weather","description":"d","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}}],` +
		`"tool_choice":{"type":"function","function":{"name":"get_weather"}},"logit_bias":{"50256":-100},"modalities":["text"],` +
		`"web_search_options":{"search_context_size":"low","user_location":{"type":"approximate"}},"verbosity":"low"}`

	claudeBody := `{"model":"` + testModel + `","stream":true,"max_tokens":4096,` +
		`"system":[{"type":"text","text":"sys","cache_control":{"type":"ephemeral"}}],` +
		`"messages":[{"role":"user","content":[{"type":"text","text":"` + filler + `"}]}],` +
		`"metadata":{"user_id":"user-abc"},"stop_sequences":["END"],` +
		`"tools":[{"name":"get_weather","description":"d","input_schema":{"type":"object","properties":{"city":{"type":"string"}}}}],` +
		`"tool_choice":{"type":"auto"},"thinking":{"type":"enabled","budget_tokens":1024},"service_tier":"auto",` +
		`"output_config":{"effort":"low"},"context_management":{"edits":[]},"mcp_servers":[]}`

	responsesBody := `{"model":"` + testModel + `","stream":true,` +
		`"input":[{"role":"user","content":[{"type":"input_text","text":"` + filler + `"}]}],` +
		`"instructions":"sys","max_output_tokens":64,"metadata":{"k":"v"},"reasoning":{"effort":"low","summary":"auto"},` +
		`"text":{"format":{"type":"text"},"verbosity":"low"},` +
		`"tools":[{"type":"function","name":"get_weather","parameters":{"type":"object"}}],` +
		`"tool_choice":"auto","user":"user-abc","prompt_cache_key":"cache-key-1","safety_identifier":"safe-1",` +
		`"service_tier":"default","store":false,"include":["reasoning.encrypted_content"],"truncation":"auto",` +
		`"parallel_tool_calls":true}`

	cases := []struct {
		name        string
		format      types.RelayFormat
		path        string
		channelType int
		passThrough bool
		body        string
		stream      func(w http.ResponseWriter, flush func(), release <-chan struct{}, r *http.Request)
	}{
		{"chat_converted", types.RelayFormatOpenAI, "/v1/chat/completions", constant.ChannelTypeOpenAI, false, chatBody, openaiStream},
		{"chat_passthrough", types.RelayFormatOpenAI, "/v1/chat/completions", constant.ChannelTypeOpenAI, true, chatBody, openaiStream},
		{"responses", types.RelayFormatOpenAIResponses, "/v1/responses", constant.ChannelTypeOpenAI, false, responsesBody, responsesStream},
		{"claude_native", types.RelayFormatClaude, "/v1/messages", constant.ChannelTypeAnthropic, false, claudeBody, claudeStream},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const paid = 50000000
			admission := common.GetRelayAdmissionConfig()
			prevAdmission := admission
			admission.ClientBodyEarlyRelease = true
			common.SetRelayAdmissionConfig(admission)
			defer common.SetRelayAdmissionConfig(prevAdmission)

			settings := model_setting.GetGlobalSettings()
			prevSettings := *settings
			settings.PassThroughRequestEnabled = tc.passThrough
			defer func() { *settings = prevSettings }()

			identity := strings.ReplaceAll(uuid.NewString(), "-", "")
			user := model.User{Username: "er_" + identity, AffCode: identity, Quota: paid, QuotaPaid: paid, Status: common.UserStatusEnabled, Group: "default"}
			require.NoError(t, db.Create(&user).Error)
			token := model.Token{UserId: user.Id, Key: "test-er-" + identity, RemainQuota: paid, Status: common.TokenStatusEnabled}
			require.NoError(t, db.Create(&token).Error)

			recorder := &earlyReleaseWatchWriter{ResponseRecorder: httptest.NewRecorder(), marker: " world", seen: make(chan struct{})}
			c, _ := gin.CreateTestContext(recorder)

			var bodyWeak atomic.Pointer[weak.Pointer[byte]]
			release := make(chan struct{})
			var releaseOnce sync.Once
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.ReadAll(r.Body)
				if raw, ok := c.Get(common.KeyBodyStorage); ok && raw != nil {
					if b, err := raw.(common.BodyStorage).Bytes(); err == nil && len(b) > 0 {
						wp := weak.Make(&b[0])
						bodyWeak.Store(&wp)
					}
				}
				flusher, _ := w.(http.Flusher)
				tc.stream(w, func() {
					if flusher != nil {
						flusher.Flush()
					}
				}, release, r)
			}))
			defer upstream.Close()
			defer releaseOnce.Do(func() { close(release) })

			channel := model.Channel{
				Name: "er-" + identity, Type: tc.channelType, Status: common.ChannelStatusEnabled,
				Key: "test-only", BaseURL: common.GetPointer(upstream.URL), Models: testModel,
				Group: "default", AutoBan: common.GetPointer(0),
			}
			require.NoError(t, db.Create(&channel).Error)
			require.NoError(t, channel.AddAbilities(db))
			defer func() {
				require.NoError(t, db.Where("channel_id = ?", channel.Id).Delete(&model.Ability{}).Error)
				require.NoError(t, db.Delete(&model.Channel{}, channel.Id).Error)
			}()

			c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			for key, value := range map[constant.ContextKey]any{
				constant.ContextKeyUserId:      user.Id,
				constant.ContextKeyUserQuota:   paid,
				constant.ContextKeyUserGroup:   "default",
				constant.ContextKeyTokenGroup:  "default",
				constant.ContextKeyUsingGroup:  "default",
				constant.ContextKeyTokenId:     token.Id,
				constant.ContextKeyTokenKey:    token.Key,
				constant.ContextKeyUserSetting: dto.UserSetting{BillingPreference: "wallet_only"},
			} {
				common.SetContextKey(c, key, value)
			}
			c.Set(common.RequestIdKey, identity)
			c.Set("username", user.Username)
			c.Set("token_quota", paid)
			require.Nil(t, middleware.SetupContextForSelectedChannel(c, &channel, testModel))

			baselineMem := common.GetDiskCacheStats().CurrentMemoryUsageBytes
			done := make(chan struct{})
			go func() {
				defer close(done)
				controller.Relay(c, tc.format)
			}()

			<-recorder.seen
			assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyClientBodyReleased))
			raw, ok := c.Get(common.KeyBodyStorage)
			require.True(t, ok && raw != nil)
			_, bytesErr := raw.(common.BodyStorage).Bytes()
			assert.ErrorIs(t, bytesErr, common.ErrStorageClosed)
			assert.Equal(t, baselineMem, common.GetDiskCacheStats().CurrentMemoryUsageBytes)

			wp := bodyWeak.Load()
			require.NotNil(t, wp)
			for range 10 {
				runtime.GC()
				if wp.Value() == nil {
					break
				}
			}
			assert.Nil(t, wp.Value(), "stored client body backing array should be collected mid-stream")

			releaseOnce.Do(func() { close(release) })
			<-done
			common.CleanupBodyStorage(c)
		})
	}
}
