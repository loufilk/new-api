package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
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
		{name: "tool_calls_null", body: strings.ReplaceAll(final, `"content":""`, `"content":"","tool_calls":null`), observed: true},
		{name: "tool_calls_empty_array", body: strings.ReplaceAll(final, `"content":""`, `"content":"","tool_calls":[]`), observed: true},
		{name: "tool_calls_object", body: strings.ReplaceAll(final, `"content":""`, `"content":"","tool_calls":{}`)},
		{name: "tool_calls_string", body: strings.ReplaceAll(final, `"content":""`, `"content":"","tool_calls":"malformed"`)},
		{name: "tool_calls_boolean", body: strings.ReplaceAll(final, `"content":""`, `"content":"","tool_calls":false`)},
		{name: "tool_calls_number", body: strings.ReplaceAll(final, `"content":""`, `"content":"","tool_calls":0`)},
		{name: "tool_calls_nonempty_invalid_array", body: strings.ReplaceAll(final, `"content":""`, `"content":"","tool_calls":["invalid"]`)},
		{name: "tool_calls_nonempty_array", body: strings.ReplaceAll(final, `"content":""`, `"content":"","tool_calls":[{"id":"synthetic","type":"function","function":{"name":"example","arguments":"{}"}}]`)},
		{name: "legacy_function_call", body: strings.ReplaceAll(final, `"content":""`, `"content":"","function_call":{"name":"example","arguments":"{}"}`)},
		{name: "legacy_function_call_null", body: strings.ReplaceAll(final, `"content":""`, `"content":"","function_call":null`)},
		{name: "content_filter_not_ordinary_recovery", body: strings.ReplaceAll(final, `"finish_reason":"stop"`, `"finish_reason":"content_filter"`)},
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
		{name: "cached_tokens_excluded", body: strings.ReplaceAll(final, `"total_tokens":144`, `"total_tokens":144,"prompt_tokens_details":{"cached_tokens":32}`)},
		{name: "negative_cached_tokens", body: strings.ReplaceAll(final, `"total_tokens":144`, `"total_tokens":144,"prompt_tokens_details":{"cached_tokens":-1}`)},
		{name: "explicit_zero_cache", body: strings.ReplaceAll(final, `"total_tokens":144`, `"total_tokens":144,"prompt_tokens_details":{"cached_tokens":0}`), observed: true},
		{name: "cache_write_excluded", body: strings.ReplaceAll(final, `"total_tokens":144`, `"total_tokens":144,"prompt_tokens_details":{"cache_write_tokens":4}`)},
		{name: "postprocessed_cache", body: strings.ReplaceAll(final, `"id":"synthetic-chat"`, `"id":"synthetic-chat","timings":{"cache_n":4}`)},
		{name: "vendor_usage_extension", body: strings.ReplaceAll(final, `"total_tokens":144`, `"total_tokens":144,"vendor_tools":{"search":1}`)},
		{name: "search_model_fee", body: final, edit: func(i *relaycommon.RelayInfo) { i.OriginModelName = "synthetic-search-preview" }},
		{name: "inferred_tools", body: final, edit: func(i *relaycommon.RelayInfo) {
			i.ResponsesUsageInfo = &relaycommon.ResponsesUsageInfo{BuiltInTools: map[string]*relaycommon.BuildInToolInfo{"synthetic-tool": {CallCount: 1}}}
		}},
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
				require.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
			}
		})
	}
}

func TestOpenaiBufferedStrictUsagePresence(t *testing.T) {
	const valid = `{"object":"chat.completion","choices":[{"message":{"role":"assistant","content":""},"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":0,"total_tokens":8}}`
	for _, tc := range []struct {
		name, body  string
		unconfirmed bool
	}{
		{"explicit_zero", valid, false},
		{"malformed_tools_do_not_change_count_provenance", strings.ReplaceAll(valid, `"content":""`, `"content":"","tool_calls":{}`), false},
		{"legacy_function_does_not_change_count_provenance", strings.ReplaceAll(valid, `"content":""`, `"content":"","function_call":{"name":"example","arguments":"{}"}`), false},
		{"content_filter_explicit_zero", strings.ReplaceAll(valid, `"finish_reason":"stop"`, `"finish_reason":"content_filter"`), false},
		{"content_filter_missing_completion", strings.ReplaceAll(strings.ReplaceAll(valid, `"finish_reason":"stop"`, `"finish_reason":"content_filter"`), `"completion_tokens":0,`, ""), true},
		{"missing_completion", strings.ReplaceAll(valid, `"completion_tokens":0,`, ""), true},
		{"missing_total", strings.ReplaceAll(valid, `,"total_tokens":8`, ""), true},
		{"null_completion", strings.ReplaceAll(valid, `"completion_tokens":0`, `"completion_tokens":null`), true},
		{"unfinished", strings.ReplaceAll(valid, `"finish_reason":"stop"`, `"finish_reason":null`), true},
		{"legitimate_cache_is_not_estimate", strings.ReplaceAll(valid, `"total_tokens":8`, `"total_tokens":8,"prompt_tokens_details":{"cached_tokens":4}`), false},
	} {
		for _, mode := range []string{"off", "enforce"} {
			t.Run(tc.name+"_"+mode, func(t *testing.T) {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
				info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI}, RelayFormat: types.RelayFormatOpenAI, RelayMode: relayconstant.RelayModeChatCompletions, OutputReservation: &relaycommon.OutputReservationState{Mode: mode}}
				resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(tc.body))}
				usage, err := OpenaiHandler(c, info, resp)
				require.Nil(t, err)
				require.NotNil(t, usage)
				require.Equal(t, mode == "enforce" && tc.unconfirmed, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageUnconfirmed))
				if strings.HasPrefix(tc.name, "content_filter_") {
					require.True(t, info.PerformanceBusinessRejection)
					require.False(t, info.NativeBufferedOpenAIChatUsage)
					require.Equal(t, 8, usage.PromptTokens)
					require.Zero(t, usage.CompletionTokens)
					require.Equal(t, 8, usage.TotalTokens)
				}
			})
		}
	}
}
