package privacy

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFailureKindsAndProviderFundingPrivacy(t *testing.T) {
	for _, tc := range []struct {
		source, code  string
		status        int
		message, want string
	}{
		{"local", "insufficient_user_quota", 403, "", "balance"},
		{"local", "pre_consume_token_quota_failed", 403, "", "key_quota"},
		{"local", "invalid_token", 401, "", "key"},
		{"local", "ip_not_allowed", 403, "", "key_restricted"},
		{"local", "model_not_found", 404, "", "model"},
		{"upstream", "rate_limit_error", 429, "", "rate_limit"},
		{"upstream", "invalid_request_error", 400, "prompt is too long", "context"},
		{"upstream", "content_filter", 400, "", "content"},
		{"upstream", "invalid_request_error", 400, "thinking.signature: Field required", "request"},
		{"upstream", "insufficient_user_quota", 403, "用户额度不足", "upstream"},
		{"upstream", "invalid_api_key", 401, "", "upstream"},
		{"transport", "do_request_failed", 504, "", "timeout"},
		{"client", "client_gone", 499, "", "canceled"},
		{"local", "", 0, "", "other"},
	} {
		assert.Equal(t, tc.want, ClassifyFailure(tc.source, tc.code, tc.status, tc.message).Kind)
	}
	c := newPrivacyTestContext(common.RoleCommonUser, "example")
	common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
	const detail = "用户额度不足，剩余额度 $123.45，预扣费 $234.56 sk-private"
	e := types.WithProviderOpenAIError(types.OpenAIError{Message: detail, Code: "insufficient_user_quota", Type: "billing_error"}, 403)
	assert.Equal(t, "server_error", ClientOpenAIError(c, e).Code)
	for _, v := range []any{ClientOpenAIError(c, e), ClientClaudeError(c, e), ClientGeminiError(c, e), string(restoreProviderFrame(c, []byte(`{"type":"error","error":{"type":"billing_error","message":"用户额度不足，剩余额度 $123.45"}}`), []byte(`{"type":"error","error":{"type":"api_error","message":"error"}}`)))} {
		b, err := common.Marshal(v)
		require.NoError(t, err)
		assert.Contains(t, string(b), a6Unavailable)
		assert.NotContains(t, string(b), "123.45")
		assert.NotContains(t, string(b), "sk-private")
		assert.NotContains(t, string(b), "额度不足")
	}
	common.SetContextKey(c, constant.ContextKeyChannelTest, true)
	assert.Contains(t, ClientOpenAIError(c, e).Message, "123.45")
}
