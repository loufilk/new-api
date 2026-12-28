package helper_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/privacy"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/deepseek"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	"github.com/QuantumNous/new-api/relay/channel/vertex"
	"github.com/QuantumNous/new-api/relay/channel/volcengine"
	"github.com/QuantumNous/new-api/relay/channel/xai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestProviderDiagnosticMappedModelAfterNormalization(t *testing.T) {
	global := model_setting.GetGlobalSettings()
	claude := model_setting.GetClaudeSettings()
	oldPassThrough, oldAdapter := global.PassThroughRequestEnabled, claude.ThinkingAdapterEnabled
	t.Cleanup(func() {
		global.PassThroughRequestEnabled = oldPassThrough
		claude.ThinkingAdapterEnabled = oldAdapter
	})
	claude.ThinkingAdapterEnabled = true
	for _, tc := range []struct {
		name, requested, mapped, wire, visible string
		passThrough                            bool
	}{
		{name: "legacy suffix", requested: "public-model", mapped: "claude-3-7-sonnet-thinking", wire: "claude-3-7-sonnet", visible: "***"},
		{name: "explicit modifier", requested: "public-model", mapped: "claude-sonnet-4-5@effort:high", wire: "claude-sonnet-4-5", visible: "***"},
		{name: "requested model contains wire model", requested: "claude-3-7-sonnet-custom", mapped: "claude-3-7-sonnet-thinking", wire: "claude-3-7-sonnet", visible: "***"},
		{name: "requested model is wire model", requested: "claude-3-7-sonnet", mapped: "claude-3-7-sonnet-thinking", wire: "claude-3-7-sonnet", visible: "claude-3-7-sonnet"},
		{name: "pass through", requested: "public-model", mapped: "claude-3-7-sonnet-thinking", wire: "claude-3-7-sonnet-thinking", visible: "***", passThrough: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			global.PassThroughRequestEnabled = tc.passThrough
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			c.Set(common.RequestIdKey, "mapped-01")
			common.SetContextKey(c, constant.ContextKeyOriginalModel, tc.requested)
			mapping, err := common.Marshal(map[string]string{tc.requested: tc.mapped})
			require.NoError(t, err)
			common.SetContextKey(c, constant.ContextKeyChannelModelMapping, string(mapping))
			request := &dto.ClaudeRequest{Model: tc.requested}
			info := &relaycommon.RelayInfo{OriginModelName: tc.requested, Request: request, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: tc.requested}}
			require.NoError(t, helper.ModelMappedHelper(c, info, request))
			require.NoError(t, helper.ApplyReasoningModelSuffix(c, info, request))
			assert.Equal(t, tc.wire, request.Model)
			message := "model: " + tc.wire + "; requested: " + tc.requested
			e := types.WithProviderClaudeError(types.ClaudeError{Type: "not_found_error", Message: message}, http.StatusNotFound)
			want := "model: " + tc.visible + "; requested: " + tc.requested + " (request id: mapped-01)"
			assert.Equal(t, want, privacy.ClientClaudeError(c, e).Message)
			assert.Equal(t, want, privacy.ClientOpenAIError(c, e).Message)
			assert.Contains(t, e.Error(), message)
			assert.Equal(t, http.StatusNotFound, e.StatusCode)

			common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
			frame, err := common.Marshal(gin.H{"type": "error", "error": gin.H{"type": "not_found_error", "message": message}})
			require.NoError(t, err)
			assert.Equal(t, want, gjson.GetBytes(privacy.SanitizeClientPayload(c, frame), "error.message").Str)

			// A reroute rebinds the channel and clears the preceding mapping.
			common.SetContextKey(c, constant.ContextKeyChannelModelMapping, "{}")
			info.InitChannelMeta(c)
			require.NoError(t, helper.ModelMappedHelper(c, info, request))
			require.NoError(t, helper.ApplyReasoningModelSuffix(c, info, request))
			e = types.WithProviderClaudeError(types.ClaudeError{Type: "not_found_error", Message: "model: " + tc.requested}, http.StatusNotFound)
			assert.Equal(t, "model: "+tc.requested+" (request id: mapped-01)", privacy.ClientClaudeError(c, e).Message)
		})
	}
}

