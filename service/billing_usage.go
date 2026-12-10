package service

import (
	"math"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// MergeInterruptedOpenAIUsage accepts only the native top-level usage fields
// of the observed provider frame. A wire sidecar cannot attest to itself;
// an explicitly estimated frame must not overwrite independent measurements.
func MergeInterruptedOpenAIUsage(observed, wire *dto.Usage, responses bool) *dto.Usage {
	if wire == nil || wire.BillingUsage != nil && wire.BillingUsage.Estimated {
		return observed
	}
	measurement := dto.Usage{TotalTokens: wire.TotalTokens, UsageSemantic: dto.BillingUsageSemanticOpenAI}
	if responses {
		measurement.PromptTokens = wire.InputTokens
		measurement.CompletionTokens = wire.OutputTokens
		if wire.InputTokensDetails != nil {
			measurement.PromptTokensDetails = wire.InputTokensDetails.Clone()
		}
		if wire.OutputTokensDetails != nil {
			measurement.CompletionTokenDetails = *wire.OutputTokensDetails
		}
	} else {
		measurement.PromptTokens = wire.PromptTokens
		measurement.CompletionTokens = wire.CompletionTokens
		measurement.PromptTokensDetails = wire.PromptTokensDetails.Clone()
		measurement.CompletionTokenDetails = wire.CompletionTokenDetails
	}
	if measurement.PromptTokens < 0 || measurement.CompletionTokens < 0 || !dto.HasOpenAIUsageTokens(&measurement) {
		return observed
	}
	if measurement.TotalTokens == 0 && measurement.PromptTokens <= math.MaxInt-measurement.CompletionTokens {
		measurement.TotalTokens = measurement.PromptTokens + measurement.CompletionTokens
	}
	return dto.MergeUsageNonZero(observed, &measurement)
}

// InterruptedBillingUsage is used after a failed speed request only. Price
// the same provider snapshot that settlement will use. A total alone cannot
// be split between input and output rates. Anthropic cache counts, however,
// are independent of both fields.
func InterruptedBillingUsage(info *relaycommon.RelayInfo, usage *dto.Usage) *dto.Usage {
	info.SpeedBillingToolFeesOnly = false
	var measured *dto.Usage
	if usage != nil && (usage.BillingUsage == nil || !usage.BillingUsage.Estimated) {
		measured = effectiveBillingUsage(usage)
	}
	if measured != nil && measured.PromptTokens >= 0 && measured.CompletionTokens >= 0 {
		claude := usageSemanticFromUsage(info, measured) == dto.BillingUsageSemanticAnthropic
		hasMeasured := measured.PromptTokens > 0 || measured.CompletionTokens > 0 ||
			claude && (measured.PromptTokensDetails.CachedTokens > 0 || measured.PromptTokensDetails.CacheCreationTokensTotal() > 0 ||
				measured.ClaudeCacheCreation5mTokens > 0 || measured.ClaudeCacheCreation1hTokens > 0)
		if hasMeasured && canPriceInterruptedNativeUsage(info, measured) {
			return usage
		}
	}
	// An empty, non-nil usage avoids the success-path estimator. A missing
	// quantity must not select a fixed leaf of a conditional tariff.
	if info.BillingOutputObserved {
		snap := info.TieredBillingSnapshot
		if snap == nil && info.PriceData.UsePrice || snap != nil && snap.BillingMode == "tiered_expr" &&
			billingexpr.IsUnconditionalFixedRequestPrice(snap.ExprString, snap.ExprHash) {
			return &dto.Usage{}
		}
	}
	if info.HasObservedToolCalls() {
		info.SpeedBillingToolFeesOnly = true
		// Discard request-inferred tools before pricing the observed calls.
		return info.InterruptedStreamUsage(nil, info.BillingOutputObserved)
	}
	return nil
}

func canPriceInterruptedNativeUsage(info *relaycommon.RelayInfo, measured *dto.Usage) bool {
	snap := info.TieredBillingSnapshot
	if !info.SpeedBillingOpenAIWireEvidence || snap == nil {
		return true // legacy and unmodified protocols keep their prior path
	}
	if snap.BillingMode != "tiered_expr" {
		return false
	}
	// The current wire DTO has no presence bit for explicit zero. Only a
	// positive native bucket proves its presence; zero is not a known input.
	return billingexpr.IsUnconditionalFixedRequestPrice(snap.ExprString, snap.ExprHash) ||
		billingexpr.CanPriceFromReportedOpenAITokens(snap.ExprString, snap.ExprHash,
			measured.PromptTokens > 0, measured.CompletionTokens > 0)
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
