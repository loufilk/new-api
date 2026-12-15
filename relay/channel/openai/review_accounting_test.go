package openai

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChatTerminalProtocolAndCompleteChoiceSet(t *testing.T) {
	const first = `data: {"choices":[{"index":0,"delta":{"content":"answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":2,"total_tokens":9}}`
	const second = `data: {"choices":[{"index":1,"delta":{},"finish_reason":"length"}]}`
	for _, tc := range []struct {
		name             string
		channel, choices int
		last             string
		ok               bool
	}{
		{"native EOF", constant.ChannelTypeOpenAI, 1, "", false},
		{"native DONE", constant.ChannelTypeOpenAI, 1, "data: [DONE]", true},
		{"azure EOF", constant.ChannelTypeAzure, 1, "", false},
		{"unknown EOF", constant.ChannelTypeUnknown, 1, "", false},
		{"compat EOF", constant.ChannelTypeCustom, 1, "", true},
		{"missing second", constant.ChannelTypeCustom, 2, "", false},
		{"complete pair", constant.ChannelTypeAdvancedCustom, 2, second, true},
		{"duplicate first", constant.ChannelTypeCustom, 2, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, false},
		{"partial second", constant.ChannelTypeAdvancedCustom, 1, `data: {"choices":[{"index":1,"delta":{"role":"assistant"}}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w, info, resp := responsesStreamFixture(t, strings.NewReader(sseBody(first, tc.last)))
			info.ChannelType = tc.channel
			info.RelayFormat, info.RelayMode = types.RelayFormatOpenAI, relayconstant.RelayModeChatCompletions
			info.Request = &dto.GeneralOpenAIRequest{N: &tc.choices}
			usage, apiErr := OaiStreamHandler(c, info, resp)
			require.Equal(t, tc.ok, apiErr == nil)
			require.Equal(t, tc.ok, strings.Contains(w.Body.String(), "[DONE]"))
			require.Equal(t, 1, strings.Count(w.Body.String(), `"content":"answer"`))
			require.NotNil(t, usage)
			require.Equal(t, 9, usage.TotalTokens)
			require.Equal(t, tc.ok, info.StreamStatus.OutcomeSnapshot().Response == relaycommon.ResponseOutcomeCompleted)
		})
	}
	for _, reason := range []relaycommon.StreamEndReason{relaycommon.StreamEndReasonTimeout, relaycommon.StreamEndReasonScannerErr, relaycommon.StreamEndReasonClientGone} {
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeCustom}, StreamStatus: relaycommon.NewStreamStatus()}
		info.StreamStatus.SetEndReason(reason, io.ErrUnexpectedEOF)
		terminal := chatTerminal{first: true}
		require.False(t, terminal.complete(info))
	}
}

func TestNativeChatCustomOutputMissingUsage(t *testing.T) {
	const result = `{"id":"demo","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"a","type":"custom","custom":{"name":"draft","input":"blue sky"}},{"id":"b","type":"custom","custom":{"name":"draft","input":"blue sky"}}]},"finish_reason":"tool_calls"}]}`
	const begin = `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"a","type":"custom","custom":{"name":"draft","input":"blue "}},{"index":1,"id":"b","type":"custom","custom":{"name":"draft","input":"blue "}}]}}]}`
	const end = `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"custom":{"input":"sky"}},{"index":0,"id":"a","custom":{"name":"draft","input":"sky"}}]},"finish_reason":"tool_calls"}]}`
	for _, stream := range []bool{true, false} {
		for _, measured := range []bool{true, false} {
			body, handler := result, OpenaiHandler
			trailer := ""
			if measured {
				trailer = `{"prompt_tokens":7,"completion_tokens":23,"total_tokens":30}`
				body = strings.TrimSuffix(result, "}") + `,"usage":` + trailer + "}"
				trailer = `data: {"choices":[],"usage":` + trailer + "}"
			}
			if stream {
				body, handler = sseBody(begin, end, trailer, "data: [DONE]"), OaiStreamHandler
			}
			c, _, info, resp := responsesStreamFixture(t, strings.NewReader(body))
			info.IsStream = stream
			info.RelayMode, info.RelayFormat = relayconstant.RelayModeChatCompletions, types.RelayFormatOpenAI
			info.SetEstimatePromptTokens(11)
			usage, apiErr := handler(c, info, resp)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			prompt, completion := 11, tokenkit.Estimate(info.UpstreamModelName, "draftblue skydraftblue sky")
			if measured {
				prompt, completion = 7, 23
			}
			require.Equal(t, prompt, usage.PromptTokens)
			require.Equal(t, completion, usage.CompletionTokens)
			require.Equal(t, !measured, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
		}
	}
}

func TestResponsesMixedToolsEstimateIndependentOfDeltas(t *testing.T) {
	const initial = `data: {"type":"response.output_text.delta","output_index":0,"item_id":"msg","delta":"Ready."}`
	const added = `data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"f","call_id":"fc","name":"look_up_city_population","arguments":""}}`
	const args = `data: {"type":"response.function_call_arguments.delta","output_index":1,"item_id":"f","delta":"{}"}`
	const terminal = `data: {"type":"response.completed","response":{"id":"response_1","status":"completed","output":[{"type":"message","id":"msg","role":"assistant","content":[{"type":"output_text","text":"Ready."}]},{"type":"function_call","id":"f","call_id":"fc","name":"look_up_city_population","arguments":"{}"},{"type":"custom_tool_call","id":"c","call_id":"cc","name":"draw","input":"a blue sky"}]}}`
	for _, body := range []string{sseBody(initial, added, args, terminal), sseBody(initial, terminal), sseBody(terminal)} {
		for _, route := range []string{"native", "buffered", "stream"} {
			c, _, resp := newStreamEstimateTestContext(t, body)
			_, _, _, info := newResponsesChatTestContext(t, body, route != "buffered")
			info.SetEstimatePromptTokens(17)
			handler := OaiResponsesToChatStreamHandler
			if route == "native" {
				info.RelayFormat = types.RelayFormatOpenAIResponses
				handler = OaiResponsesStreamHandler
			}
			if route == "buffered" {
				handler = OaiResponsesToChatBufferedStreamHandler
			}
			usage, apiErr := handler(c, info, resp)
			require.Nil(t, apiErr, route)
			require.NotNil(t, usage)
			require.Equal(t, tokenkit.Estimate(info.UpstreamModelName, "Ready.look_up_city_population{}drawa blue sky"), usage.CompletionTokens, route)
			require.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens), route)
			if usage.BillingUsage != nil {
				require.True(t, usage.BillingUsage.Estimated, route)
			}
		}
	}
}

func TestResponsesBufferedPartialTerminalKeepsFinishedCustom(t *testing.T) {
	const item = `{"type":"custom_tool_call","id":"ct","call_id":"call","name":"draft","input":"same sentence"}`
	const message = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Ready."}]}`
	for _, tail := range []string{message, message + "," + item, message + `,{"type":"custom_tool_call","call_id":"call","name":"draft"}`} {
		body := sseBody(`data: {"type":"response.output_item.done","output_index":0,"item":`+item+"}", `data: {"type":"response.completed","response":{"status":"completed","output":[`+tail+`]}}`)
		c, w, resp := newStreamEstimateTestContext(t, body)
		_, _, _, info := newResponsesChatTestContext(t, body, false)
		info.SetEstimatePromptTokens(17)
		usage, apiErr := OaiResponsesToChatBufferedStreamHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.Equal(t, 1, strings.Count(w.Body.String(), "same sentence"))
		require.Equal(t, tokenkit.Estimate(info.UpstreamModelName, "Ready.draftsame sentence"), usage.CompletionTokens)
	}
}

func TestBufferedOpenAIDeliveryFailureKeepsOnlyObservedUsage(t *testing.T) {
	const responses = `{"id":"resp_1","status":"completed","output":[{"type":"custom_tool_call","id":"ct","call_id":"call","name":"draft","input":"a blue sky"}]`
	const chat = `{"id":"chat_1","choices":[{"index":0,"message":{"role":"assistant","content":"a blue sky"},"finish_reason":"stop"}]`
	for _, route := range []string{"native", "converted", "buffered", "chat"} {
		for _, mode := range []string{common.BillingModeStrict, common.BillingModeSpeedFirst} {
			for _, failure := range []string{"write", "short", "flush"} {
				for _, actual := range []bool{false, true} {
					t.Run(route+"/"+mode+"/"+failure+map[bool]string{true: "/measured", false: "/missing"}[actual], func(t *testing.T) {
						body := responses
						if route == "chat" {
							body = chat
						}
						if actual {
							usage := `{"input_tokens":7,"output_tokens":3,"total_tokens":10}`
							if route == "chat" {
								usage = `{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}`
							}
							body += `,"usage":` + usage
						}
						body += "}"
						if route == "buffered" {
							body = sseBody(`data: {"type":"response.completed","response":` + body + "}")
						}
						c, _, resp := newStreamEstimateTestContext(t, body)
						_, _, _, info := newResponsesChatTestContext(t, body, false)
						pinResponsesBillingMode(t, c, info, mode)
						info.SetEstimatePromptTokens(101)
						handler := OaiResponsesToChatHandler
						switch route {
						case "chat":
							handler = OpenaiHandler
							info.RelayMode = relayconstant.RelayModeChatCompletions
						case "native":
							handler = OaiResponsesHandler
							info.RelayFormat = types.RelayFormatOpenAIResponses
						case "buffered":
							handler = OaiResponsesToChatBufferedStreamHandler
						}
						var writer http.ResponseWriter = &responsesBrokenWriter{header: make(http.Header), err: io.ErrClosedPipe}
						if failure == "short" {
							writer = &responsesBrokenWriter{header: make(http.Header)}
						}
						if failure == "flush" {
							writer = &responsesFlushErrorWriter{ResponseRecorder: httptest.NewRecorder(), err: errors.New("flush unsuccessful")}
						}
						broken, _ := gin.CreateTestContext(writer)
						c.Writer = broken.Writer
						usage, apiErr := handler(c, info, resp)
						require.NotNil(t, apiErr)
						require.True(t, apiErr.GetErrorCode() == service.ClientGoneErrorCode)
						require.True(t, types.IsSkipRetryError(apiErr))
						require.True(t, info.StreamStatus.ClientGone())
						require.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
						if actual {
							require.NotNil(t, usage)
							require.Equal(t, 7, usage.PromptTokens)
							require.Equal(t, 3, usage.CompletionTokens)
							require.Equal(t, 10, usage.TotalTokens)
						} else {
							require.False(t, dto.HasOpenAIUsageTokens(usage))
							require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
						}
					})
				}
			}
		}
	}
}

func TestResponsesEmptyFailurePrecedesTerminalWrites(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, route := range []string{"native_responses", "chat_to_responses"} {
		for _, body := range []string{"", "data: [DONE]\n\n"} {
			c, w, info, resp := responsesStreamFixture(t, strings.NewReader(body))
			info.ChannelSetting.NoChargeEmptyFailure = true
			info.RelayFormat, info.RelayMode = types.RelayFormatOpenAIResponses, relayconstant.RelayModeResponses
			info.SetEstimatePromptTokens(101)
			handler := OaiResponsesStreamHandler
			if route == "chat_to_responses" {
				handler = OaiChatToResponsesStreamHandler
			}
			usage, apiErr := handler(c, info, resp)
			require.Nil(t, usage, route)
			require.NotNil(t, apiErr, route)
			require.True(t, apiErr.GetErrorCode() == types.ErrorCodeEmptyResponse, route)
			require.True(t, info.StreamStatus.EndedWithoutEvent(), route)
			require.Empty(t, w.Body.String(), route)
			require.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens), route)
		}
	}
}

