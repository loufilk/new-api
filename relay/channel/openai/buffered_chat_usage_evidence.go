package openai

import (
	"strconv"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// hasNativeBufferedChatUsage is a positive gate for a narrow, ordinary text
// recovery path. It must run on the decoded upstream body BEFORE any fallback
// usage is synthesized; an HTTP 200 or a positive calculated price isn't proof.
func hasNativeBufferedChatUsage(info *relaycommon.RelayInfo, wire []byte, response *dto.OpenAITextResponse) bool {
	if info.IsStream || info.IsPlayground || info.RelayMode != relayconstant.RelayModeChatCompletions ||
		info.RelayFormat != types.RelayFormatOpenAI || info.GetFinalRequestRelayFormat() != types.RelayFormatOpenAI ||
		info.ChannelMeta == nil || info.ChannelType != constant.ChannelTypeOpenAI {
		return false
	}
	if response.Error != nil || response.Object != "chat.completion" || len(response.Choices) != 1 {
		return false
	}
	choice := &response.Choices[0]
	if _, text := choice.Content.(string); !text || choice.Role != "assistant" || len(choice.ParseToolCalls()) != 0 {
		return false
	}
	// ParseToolCalls intentionally returns an empty slice on malformed payloads.
	// An empty parser result is therefore not proof of an ordinary text reply.
	message := ojson.GetBytesNoCopy(wire, "choices.0.message")
	if !message.IsObject() || message.Get("function_call").Exists() {
		return false
	}
	toolCalls := message.Get("tool_calls")
	if toolCalls.Exists() && toolCalls.Raw != "null" && (!toolCalls.IsArray() || len(toolCalls.Array()) != 0) {
		return false
	}
	switch choice.FinishReason {
	case "stop", "length":
	default:
		return false
	}

	if !hasConfirmedBufferedChatTokenCounts(wire, response) || !relaycommon.IsPlainNativeBufferedChatUsage(&response.Usage) ||
		info.VendorToolUsage != nil || strings.HasSuffix(info.GetBillingModelName(), "search-preview") ||
		info.ResponsesUsageInfo != nil && len(info.ResponsesUsageInfo.BuiltInTools) != 0 ||
		ojson.GetBytesNoCopy(wire, "timings.cache_n").Exists() {
		return false
	}
	// Only known text-usage fields confer recovery authority. Unrecognised
	// extensions can alter billing via other adapters; keep them manual instead.
	raw := ojson.GetBytesNoCopy(wire, "usage")
	for key := range raw.Map() {
		switch key {
		case "prompt_tokens", "completion_tokens", "total_tokens", "prompt_tokens_details", "completion_tokens_details", "usage_semantic":
		default:
			return false
		}
	}
	return true
}

// This is deliberately wider than automatic recovery eligibility: known cache
// or reasoning details do not make otherwise explicit final token counts an
// estimate. The supported content_filter business terminal can have authoritative
// usage even though it is NOT eligible for the ordinary-text recovery pilot.
// In strict reservation mode, missing completion is NOT explicit 0.
func hasConfirmedBufferedChatTokenCounts(wire []byte, response *dto.OpenAITextResponse) bool {
	if response.Error != nil || response.Object != "chat.completion" || len(response.Choices) == 0 {
		return false
	}
	for _, choice := range response.Choices {
		if choice.FinishReason != "stop" && choice.FinishReason != "length" && choice.FinishReason != constant.FinishReasonContentFilter {
			return false
		}
	}
	u := &response.Usage
	if u.PromptTokens <= 0 || u.CompletionTokens < 0 || u.TotalTokens < u.PromptTokens || u.TotalTokens-u.PromptTokens != u.CompletionTokens {
		return false
	}
	raw := ojson.GetBytesNoCopy(wire, "usage")
	return exactBufferedUsageCount(raw, "prompt_tokens", u.PromptTokens) &&
		exactBufferedUsageCount(raw, "completion_tokens", u.CompletionTokens) &&
		exactBufferedUsageCount(raw, "total_tokens", u.TotalTokens)
}

func exactBufferedUsageCount(raw ojson.Result, key string, expected int) bool {
	n, err := strconv.ParseInt(raw.Get(key).Raw, 10, 64)
	return err == nil && n == int64(expected)
}