func TestProviderDiagnosticAdaptorModelNames(t *testing.T) {
	for _, tc := range []struct {
		name, requested, mapped, wire, label string
		channelType                          int
		adaptor                              channel.Adaptor
		urlModel                             bool
	}{
		{"DeepSeek", "deepseek-v4-pro-site", "deepseek-v4-pro-low", "deepseek-v4-pro", "deepseek", constant.ChannelTypeDeepSeek, &deepseek.Adaptor{}, false},
		{"xAI", "grok-site", "grok-3-mini-high", "grok-3-mini", "grok", constant.ChannelTypeXai, &xai.Adaptor{}, false},
		{"Volcengine", "deepseek-site", "deepseek-chat-thinking", "deepseek-chat", "deepseek", constant.ChannelTypeVolcEngine, &volcengine.Adaptor{}, false},
		{"Azure", "gpt-4", "gpt-4.1", "gpt-41", "gpt", constant.ChannelTypeAzure, &openai.Adaptor{}, true},
		{"Vertex", "claude-site", "claude-sonnet-4-20250514", "claude-sonnet-4@20250514", "claude", constant.ChannelTypeVertexAi, &vertex.Adaptor{}, true},
		{"Azure direct", "gpt-4.1", "", "gpt-41", "gpt", constant.ChannelTypeAzure, &openai.Adaptor{}, true},
		{"Vertex direct", "claude-sonnet-4-20250514", "", "claude-sonnet-4@20250514", "claude", constant.ChannelTypeVertexAi, &vertex.Adaptor{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			c.Set(common.RequestIdKey, "mapped-02")
			common.SetContextKey(c, constant.ContextKeyOriginalModel, tc.requested)
			common.SetContextKey(c, constant.ContextKeyChannelName, tc.label)
			if tc.mapped != "" {
				mapping, err := common.Marshal(map[string]string{tc.requested: tc.mapped})
				require.NoError(t, err)
				common.SetContextKey(c, constant.ContextKeyChannelModelMapping, string(mapping))
			}
			request := &dto.GeneralOpenAIRequest{Model: tc.requested}
			info := &relaycommon.RelayInfo{
				OriginModelName: tc.requested, Request: request,
				RelayMode: relayconstant.RelayModeChatCompletions, RequestURLPath: c.Request.URL.Path,
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType: tc.channelType, ChannelBaseUrl: "https://provider.example",
					UpstreamModelName: tc.requested,
				},
			}
			info.ChannelOtherSettings.VertexKeyType = dto.VertexKeyTypeAPIKey
			require.NoError(t, helper.ModelMappedHelper(c, info, request))
			tc.adaptor.Init(info)
			if tc.urlModel {
				target, err := tc.adaptor.GetRequestURL(info)
				require.NoError(t, err)
				require.Contains(t, target, "/"+tc.wire)
			} else {
				_, err := tc.adaptor.ConvertOpenAIRequest(c, info, request)
				require.NoError(t, err)
				require.Equal(t, tc.wire, request.Model)
			}
			headers := make(http.Header)
			require.NoError(t, tc.adaptor.SetupRequestHeader(c, &headers, info))
			require.Equal(t, tc.wire, common.GetContextKeyString(c, constant.ContextKeyErrorUpstreamModel))
			require.Equal(t, tc.mapped != "", info.IsModelMapped)
			message := "model: " + tc.wire + "; requested: " + tc.requested
			want := "model: ***; requested: " + tc.requested
			if tc.mapped != "" {
				message += "; mapped: " + tc.mapped
				want += "; mapped: ***"
			}
			want += " (request id: mapped-02)"
			e := types.WithProviderClaudeError(types.ClaudeError{Type: "not_found_error", Message: message}, http.StatusNotFound)
			require.Equal(t, want, privacy.ClientOpenAIError(c, e).Message)
			require.Equal(t, want, privacy.ClientClaudeError(c, e).Message)
			require.Equal(t, http.StatusNotFound, e.StatusCode)
			require.Equal(t, message, e.ProviderMessage())
			common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
			frame, err := common.Marshal(gin.H{"type": "error", "error": gin.H{"type": "not_found_error", "message": message}})
			require.NoError(t, err)
			require.Equal(t, want, gjson.GetBytes(privacy.SanitizeClientPayload(c, frame), "error.message").Str)

			common.SetContextKey(c, constant.ContextKeyChannelModelMapping, "{}")
			info.InitChannelMeta(c)
			require.NoError(t, helper.ModelMappedHelper(c, info, request))
			require.Empty(t, common.GetContextKeyString(c, constant.ContextKeyErrorUpstreamModel))
			require.Empty(t, c.GetStringSlice(string(constant.ContextKeyErrorModelVariants)))
		})
	}
}

