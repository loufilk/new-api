package helper_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/privacy"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestA6ProviderDiagnosticHidesLowCreditBalance(t *testing.T) {
	for _, message := range []string{
		"Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits.",
		"Your credit balance is exhausted.",
		"Credit balance depleted. Please purchase credits.",
	} {
		t.Run(message, func(t *testing.T) {
			body, err := common.Marshal(gin.H{"error": gin.H{"type": "invalid_request_error", "message": message}})
			require.NoError(t, err)
			c, e := responseError(t, 400, string(body))
			original := e.Error()
			// An operator funding failure is private on every provider.
			want := "Service temporarily unavailable. Please try again later. (request id: local-01)"
			assert.Equal(t, want, privacy.ClientOpenAIError(c, e).Message)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://api.a6api.vip")
			chat := privacy.ClientOpenAIError(c, e)
			assert.Equal(t, "server_error", chat.Type)
			assert.Equal(t, "server_error", chat.Code)
			assert.Equal(t, want, chat.Message)
			assert.Equal(t, types.ClaudeError{Message: want, Type: "api_error"}, privacy.ClientClaudeError(c, e))
			gemini := privacy.ClientGeminiError(c, e)["error"].(gin.H)
			assert.Equal(t, want, gemini["message"])
			assert.Equal(t, 400, gemini["code"])
			assert.Equal(t, 400, e.StatusCode)
			assert.Equal(t, original, e.Error())

			common.SetContextKey(c, constant.ContextKeyChannelTest, true)
			assert.Contains(t, privacy.ClientClaudeError(c, e).Message, message)
			common.SetContextKey(c, constant.ContextKeyChannelTest, false)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://other.example")
			assert.Equal(t, want, privacy.ClientOpenAIError(c, e).Message)
		})
	}
}

func TestA6ProviderDiagnosticHidesMerchantAndQuotaOnly(t *testing.T) {
	for _, status := range []int{400, 403, 429, 502, 503, 504} {
		for _, raw := range []string{
			`{"error":{"type":"fixed_merchant_unavailable","message":"try another route"}}`,
			`{"error":{"type":"invalid_request_error","code":"fixed_merchant_circuit_open","message":"try another route"}}`,
			`{"error":{"message":"当前凭证的可用额度已用完，请补充可用额度"}}`,
			`{"code":"token_quota_exhausted","message":"your limit"}`,
			`{"code":"fixed_merchant_unavailable","error":{"message":"vendor offline"}}`,
			`{"error":{"code":"insufficient_quota","message":"requires funds"}}`,
			`{"error":{"type":"upstream_error","message":"上游供应商不可用"}}`,
		} {
			c, e := responseError(t, status, raw)
			before, code := e.Error(), e.GetErrorCode()
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://API.A6API.VIP.:443/v1")
			chat := privacy.ClientOpenAIError(c, e)
			require.Equal(t, "server_error", chat.Code, raw)
			require.Equal(t, "server_error", chat.Type)
			require.Equal(t, "Service temporarily unavailable. Please try again later. (request id: local-01)", chat.Message)
			require.Equal(t, types.ClaudeError{Message: chat.Message, Type: "api_error"}, privacy.ClientClaudeError(c, e))
			gemini := privacy.ClientGeminiError(c, e)["error"].(gin.H)
			require.Equal(t, chat.Message, gemini["message"])
			require.Equal(t, status, gemini["code"])
			require.Equal(t, before, e.Error())
			require.Equal(t, code, e.GetErrorCode())
			require.Equal(t, status, e.StatusCode)
		}
	}
}

func TestA6ProviderDiagnosticFundingTakesPrecedence(t *testing.T) {
	const want = "Service temporarily unavailable. Please try again later. (request id: local-01)"
	for _, tc := range []struct{ code, message string }{
		{"capability_not_supported", "Your credit balance is too low to access the Anthropic API."},
		{"capability_not_supported", "当前模型或商家不支持请求中的能力。上游说明：商家余额不足"},
		{"capability_not_supported", `上游说明：{"msg":"Credit balance depleted."}`},
		{"insufficient_quota", "The requested capability is unavailable"},
		{"token_quota_exhausted", "The requested capability is unavailable"},
	} {
		body, err := common.Marshal(gin.H{"error": gin.H{"type": "capability_not_supported", "code": tc.code, "message": tc.message}})
		require.NoError(t, err)
		c, e := responseError(t, 429, string(body))
		before := e.Error()
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://api.a6api.vip")
		got := privacy.ClientOpenAIError(c, e)
		require.Equal(t, "server_error", got.Code)
		require.Equal(t, "server_error", got.Type)
		require.Equal(t, want, got.Message)
		require.Equal(t, 429, e.StatusCode)
		require.Equal(t, before, e.Error())
		require.Equal(t, types.ClaudeError{Type: "api_error", Message: want}, privacy.ClientClaudeError(c, e))
		common.SetContextKey(c, constant.ContextKeyChannelTest, true)
		require.Contains(t, privacy.ClientOpenAIError(c, e).Message, tc.message)
	}
}

