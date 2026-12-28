package privacy

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNativeGatewayErrorRestoresClientContract(t *testing.T) {
	c := newPrivacyTestContext(common.RoleCommonUser, "public-model")
	c.Set(common.RequestIdKey, "native-error-1")
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://private-upstream.example.net/v1")
	common.SetContextKey(c, constant.ContextKeyChannelKey, "auth-fixture-123")
	message := "model is not available at https://private-upstream.example.net/v1?key=fixture-query (key auth-fixture-123)"
	err := types.NewErrorWithStatusCode(errors.New(common.MessageWithRequestId(message, "native-error-1")), types.ErrorCodeModelNotFound, http.StatusNotFound)
	oa := ClientOpenAIError(c, err)
	require.Equal(t, "new_api_error", oa.Type)
	require.Equal(t, types.ErrorCodeModelNotFound, oa.Code)
	require.Contains(t, oa.Message, "model is not available")
	require.NotContains(t, oa.Message, "private-upstream")
	require.NotContains(t, oa.Message, "fixture-query")
	require.NotContains(t, oa.Message, "auth-fixture-123")
	require.Equal(t, 1, strings.Count(oa.Message, "request id: native-error-1"))
	claude := ClientClaudeError(c, err)
	require.Equal(t, "new_api_error", claude.Type)
	require.Equal(t, oa.Message, claude.Message)
}

func TestNativeGatewayErrorDoesNotExposeProviderOrInternalDetails(t *testing.T) {
	c := newPrivacyTestContext(common.RoleCommonUser, "public-model")
	provider := types.WithOpenAIError(types.OpenAIError{
		Type: "new_api_error", Code: "model_not_found", Message: "provider diagnostic",
		Metadata: []byte(`{"secret":"fixture-only"}`),
	}, http.StatusBadRequest)
	oa := ClientOpenAIError(c, provider)
	require.Equal(t, "invalid request", oa.Message)
	require.Empty(t, oa.Metadata)
	internal := types.NewErrorWithStatusCode(errors.New("internal query fixture"), types.ErrorCodeQueryDataError, http.StatusInternalServerError)
	require.Equal(t, string(types.ErrorCodeQueryDataError), ClientOpenAIError(c, internal).Code)
	require.Equal(t, "upstream request failed", ClientOpenAIError(c, internal).Message)
	for _, tc := range []struct {
		code   types.ErrorCode
		status int
	}{
		{types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge},
		{types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden},
	} {
		err := types.NewErrorWithStatusCode(errors.New("private fixture diagnostic"), tc.code, tc.status)
		got := ClientOpenAIError(c, err)
		require.Equal(t, string(tc.code), got.Code)
		require.NotContains(t, got.Message, "private fixture diagnostic")
	}

	require.Contains(t, string(SanitizeClientPayload(c, []byte(`{"type":"error","message":"provider diagnostic"}`))), "upstream request failed")
}

func TestAccountAdmissionClientCodesSurvivePrivacyProjection(t *testing.T) {
	for _, tc := range []struct {
		code   types.ErrorCode
		status int
	}{
		{"billing_account_admission_limit", http.StatusTooManyRequests},
		{"billing_account_admission_unavailable", http.StatusServiceUnavailable},
	} {
		t.Run(string(tc.code), func(t *testing.T) {
			c := newPrivacyTestContext(common.RoleCommonUser, "public-model")
			c.Set(common.RequestIdKey, "admission-projection")
			err := types.NewErrorWithStatusCode(errors.New("private fixture quota and credential detail"), tc.code, tc.status)
			got := ClientOpenAIError(c, err)
			assert.Equal(t, string(tc.code), got.Code)
			assert.Contains(t, got.Message, "admission-projection")
			assert.NotContains(t, got.Message, "private fixture")
			assert.Empty(t, got.Metadata)
			assert.Empty(t, got.Param)
		})
	}
}

func TestPluginDiagnosticsStayInAdministrativeLogs(t *testing.T) {
	c := newPrivacyTestContext(common.RoleCommonUser, "public-model")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeTaskPlugin)
	common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
	c.Set(common.RequestIdKey, "request-02")
	apiErr := types.WithProviderOpenAIError(types.OpenAIError{Type: "rate_limit_error", Message: "capacity detail for operator"}, http.StatusTooManyRequests)
	assert.Equal(t, "rate_limit_error", ClientOpenAIError(c, apiErr).Type)
	for _, v := range []any{ClientOpenAIError(c, apiErr), ClientClaudeError(c, apiErr), ClientGeminiError(c, apiErr), string(SanitizeClientPayload(c, []byte(`{"type":"error","error":{"type":"rate_limit_error","message":"capacity detail for operator"}}`)))} {
		b, err := common.Marshal(v)
		require.NoError(t, err)
		assert.NotContains(t, string(b), "capacity detail for operator")
	}
	assert.Equal(t, "capacity detail for operator", apiErr.ProviderMessage())
}

func TestValidationDetailRemovesUpstreamIdentifiersInLiveErrors(t *testing.T) {
	c := newPrivacyTestContext(common.RoleCommonUser, "public-model")
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	c.Set(common.RequestIdKey, "request-03")
	for _, tc := range []struct{ raw, omit, want string }{
		{"tools.3.custom: property 'nullable' at '#/properties/supplier_field' is not supported, because it is not a JSON Schema keyword.", "supplier_field", "tools.3.custom: 'nullable' is not supported"},
		{"unlisted-alias requires adaptive thinking; omit thinking or use thinking.type=adaptive and output_config.effort", "unlisted-alias", "This model requires adaptive thinking."},
	} {
		e := types.WithProviderClaudeError(types.ClaudeError{Type: "invalid_request_error", Message: tc.raw}, http.StatusBadRequest)
		for _, msg := range []string{ClientOpenAIError(c, e).Message, ClientClaudeError(c, e).Message} {
			assert.NotContains(t, msg, tc.omit)
			assert.Contains(t, msg, tc.want)
			assert.Contains(t, msg, "request-03")
		}
	}
}

func TestPrivateOperatorDiagnosticsAreNotRestoredToProviderFrames(t *testing.T) {
	c := newPrivacyTestContext(common.RoleCommonUser, "visible")
	c.Set(common.RequestIdKey, "caller-22")
	common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
	for _, detail := range []string{"provider-private failed", "UPSTREAM_PRIVATE: capacity", "private: diagnostic", "sensitive upstream detail", "confidential provider information for operations", "internal gateway diagnostics: deployment blue", "debug trace: runtime snapshot", "供应商内部诊断：请求链"} {
		raw, err := common.Marshal(map[string]any{"type": "response.failed", "response": map[string]any{"error": map[string]any{"code": "server_error", "message": detail}}})
		require.NoError(t, err)
		safe := string(SanitizeClientPayload(c, raw))
		assert.NotContains(t, safe, detail)
		assert.Contains(t, safe, "server_error")
		apiErr := types.WithProviderOpenAIError(types.OpenAIError{Type: "server_error", Code: "server_error", Message: detail}, http.StatusBadGateway)
		assert.NotContains(t, ClientOpenAIError(c, apiErr).Message, detail)
		assert.NotContains(t, ClientClaudeError(c, apiErr).Message, detail)
		assert.Equal(t, detail, apiErr.ProviderMessage())
	}
}