func responseError(t *testing.T, status int, body string) (*gin.Context, *types.NewAPIError) {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Set(common.RequestIdKey, "local-01")
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://provider.example")
	r := &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
	e := service.RelayErrorHandler(c.Request.Context(), r, false)
	require.NotNil(t, e)
	e.SetMessage(common.MessageWithRequestId(e.Error(), "local-01"))
	return c, e
}

func TestProviderDiagnosticHTTP(t *testing.T) {
	for _, tc := range []struct{ name, body, typ, want string }{
		{"nil", "{\"error\":{\"type\":\"<nil>\",\"message\":\"max_tokens: Field required (request id: raw-11)\"}}", "invalid_request_error", "max_tokens: Field required"},
		{"missing", `{"error":{"message":"temperature is deprecated for this model"}}`, "invalid_request_error", "temperature is deprecated for this model"},
		{"tool", `{"error":{"type":"invalid_request_error","code":null,"message":"Tool 'nope' not found in provided tools"}}`, "invalid_request_error", "Tool 'nope' not found in provided tools"},
		{"metadata", `{"error":{"message":"Invalid signature in thinking block","metadata":{"provider":"private"}}}`, "invalid_request_error", "Invalid signature in thinking block"},
		{"flat", `{"code":"vendor-extra","message":"Input file must be a valid PDF"}`, "invalid_request_error", "Input file must be a valid PDF"},
		{"opaque", `{"error":{"internal":"never-publish"}}`, "invalid_request_error", "invalid request"},
		{"network", `{"error":{"message":"dial tcp 192.0.2.1:443: connect: connection refused"}}`, "invalid_request_error", kitutil.NetworkErrorMessage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, e := responseError(t, 400, tc.body)
			for _, role := range []int{common.RoleCommonUser, common.RoleRootUser} {
				c.Set("role", role)
				v := privacy.ClientClaudeError(c, e)
				require.Equal(t, tc.typ, v.Type)
				require.Equal(t, tc.want+" (request id: local-01)", v.Message)
				chat := privacy.ClientOpenAIError(c, e)
				require.Equal(t, v.Message, chat.Message)
				require.Empty(t, chat.Metadata)
				require.Empty(t, chat.Param)
			}
		})
	}
}

func TestProviderDiagnosticMerchant(t *testing.T) {
	for _, code := range []string{"fixed_merchant_unavailable", "fixed_merchant_circuit_open", "invalid_request", "capability_not_supported", "token_quota_exhausted"} {
		for _, status := range []int{400, 403, 429, 502, 503, 504} {
			body, err := common.Marshal(gin.H{"error": gin.H{"message": "请求未完成。 request_id: abc-99 上游说明：请检查参数", "type": code, "code": code, "param": "internal-only"}})
			require.NoError(t, err)
			c, e := responseError(t, status, string(body))
			chat := privacy.ClientOpenAIError(c, e)
			claude := privacy.ClientClaudeError(c, e)
			if code == "token_quota_exhausted" {
				// A provider's exhausted token is not the caller's balance.
				require.Equal(t, "server_error", chat.Code)
				require.Equal(t, "server_error", chat.Type)
				require.Equal(t, "api_error", claude.Type)
				require.NotContains(t, chat.Message, "上游说明")
				require.Equal(t, chat.Message, claude.Message)
			} else {
				require.Equal(t, code, chat.Code)
				require.Equal(t, code, chat.Type)
				require.Equal(t, code, claude.Type)
				require.Contains(t, chat.Message, "上游说明：请检查参数")
			}
			require.NotContains(t, chat.Message, "abc-99")
			require.Equal(t, status, e.StatusCode)
			require.Equal(t, code, string(e.GetErrorCode()))
			require.Contains(t, e.Error(), "abc-99")
		}
	}
}