func TestNativeChatFailedFrameIsNotAnEstimate(t *testing.T) {
	for _, failure := range []string{"write", "flush"} {
		for _, prior := range []string{"", "already delivered"} {
			for _, actual := range []bool{true, false} {
				body := ""
				if prior != "" {
					body = deliveryChatChunk(`{"content":"already delivered"}`)
				}
				frame := `{"id":"drop-this","choices":[{"index":0,"delta":{"content":"not delivered","tool_calls":[{"index":0,"type":"custom","custom":{"name":"draft","input":"do not count"}},{"index":1,"type":"function","function":{"name":"lookup","arguments":"{}"}}]},"finish_reason":"stop"}]`
				if actual {
					frame += `,"usage":{"prompt_tokens":20,"completion_tokens":12,"total_tokens":32}`
				}
				body += "data: " + frame + "}\n\n"
				c, _, info, resp := responsesStreamFixture(t, strings.NewReader(body))
				info.RelayFormat, info.RelayMode = types.RelayFormatOpenAI, relayconstant.RelayModeChatCompletions
				pinResponsesBillingMode(t, c, info, common.BillingModeStrict)
				info.SetEstimatePromptTokens(17)
				writer := attachStreamDeliveryFailure(c, `"id":"drop-this"`, failure)
				usage, apiErr := OaiStreamHandler(c, info, resp)
				assertStreamDeliveryFailure(t, apiErr, writer)
				require.False(t, info.HasObservedToolCalls())
				if actual {
					require.NotNil(t, usage)
					require.Equal(t, 32, usage.TotalTokens)
				} else if prior == "" {
					require.Nil(t, usage)
				} else {
					require.NotNil(t, usage)
					require.Equal(t, 17, usage.PromptTokens)
					require.Equal(t, tokenkit.Estimate(info.UpstreamModelName, prior), usage.CompletionTokens)
				}
			}
		}
	}
}
