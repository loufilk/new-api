package helper

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpeedOutputEstimateDoesNotChangeProviderCap(t *testing.T) {
	old := common.SpeedBillingConfigSnapshot()
	t.Cleanup(func() { require.NoError(t, common.SetSpeedBillingConfig(old)) })
	require.NoError(t, common.SetSpeedBillingConfig(common.DefaultSpeedBillingConfig()))
	const defaultEstimate = 32768
	small, large, zero := uint(8192), uint(262144), uint(0)
	for _, test := range []struct {
		name    string
		request dto.Request
		want    int
	}{
		{"chat completion cap", &dto.GeneralOpenAIRequest{MaxCompletionTokens: &small, MaxTokens: &large}, 8192},
		{"chat legacy cap", &dto.GeneralOpenAIRequest{MaxTokens: &large}, defaultEstimate},
		{"chat omitted cap", &dto.GeneralOpenAIRequest{}, defaultEstimate},
		{"responses cap", &dto.OpenAIResponsesRequest{MaxOutputTokens: &large}, defaultEstimate},
		{"responses omitted cap", &dto.OpenAIResponsesRequest{}, defaultEstimate},
		{"claude lower cap", &dto.ClaudeRequest{MaxTokens: &small}, 8192},
		{"claude large cap", &dto.ClaudeRequest{MaxTokens: &large}, defaultEstimate},
		{"gemini cap", &dto.GeminiChatRequest{GenerationConfig: dto.GeminiChatGenerationConfig{MaxOutputTokens: &large}}, defaultEstimate},
		{"gemini omitted cap", &dto.GeminiChatRequest{}, defaultEstimate},
		{"zero completion with legacy cap", &dto.GeneralOpenAIRequest{MaxCompletionTokens: &zero, MaxTokens: &small}, 8192},
		{"explicit zero only", &dto.GeneralOpenAIRequest{MaxCompletionTokens: &zero}, 0},
		{"image request", &dto.ImageRequest{}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			before, err := common.Marshal(test.request)
			require.NoError(t, err)
			assert.Equal(t, test.want, speedBillingOutputEstimate(&relaycommon.RelayInfo{Request: test.request}))
			after, err := common.Marshal(test.request)
			require.NoError(t, err)
			assert.JSONEq(t, string(before), string(after))
		})
	}
	assert.Zero(t, speedBillingOutputEstimate(nil))
	cfg := common.DefaultSpeedBillingConfig()
	cfg.OutputEstimateTokens = 4096
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	request := &dto.GeneralOpenAIRequest{MaxCompletionTokens: &large}
	assert.Equal(t, 4096, speedBillingOutputEstimate(&relaycommon.RelayInfo{Request: request}))
	assert.Equal(t, uint(262144), *request.MaxCompletionTokens)
	cfg.Enabled = false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	assert.Zero(t, speedBillingOutputEstimate(&relaycommon.RelayInfo{Request: request}))
}

func TestSpeedOutputEstimateUsesOriginalRequestMode(t *testing.T) {
	old := common.SpeedBillingConfigSnapshot()
	t.Cleanup(func() { require.NoError(t, common.SetSpeedBillingConfig(old)) })
	for _, mode := range []string{common.BillingModeStrict, common.BillingModeSpeedFirst} {
		t.Run(mode, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			ctx, err := common.PinRequestBillingMode(c.Request.Context(), common.RequestBillingModeSnapshot{Mode: mode, Generation: 3})
			require.NoError(t, err)
			c.Request = c.Request.WithContext(ctx)
			cap := uint(8192)
			info := &relaycommon.RelayInfo{Request: &dto.GeneralOpenAIRequest{MaxCompletionTokens: &cap}}
			info.RequestBillingMode(c)
			cfg := common.DefaultSpeedBillingConfig()
			cfg.Enabled = mode == common.BillingModeStrict
			require.NoError(t, common.SetSpeedBillingConfig(cfg))
			want := 0
			if mode == common.BillingModeSpeedFirst {
				want = 8192
			}
			assert.Equal(t, want, speedBillingOutputEstimate(info))
			assert.Equal(t, uint(8192), cap)
		})
	}
}