func TestProviderDiagnosticMerchantShapes(t *testing.T) {
	const merchant = "fixed_merchant_unavailable"
	for _, tc := range []struct {
		shape, body string
		code        any
		internal    string
	}{
		{"type only", `{"error":{"type":"fixed_merchant_unavailable","message":"商家不可用"}}`, nil, "unknown_error"},
		{"code only", `{"error":{"code":"fixed_merchant_unavailable","message":"商家不可用"}}`, merchant, merchant},
		{"flat", `{"code":"fixed_merchant_unavailable","message":"商家不可用"}`, merchant, "bad_response_status_code"},
		{"outer code", `{"code":"fixed_merchant_unavailable","error":{"message":"商家不可用"}}`, merchant, "unknown_error"},
	} {
		t.Run(tc.shape, func(t *testing.T) {
			c, e := responseError(t, 503, tc.body)
			require.Equal(t, tc.code, privacy.ClientOpenAIError(c, e).Code)
			require.Equal(t, merchant, privacy.ClientClaudeError(c, e).Type)
			require.Equal(t, tc.internal, string(e.GetErrorCode()))
		})
	}
}

func TestProviderDiagnosticPrivacy(t *testing.T) {
	c, e := responseError(t, 400, `{"error":{"type":"tenant-secret","code":"private-code","message":"unrecognized model vendor-model via site-123 credential123 sk-testabcd","metadata":{"trace":"notpublic"}}}`)
	common.SetContextKey(c, constant.ContextKeyChannelKey, "credential123")
	common.SetContextKey(c, constant.ContextKeyChannelName, "site-123")
	common.SetContextKey(c, constant.ContextKeyErrorUpstreamModel, "vendor-model")
	v := privacy.ClientOpenAIError(c, e)
	require.Equal(t, "invalid_request_error", v.Type)
	require.Nil(t, v.Code)
	require.Contains(t, v.Message, "unrecognized model")
	for _, s := range []string{"vendor-model", "site-123", "credential123", "sk-testabcd", "notpublic"} {
		require.NotContains(t, v.Message, s)
	}
	local := types.NewOpenAIError(errors.New("non-provider diagnostic"), types.ErrorCodeDoRequestFailed, 500)
	require.Equal(t, "upstream request failed (request id: local-01)", privacy.ClientClaudeError(c, local).Message)
	for _, s := range []string{`{"error":{"message":"Authorization: Bearer should-not-be-public"}}`, "not json with hidden detail", `{"error":{"message":"provider: internal-server credentials"}}`, `{"error":{"message":"<html>private page</html>"}}`} {
		c, e := responseError(t, 502, s)
		require.Equal(t, "upstream request failed (request id: local-01)", privacy.ClientClaudeError(c, e).Message)
	}
}

func TestProviderDiagnosticSSE(t *testing.T) {
	for _, format := range []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses, types.RelayFormatGemini} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		c.Set(common.RequestIdKey, "local-02")
		helper.SetEventStreamHeaders(c)
		require.NoError(t, helper.PingData(c))
		e := types.WithProviderClaudeError(types.ClaudeError{Type: "invalid_request_error", Message: "Invalid signature in thinking block (request id: upstream-123)"}, 400)
		require.NoError(t, helper.RelayErrorData(c, format, e))
		wire := w.Body.String()
		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, wire, "Invalid signature in thinking block")
		require.Equal(t, 1, strings.Count(wire, "local-02"))
		require.NotContains(t, wire, "upstream-123")
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
	frame := []byte(`{"type":"response.failed","response":{"error":{"code":"fixed_merchant_circuit_open","message":"暂不可用","metadata":{"provider":"hidden"}}}}`)
	raw := privacy.SanitizeClientPayload(c, frame)
	require.Equal(t, "暂不可用", gjson.GetBytes(raw, "response.error.message").Str)
	require.Equal(t, "fixed_merchant_circuit_open", gjson.GetBytes(raw, "response.error.code").Str)
	require.NotContains(t, string(raw), "hidden")
}
