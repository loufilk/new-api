package common

import "github.com/QuantumNous/new-api/relaykit/dto"

// IsPlainNativeBufferedChatUsage limits automatic recovery to unmodified native
// text counts. It does not determine the price of any excluded cache/tool path.
// Recheck after adapter post-processing before granting durable recovery.
func IsPlainNativeBufferedChatUsage(u *dto.Usage) bool {
	if u == nil || u.PromptTokens <= 0 || u.CompletionTokens < 0 || u.TotalTokens < u.PromptTokens || u.TotalTokens-u.PromptTokens != u.CompletionTokens ||
		u.BillingUsage != nil || u.UsageSource != "" || (u.UsageSemantic != "" && u.UsageSemantic != "openai") ||
		u.InputTokens != 0 || u.OutputTokens != 0 || u.InputTokensDetails != nil || u.OutputTokensDetails != nil ||
		u.PromptCacheHitTokens != 0 || u.ClaudeCacheCreation5mTokens != 0 || u.ClaudeCacheCreation1hTokens != 0 || u.Cost != nil {
		return false
	}
	in, out := u.PromptTokensDetails, u.CompletionTokenDetails
	return in.CachedTokens == 0 && in.CachedTokensDetails == nil && in.CachedCreationTokens == 0 &&
		in.CacheWriteTokens == 0 && in.CacheWriteTokensDetails == nil && in.CacheCreationInputTokens == 0 &&
		in.AudioTokens == 0 && in.ImageTokens == 0 && in.TextTokens >= 0 && in.TextTokens <= u.PromptTokens &&
		out.AudioTokens == 0 && out.ImageTokens == 0 && out.TextTokens >= 0 && out.TextTokens <= u.CompletionTokens &&
		out.ReasoningTokens >= 0 && out.ReasoningTokens <= u.CompletionTokens
}
