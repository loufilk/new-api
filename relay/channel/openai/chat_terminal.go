package openai

import (
	"strings"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// A finish_reason ends one choice, not necessarily the transport. Keep the
// single-choice case allocation-free; never size storage from a wire index.
type chatTerminal struct {
	first   bool
	other   map[int]bool
	highest int
	invalid bool
	custom  chatCustomCalls
}

func (t *chatTerminal) observe(choice dto.ChatCompletionsStreamResponseChoice) {
	index := choice.Index
	if index < 0 {
		t.invalid = true
		return
	}
	t.highest = max(t.highest, index)
	if choice.FinishReason == nil || strings.TrimSpace(*choice.FinishReason) == "" {
		return
	}
	if index == 0 {
		t.first = true
	} else {
		if t.other == nil {
			t.other = make(map[int]bool)
		}
		t.other[index] = true
	}
}

func (t *chatTerminal) allFinished(info *relaycommon.RelayInfo) bool {
	if t.invalid || !t.first || t.highest != len(t.other) {
		return false
	}
	request, _ := info.Request.(*dto.GeneralOpenAIRequest)
	return request == nil || request.N == nil || *request.N <= len(t.other)+1
}

func (t *chatTerminal) complete(info *relaycommon.RelayInfo) bool {
	status := info.StreamStatus
	if status.EndReason == relaycommon.StreamEndReasonDone {
		return true // A provider [DONE] need not be preceded by finish_reason.
	}
	if status.EndReason != relaycommon.StreamEndReasonEOF || status.HasErrors() ||
		status.ClientGone() || info.ChannelMeta == nil || !t.allFinished(info) {
		return false
	}
	// Keep the established clean-EOF convention for explicit compatibility
	// adapters only. A missing native terminator is still ambiguous.
	switch info.ChannelType {
	case constant.ChannelTypeCustom, constant.ChannelTypeAdvancedCustom:
		return true
	default:
		return false
	}
}
