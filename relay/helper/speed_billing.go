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
		if limit == nil {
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
	if limit == nil {
		return 4096
	}
	return int(min(*limit, uint(4096)))
}
