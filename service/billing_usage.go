package service

import (
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// InterruptedBillingUsage is used after a failed speed request only. Price
// the same provider snapshot that settlement will use. A total alone cannot
// be split between input and output rates. Anthropic cache counts, however,
// are independent of both fields.
func InterruptedBillingUsage(info *relaycommon.RelayInfo, usage *dto.Usage) *dto.Usage {
	measured := effectiveBillingUsage(usage)
	if measured != nil && measured.PromptTokens >= 0 && measured.CompletionTokens >= 0 {
		claude := usageSemanticFromUsage(info, measured) == dto.BillingUsageSemanticAnthropic
		if measured.PromptTokens > 0 || measured.CompletionTokens > 0 ||
			claude && (measured.PromptTokensDetails.CachedTokens > 0 || measured.PromptTokensDetails.CacheCreationTokensTotal() > 0 ||
				measured.ClaudeCacheCreation5mTokens > 0 || measured.ClaudeCacheCreation1hTokens > 0) {
			return usage
		}
	}
	// An empty, non-nil usage prevents the success path from estimating the
	// prompt. A configured fixed price alone does not prove any generation.
	if info.HasObservedToolCalls() {
		return &dto.Usage{}
	}
	if info.BillingOutputObserved {
		snap := info.TieredBillingSnapshot
		if info.PriceData.UsePrice || snap != nil && billingexpr.UsesFixedPricingByHash(snap.ExprString, snap.ExprHash) {
			return &dto.Usage{}
		}
	}
	return nil
}

const (
	usageBillingPathLocal              = "local"
	usageBillingPathUpstream           = "upstream"
	usageBillingPathOpenAI             = "billing-usage-openai"
	usageBillingPathOpenAIEstimated    = "billing-usage-openai-estimated"
	usageBillingPathAnthropic          = "billing-usage-anthropic"
	usageBillingPathAnthropicEstimated = "billing-usage-anthropic-estimated"
	usageBillingPathGemini             = "billing-usage-gemini"
	usageBillingPathGeminiEstimated    = "billing-usage-gemini-estimated"
)

func effectiveBillingUsage(usage *dto.Usage) *dto.Usage {
	if billingUsage, ok := usageFromBillingUsage(usage); ok {
		return billingUsage
	}
	return usage
}

func usageBillingPathForLog(isLocalCountTokens bool, usage *dto.Usage) string {
	effectiveUsage, ok := usageFromBillingUsage(usage)
	if !ok {
		if isLocalCountTokens {
			return usageBillingPathLocal
		}
		return usageBillingPathUpstream
	}

	switch effectiveUsage.UsageSemantic {
	case dto.BillingUsageSemanticOpenAI:
		if usage.BillingUsage.Estimated {
			return usageBillingPathOpenAIEstimated
		}
		return usageBillingPathOpenAI
	case dto.BillingUsageSemanticAnthropic:
		if usage.BillingUsage.Estimated {
			return usageBillingPathAnthropicEstimated
		}
		return usageBillingPathAnthropic
	case dto.BillingUsageSemanticGemini:
		if usage.BillingUsage.Estimated {
			return usageBillingPathGeminiEstimated
		}
		return usageBillingPathGemini
	}

	return usageBillingPathUpstream
}

func appendUsageBillingPathForLog(other *model.LogOther, isLocalCountTokens bool, usage *dto.Usage) {
	if other == nil {
		return
	}
	other.SetAdmin("usage_billing_path", usageBillingPathForLog(isLocalCountTokens, usage))
}

func usageFromBillingUsage(usage *dto.Usage) (*dto.Usage, bool) {
	if usage == nil || usage.BillingUsage == nil {
		return nil, false
	}
	return usage.BillingUsage.CanonicalUsage()
}
