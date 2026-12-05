package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenaiBufferedNativeChatUsageEvidence(t *testing.T) {
	const final = `{"id":"synthetic-chat","object":"chat.completion","model":"synthetic","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}],"usage":{"prompt_tokens":128,"completion_tokens":16,"total_tokens":144}}`
	for _, tc := range []struct {
		name               string
		body               string
		edit               func(*relaycommon.RelayInfo)
		observed, rejected bool
	}{
		{name: "explicit_final", body: final, observed: true},
		{name: "explicit_zero_completion", body: strings.ReplaceAll(strings.ReplaceAll(final, `"completion_tokens":16`, `"completion_tokens":0`), `"total_tokens":144`, `"total_tokens":128`), observed: true},
		{name: "omitted_completion_not_zero", body: strings.ReplaceAll(strings.ReplaceAll(final, `"completion_tokens":16,`, ""), `"total_tokens":144`, `"total_tokens":128`)},
		{name: "missing_total", body: strings.ReplaceAll(final, `,"total_tokens":144`, "")},
		{name: "inconsistent_total", body: strings.ReplaceAll(final, `"total_tokens":144`, `"total_tokens":1`)},
		{name: "negative_count", body: strings.ReplaceAll(final, `"completion_tokens":16`, `"completion_tokens":-1`)},
		{name: "zero_prompt_falls_back", body: strings.ReplaceAll(final, `"prompt_tokens":128`, `"prompt_tokens":0`)},
		{name: "no_usage_falls_back", body: strings.ReplaceAll(final, `,"usage":{"prompt_tokens":128,"completion_tokens":16,"total_tokens":144}`, "")},
		{name: "unfinished_choice", body: strings.ReplaceAll(final, `"finish_reason":"stop"`, `"finish_reason":null`)},
		{name: "converted_wire", body: final, edit: func(i *relaycommon.RelayInfo) { i.FinalRequestRelayFormat = types.RelayFormatClaude }},
		{name: "non_native_channel", body: final, edit: func(i *relaycommon.RelayInfo) { i.ChannelType = constant.ChannelTypeDeepSeek }},
		{name: "not_chat", body: final, edit: func(i *relaycommon.RelayInfo) { i.RelayMode = relayconstant.RelayModeCompletions }},
		{name: "non_text_usage", body: strings.ReplaceAll(final, `"total_tokens":144`, `"total_tokens":144,"completion_tokens_details":{"audio_tokens":1}`)},
		{name: "provider_error", body: strings.ReplaceAll(final, `"id":"synthetic-chat"`, `"id":"synthetic-chat","error":{"type":"invalid_request_error","message":"synthetic"}`), rejected: true},
		{name: "decode_failure", body: final[:len(final)-1], rejected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI},
				RelayFormat: types.RelayFormatOpenAI, RelayMode: relayconstant.RelayModeChatCompletions,
				NativeBufferedOpenAIChatUsage: true, // a fresh attempt must not inherit this
			}
			info.SetEstimatePromptTokens(9)
			if tc.edit != nil {
				tc.edit(info)
			}
			resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(tc.body))}
			usage, apiErr := OpenaiHandler(c, info, resp)
			if tc.rejected {
				require.NotNil(t, apiErr)
				require.Nil(t, usage)
			} else {
				require.Nil(t, apiErr)
				require.NotNil(t, usage)
			}
			require.Equal(t, tc.observed, info.NativeBufferedOpenAIChatUsage)
			if tc.name == "no_usage_falls_back" || tc.name == "zero_prompt_falls_back" {
				require.Equal(t, 9, usage.PromptTokens, "legacy response estimation is not changed")
			}
		})
	}
}
