package helper

import (
	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// This is an affordability estimate, not a worst-case monetary bound. It never
// rewrites the client's output cap. Upstream usage determines the final bill.
func speedBillingOutputEstimate(info *relaycommon.RelayInfo) int {
	if !common.SpeedBillingEnabled() || info == nil {
		return 0
	}
	var limit *uint
	switch request := info.Request.(type) {
	case *dto.GeneralOpenAIRequest:
		limit = request.MaxCompletionTokens
		// Match the compatible-provider GetMaxTokens fallback while preserving
		// both original DTO fields for forwarding.
		if limit == nil || *limit == 0 && request.MaxTokens != nil {
			limit = request.MaxTokens
		}
	case *dto.OpenAIResponsesRequest:
		limit = request.MaxOutputTokens
	case *dto.ClaudeRequest:
		limit = request.MaxTokens
	case *dto.GeminiChatRequest:
		limit = request.GenerationConfig.MaxOutputTokens
	default:
		return 0
	}
	estimate := common.SpeedBillingConfigSnapshot().OutputEstimateTokens
	if limit == nil {
		return estimate
	}
	return int(min(*limit, uint(estimate)))
}