func TestA6ProviderDiagnosticPreservesActionableCause(t *testing.T) {
	for _, tc := range []struct{ code, msg, detail string }{
		{"invalid_request", "请求参数有误。 request_id: xyz 上游说明：Input file must be a valid PDF", "Input file must be a valid PDF"},
		{"capability_not_supported", "当前模型或商家不支持请求中的能力。请切换固定商家。 上游说明：Parameter 'temperature' is not supported", "Parameter 'temperature' is not supported"},
		{"invalid_request", `上游说明：{"msg":"Parse message failed: unsupported content type","request_id":"upstream"}`, "Parse message failed: unsupported content type"},
		{"invalid_request", `上游说明：{"msg":"unsupported content type at index 1: input_audio","requestId":"upstream","displayMsg":{"en":"Invalid …`, "unsupported content type at index 1: input_audio"},
		{"invalid_request", "上游说明：InferHub.100.400: The request param is invalid", "The request param is invalid"},
		{"invalid_request", "max_tokens: Field required", "max_tokens: Field required"},
		{"billing_error", "上游说明：Parameter 'temperature' is not supported", "Parameter 'temperature' is not supported"},
		{"invalid_request_error", "Invalid signature in thinking block", "Invalid signature in thinking block"},
		{"invalid_request_error", "Input field 'credit_balance' must be a number", "Input field 'credit_balance' must be a number"},
		{"fixed_merchant_unavailable", "商家不可用。上游说明：Tool 'nope' not found in provided tools", "Tool 'nope' not found in provided tools"},
		{"context_length_exceeded", "maximum context length exceeded", "maximum context length exceeded"},
	} {
		b, err := common.Marshal(gin.H{"error": gin.H{"type": tc.code, "code": tc.code, "message": tc.msg}})
		require.NoError(t, err)
		c, e := responseError(t, 400, string(b))
		common.SetContextKey(c, constant.ContextKeyUpstreamRequestOrigin, "https://api.a6api.com")
		for _, msg := range []string{privacy.ClientOpenAIError(c, e).Message, privacy.ClientClaudeError(c, e).Message} {
			require.Equal(t, tc.detail+" (request id: local-01)", msg)
		}
	}
}

func TestA6ProviderDiagnosticScopeAndChannelSwitch(t *testing.T) {
	c, e := responseError(t, 503, `{"error":{"type":"fixed_merchant_unavailable","code":"fixed_merchant_unavailable","message":"指定商家暂不可用"}}`)
	common.SetContextKey(c, constant.ContextKeyChannelName, "A6")
	for _, url := range []string{"https://nota6api.vip", "https://a6api.com.example.net", "https://example.net/a6api.cc", "https://a6api.vip@other.test"} {
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, url)
		require.Equal(t, "fixed_merchant_unavailable", privacy.ClientOpenAIError(c, e).Code)
	}
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "a6api.cc")
	require.Equal(t, "server_error", privacy.ClientOpenAIError(c, e).Code)
	common.SetContextKey(c, constant.ContextKeyChannelTest, true)
	require.Contains(t, privacy.ClientClaudeError(c, e).Message, "指定商家")
	common.SetContextKey(c, constant.ContextKeyChannelTest, false)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://other.example")
	require.Contains(t, privacy.ClientOpenAIError(c, e).Message, "指定商家")
}

func TestA6ProviderActualOriginPrecedesChannelDefault(t *testing.T) {
	const a6 = "https://api.a6api.vip"
	const other = "https://other.example"
	const merchant = "fixed_merchant_unavailable"
	const frame = `{"type":"error","error":{"type":"fixed_merchant_unavailable","code":"fixed_merchant_unavailable","message":"try another route"}}`
	c, e := responseError(t, 503, frame)
	common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
	for _, tc := range []struct{ base, origin, want string }{
		{a6, other, merchant},
		{other, a6, "server_error"},
		{a6, "", "server_error"},
		{other, "", merchant},
	} {
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, tc.base)
		common.SetContextKey(c, constant.ContextKeyUpstreamRequestOrigin, tc.origin)
		chat := privacy.ClientOpenAIError(c, e)
		wire := privacy.SanitizeClientPayload(c, []byte(frame))
		require.Equal(t, tc.want, chat.Code, tc)
		require.Equal(t, tc.want, gjson.GetBytes(wire, "error.code").Str, tc)
		require.Equal(t, chat.Message, gjson.GetBytes(wire, "error.message").Str, tc)
		require.Equal(t, merchant, string(e.GetErrorCode()))
		require.Equal(t, 503, e.StatusCode)
	}
}

