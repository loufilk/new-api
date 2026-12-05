package openai

import (
	"strconv"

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
	switch choice.FinishReason {
	case "stop", "length":
	default:
		return false
	}

	u := &response.Usage
	if u.PromptTokens <= 0 || u.CompletionTokens < 0 || u.TotalTokens < u.PromptTokens ||
		u.TotalTokens-u.PromptTokens != u.CompletionTokens || u.BillingUsage != nil ||
		(u.UsageSemantic != "" && u.UsageSemantic != "openai") ||
		u.InputTokens != 0 || u.OutputTokens != 0 || u.InputTokensDetails != nil || u.OutputTokensDetails != nil ||
		u.PromptTokensDetails.AudioTokens != 0 || u.PromptTokensDetails.ImageTokens != 0 ||
		u.CompletionTokenDetails.AudioTokens != 0 || u.CompletionTokenDetails.ImageTokens != 0 {
		return false
	}

	// Typed Usage alone cannot distinguish completion_tokens:0 from a missing
	// field. Inspect the original JSON without reparsing the full response, and
	// require equality to the decoded counters that will drive settlement.
	raw := ojson.GetBytesNoCopy(wire, "usage")
	return exactBufferedUsageCount(raw, "prompt_tokens", u.PromptTokens) &&
		exactBufferedUsageCount(raw, "completion_tokens", u.CompletionTokens) &&
		exactBufferedUsageCount(raw, "total_tokens", u.TotalTokens)
}

func exactBufferedUsageCount(raw ojson.Result, key string, expected int) bool {
	n, err := strconv.ParseInt(raw.Get(key).Raw, 10, 64)
	return err == nil && n == int64(expected)
}
