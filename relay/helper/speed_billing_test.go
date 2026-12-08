package helper

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpeedOutputEstimateDoesNotChangeProviderCap(t *testing.T) {
	old := common.SpeedBillingConfigSnapshot()
	t.Cleanup(func() { require.NoError(t, common.SetSpeedBillingConfig(old)) })
	require.NoError(t, common.SetSpeedBillingConfig(common.DefaultSpeedBillingConfig()))
	small, large, zero := uint(32768), uint(262144), uint(0)
	for _, test := range []struct {
		name    string
		request dto.Request
		want    int
	}{
		{"chat completion cap", &dto.GeneralOpenAIRequest{MaxCompletionTokens: &small, MaxTokens: &large}, 32768},
		{"chat legacy cap", &dto.GeneralOpenAIRequest{MaxTokens: &large}, 131072},
		{"chat omitted cap", &dto.GeneralOpenAIRequest{}, 131072},
		{"responses cap", &dto.OpenAIResponsesRequest{MaxOutputTokens: &large}, 131072},
		{"responses omitted cap", &dto.OpenAIResponsesRequest{}, 131072},
		{"claude cap", &dto.ClaudeRequest{MaxTokens: &small}, 32768},
		{"gemini cap", &dto.GeminiChatRequest{GenerationConfig: dto.GeminiChatGenerationConfig{MaxOutputTokens: &large}}, 131072},
		{"gemini omitted cap", &dto.GeminiChatRequest{}, 131072},
		{"zero completion with legacy cap", &dto.GeneralOpenAIRequest{MaxCompletionTokens: &zero, MaxTokens: &large}, 131072},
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
