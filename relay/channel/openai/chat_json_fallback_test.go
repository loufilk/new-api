package openai

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

func TestChatCompleteDocumentFallbackChecksFullReceipt(t *testing.T) {
	answer := strings.Repeat("word ", 700)
	body := `{"id":"ok","choices":[{"index":0,"message":{"role":"assistant","content":"` + answer + `"},"finish_reason":"stop"}],
        "usage":{"prompt_tokens":7,"completion_tokens":9,"total_tokens":16}}`
	for _, waive := range []bool{true, false} {
		c, w, info, resp := responsesStreamFixture(t, strings.NewReader(body))
		info.RelayMode, info.RelayFormat = relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI
		info.ChannelSetting.NoChargeEmptyFailure = waive
		info.SetEstimatePromptTokens(89)
		usage, problem := OaiStreamHandler(c, info, resp)
		require.Nil(t, problem)
		require.NotNil(t, usage)
		require.Equal(t, 16, usage.TotalTokens)
		require.Equal(t, 1, strings.Count(w.Body.String(), answer))
		require.Contains(t, w.Body.String(), "[DONE]")
		require.False(t, info.StreamStatus.EndedWithoutEvent())
		require.False(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
	}
}

func TestChatUnconfirmedDocumentCannotProveRejection(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, body := range []string{`{"unrecognized":"payload"}`, `{"choices":[`, "not an event", `{"choices":[]} trailing`} {
		c, _, info, resp := responsesStreamFixture(t, strings.NewReader(body))
		info.RelayMode, info.RelayFormat = relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI
		info.ChannelSetting.NoChargeEmptyFailure = true
		usage, problem := OaiStreamHandler(c, info, resp)
		require.Nil(t, usage)
		require.NotNil(t, problem)
		require.True(t, types.IsSkipRetryError(problem))
		require.False(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
		require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
	}
}
