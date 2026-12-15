package relay

import (
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// A successful transport does not make an unsplit OpenAI token total
// priceable. In particular a non-streaming response may not have a
// StreamStatus, and converted success paths do not go through the stream
// failure guard. Keep the successful response; resolve its hold exactly once
// through the same strict-review / speed-release decision as interruptions.
func preserveUnpricedResponseUsage(c *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage) bool {
	if info == nil || usage == nil || c.GetBool(requestBillingUsageObservedKey) {
		return false
	}
	if c.GetBool(requestBillingDeliveryUnknownKey) {
		return true
	}
	// The priced hot path needs no canonical clone.
	if usage.PromptTokens > 0 || usage.CompletionTokens > 0 || usage.InputTokens > 0 || usage.OutputTokens > 0 {
		return false
	}
	if usage.BillingUsage != nil {
		if measured, ok := usage.BillingUsage.CanonicalUsage(); ok {
			usage = measured
		}
	}
	if usage.UsageSemantic != "" && usage.UsageSemantic != dto.BillingUsageSemanticOpenAI {
		return false
	}
	switch info.GetFinalRequestRelayFormat() {
	case types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses, types.RelayFormatOpenAIResponsesCompaction:
	default:
		if usage.UsageSource != dto.BillingUsageSourceOAIResponses && usage.UsageSource != dto.BillingUsageSourceOAIChat {
			return false
		}
	}
	if !service.ResponsesUsageUnpriced(usage) || usage.InputTokens > 0 || usage.OutputTokens > 0 {
		return false
	}
	preserveUnknownRequestBilling(c, info)
	return true
}
