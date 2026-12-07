package helper

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

func TestSpeedOutputEstimateDoesNotChangeProviderCap(t *testing.T) {
	old := common.SpeedBillingConfigSnapshot()
	t.Cleanup(func() { require.NoError(t, common.SetSpeedBillingConfig(old)) })
	require.NoError(t, common.SetSpeedBillingConfig(common.DefaultSpeedBillingConfig()))
	cap := uint(32768)
	request := &dto.GeneralOpenAIRequest{MaxCompletionTokens: &cap}
	info := &relaycommon.RelayInfo{Request: request}
	require.Equal(t, 4096, speedBillingOutputEstimate(info))
	require.Equal(t, uint(32768), *request.MaxCompletionTokens)
	cap = 128
	require.Equal(t, 128, speedBillingOutputEstimate(info))
	info.Request = &dto.OpenAIResponsesRequest{}
	require.Equal(t, 4096, speedBillingOutputEstimate(info))
	info.Request = &dto.ClaudeRequest{MaxTokens: &cap}
	require.Equal(t, 128, speedBillingOutputEstimate(info))
	info.Request = &dto.ImageRequest{}
	require.Zero(t, speedBillingOutputEstimate(info))
	cfg := common.DefaultSpeedBillingConfig()
	cfg.Enabled = false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	info.Request = request
	require.Zero(t, speedBillingOutputEstimate(info))
}