func TestA6ProviderOuterClassificationDoesNotChangeNestedCode(t *testing.T) {
	const nested = "capability_not_supported"
	const message = "The requested capability is unavailable"
	const want = "Service temporarily unavailable. Please try again later. (request id: local-01)"
	for _, outer := range []string{"insufficient_quota", "token_quota_exhausted"} {
		frame, err := common.Marshal(gin.H{
			"type": "error", "sequence_number": 12, "code": outer,
			"error": gin.H{"type": nested, "code": nested, "message": message},
		})
		require.NoError(t, err)
		c, e := responseError(t, 429, string(frame))
		// Wrapping the failure must not promote its classification to a retry
		// code, a display hint, or a serialized public field.
		e = types.NewError(e, types.ErrorCodeBadResponseStatusCode)
		require.Equal(t, outer, e.ProviderOuterCode())
		require.Empty(t, e.ProviderCodeHint())
		require.Equal(t, nested, string(e.GetErrorCode()))
		require.False(t, types.IsSkipRetryError(e))
		encoded, err := common.Marshal(e)
		require.NoError(t, err)
		require.NotContains(t, string(encoded), outer)
		require.Equal(t, "server_error", privacy.ClientOpenAIError(c, e).Code)
		require.Equal(t, "api_error", privacy.ClientClaudeError(c, e).Type)
		require.Equal(t, want, privacy.ClientClaudeError(c, e).Message)

		common.SetContextKey(c, constant.ContextKeyUpstreamRequestOrigin, "https://api.a6api.vip")
		common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
		chat := privacy.ClientOpenAIError(c, e)
		require.Equal(t, "server_error", chat.Code)
		require.Equal(t, want, chat.Message)
		require.Equal(t, want, privacy.ClientClaudeError(c, e).Message)
		wire := privacy.SanitizeClientPayload(c, frame)
		require.Equal(t, want, gjson.GetBytes(wire, "error.message").Str)
		require.Equal(t, "server_error", gjson.GetBytes(wire, "error.code").Str)
		require.NotContains(t, string(wire), outer)
		require.Equal(t, int64(12), gjson.GetBytes(wire, "sequence_number").Int())
		require.Equal(t, 429, e.StatusCode)
		require.Equal(t, nested, string(e.GetErrorCode()))
		require.Equal(t, message, e.ProviderMessage())
	}
}

func TestA6ProviderDiagnosticSSE(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://api.a6api.vip")
	common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
	c.Set(common.RequestIdKey, "edge-1")
	for _, frame := range []string{
		`{"type":"error","code":"fixed_merchant_unavailable","message":"internal vendor error"}`,
		`{"type":"response.failed","sequence_number":18,"response":{"error":{"type":"fixed_merchant_circuit_open","message":"x"}}}`,
		`{"type":"error","error":{"type":"token_quota_exhausted","message":"internal"}}`,
		`{"type":"response.failed","sequence_number":20,"response":{"error":{"type":"capability_not_supported","message":"Credit balance depleted."}}}`,
		`{"type":"error","code":"capability_not_supported","message":"余额不足"}`,
		`{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."}}`,
		`{"type":"response.failed","sequence_number":19,"response":{"error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}}`,
	} {
		s := string(privacy.SanitizeClientPayload(c, []byte(frame)))
		require.NotContains(t, s, "merchant")
		require.NotContains(t, s, "quota")
		require.NotContains(t, s, "internal")
		require.NotContains(t, s, "credit")
		require.Contains(t, s, "Service temporarily unavailable")
		require.Equal(t, gjson.Get(frame, "type").Str, gjson.Get(s, "type").Str)
		require.Equal(t, gjson.Get(frame, "sequence_number").Raw, gjson.Get(s, "sequence_number").Raw)
		require.Equal(t, 1, strings.Count(s, "edge-1"))
	}
	for _, format := range []types.RelayFormat{types.RelayFormatOpenAI, types.RelayFormatClaude, types.RelayFormatOpenAIResponses, types.RelayFormatGemini} {
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		common.SetContextKey(ctx, constant.ContextKeyChannelBaseUrl, "https://api.a6api.vip")
		ctx.Request = httptest.NewRequest("POST", "/v1/messages", nil)
		helper.SetEventStreamHeaders(ctx)
		require.NoError(t, helper.RelayErrorData(ctx, format, types.WithProviderClaudeError(types.ClaudeError{Type: "fixed_merchant_circuit_open", Message: "商家熔断"}, 503)))
		require.NotContains(t, w.Body.String(), "merchant")
		require.Contains(t, w.Body.String(), "Service temporarily unavailable")
	}
}
