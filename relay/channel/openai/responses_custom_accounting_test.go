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
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResponsesCustomOutputUsageAcrossTransports(t *testing.T) {
	const tool = `{"type":"custom_tool_call","id":"ct_1","name":"apply_patch","call_id":"call_1","input":"replace a sentence in README.md"}`
	const prefix = `{"type":"reasoning","summary":[{"type":"summary_text","text":"Planning."}]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Editing."}]},`
	const canonical = "apply_patchreplace a sentence in README.md"
	for _, tc := range []struct {
		name, output, extra, text string
		prompt, completion        int
	}{
		{"custom_only", tool, "", canonical, 23, 0},
		{"mixed", prefix + tool, "", "Planning.Editing." + canonical, 23, 0},
		{"provider", tool, `,"usage":{"input_tokens":11,"output_tokens":7,"total_tokens":18}`, "", 11, 7},
		{"partial_input", tool, `,"usage":{"input_tokens":11,"input_tokens_details":{"cached_tokens":3}}`, canonical, 11, 0},
		{"partial_output", tool, `,"usage":{"output_tokens":7}`, "", 23, 7},
	} {
		for _, route := range []struct {
			name                string
			fn                  func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError)
			sse, stream, native bool
		}{
			{"converted_json", OaiResponsesToChatHandler, false, false, false},
			{"converted_buffered", OaiResponsesToChatBufferedStreamHandler, true, false, false},
			{"converted_stream", OaiResponsesToChatStreamHandler, true, true, false},
			{"native_json", OaiResponsesHandler, false, false, true},
			{"native_stream", OaiResponsesStreamHandler, true, true, true},
		} {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				result := `{"id":"resp_1","object":"response","status":"completed","output":[` + tc.output + `]` + tc.extra + `}`
				body := result
				if route.sse {
					prelude := ""
					if tc.name == "custom_only" {
						prelude = `data: {"type":"response.custom_tool_call_input.delta","output_index":0,"item_id":"ct_1","delta":"replace a sentence"}`
					}
					body = sseBody(prelude, `data: {"type":"response.completed","response":`+result+`}`, `data: [DONE]`)
				}
				c, w, resp := newStreamEstimateTestContext(t, body)
				_, _, _, info := newResponsesChatTestContext(t, body, route.stream)
				if route.native {
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
					info.RelayFormat = types.RelayFormatOpenAIResponses
				}
				if !route.sse {
					resp.Header.Set("Content-Type", "application/json")
				}
				info.SetEstimatePromptTokens(23)
				usage, apiErr := route.fn(c, info, resp)
				require.Nil(t, apiErr)
				require.NotNil(t, usage)
				completion := tc.completion
				if completion == 0 {
					completion = tokenkit.Estimate(info.UpstreamModelName, tc.text)
				}
				require.Equal(t, tc.prompt, usage.PromptTokens)
				require.Equal(t, completion, usage.CompletionTokens)
				require.Equal(t, tc.prompt+completion, usage.TotalTokens)
				require.Equal(t, 1, strings.Count(w.Body.String(), "replace a sentence in README.md"))
				if route.native && !route.stream {
					require.JSONEq(t, result, w.Body.String())
				}
				if tc.name == "partial_input" {
					require.Equal(t, 3, usage.PromptTokensDetails.CachedTokens)
				}
				if usage.BillingUsage != nil {
					canonical, ok := usage.BillingUsage.CanonicalUsage()
					require.True(t, ok)
					require.Equal(t, tc.prompt, canonical.PromptTokens)
					require.Equal(t, completion, canonical.CompletionTokens)
				}
			})
		}
	}
}

func pinResponsesBillingMode(t *testing.T, c *gin.Context, info *relaycommon.RelayInfo, mode string) {
	t.Helper()
	ctx, err := common.PinRequestBillingMode(c.Request.Context(), common.RequestBillingModeSnapshot{Mode: mode, Generation: 17})
	require.NoError(t, err)
	c.Request = c.Request.WithContext(ctx)
	require.Equal(t, mode, info.RequestBillingMode(c).Mode)
}

func TestResponsesConvertedCumulativeUsagePriority(t *testing.T) {
	const measured = `data: {"type":"response.in_progress","response":{"usage":{"input_tokens":11,"output_tokens":8,"total_tokens":19,"input_tokens_details":{"cached_tokens":3}}}}`
	const added = `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"custom_tool_call","id":"ct","call_id":"call","name":"edit","input":""}}`
	const delta = `data: {"type":"response.custom_tool_call_input.delta","output_index":0,"item_id":"ct","delta":"change this line"}`
	const terminal = `data: {"type":"response.completed","response":{"status":"completed","output":[]}}`
	const failed = `data: {"type":"response.failed","response":{"status":"failed","error":{"message":"generation failed"}}}`
	for _, mode := range []string{common.BillingModeStrict, common.BillingModeSpeedFirst} {
		for _, tc := range []struct {
			name, last         string
			wantErr            bool
			prompt, completion int
		}{
			{"terminal_missing", terminal, false, 11, 8},
			{"terminal_zero", `data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":0,"output_tokens":0}}}`, false, 11, 8},
			{"terminal_newer", `data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":13,"output_tokens":12,"total_tokens":25}}}`, false, 13, 12},
			{"terminal_partial", `data: {"type":"response.completed","response":{"status":"completed","usage":{"output_tokens":12}}}`, false, 11, 12},
			{"provider_error", failed, true, 11, 8},
			{"interrupted", "", true, 11, 8},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				body := sseBody(measured, added, delta, tc.last)
				c, _, resp := newStreamEstimateTestContext(t, body)
				_, _, _, info := newResponsesChatTestContext(t, body, true)
				pinResponsesBillingMode(t, c, info, mode)
				info.SetEstimatePromptTokens(99)
				usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
				require.Equal(t, tc.wantErr, apiErr != nil)
				require.NotNil(t, usage)
				require.Equal(t, tc.prompt, usage.PromptTokens)
				require.Equal(t, tc.completion, usage.CompletionTokens)
				require.Equal(t, tc.prompt+tc.completion, usage.TotalTokens)
				require.Equal(t, 3, usage.PromptTokensDetails.CachedTokens)
				require.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
				require.NotNil(t, usage.BillingUsage)
				billed, ok := usage.BillingUsage.CanonicalUsage()
				require.True(t, ok)
				require.Equal(t, tc.prompt, billed.PromptTokens)
				require.Equal(t, tc.completion, billed.CompletionTokens)
				require.Equal(t, 3, billed.PromptTokensDetails.CachedTokens)
			})
		}
	}
}

func TestResponsesCustomUnpricedUsageIsNotAnEstimate(t *testing.T) {
	for _, report := range []string{`{"total_tokens":17}`, `{"output_tokens_details":{"reasoning_tokens":5}}`} {
		body := sseBody(`data: {"type":"response.in_progress","response":{"usage":`+report+`}}`,
			`data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"custom_tool_call","name":"edit","input":"text","id":"ct","call_id":"call"}]}}`)
		c, _, resp := newStreamEstimateTestContext(t, body)
		_, _, _, info := newResponsesChatTestContext(t, body, true)
		info.SetEstimatePromptTokens(99)
		usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.True(t, dto.HasOpenAIUsageTokens(usage))
		require.Zero(t, usage.PromptTokens)
		require.Zero(t, usage.CompletionTokens)
		require.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
	}
}

type responsesDoneWriteFailure struct{ *httptest.ResponseRecorder }

func (w *responsesDoneWriteFailure) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "[DONE]") {
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(p)
}
func (w *responsesDoneWriteFailure) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func TestResponsesCustomSpeedInterruptionNeverUsesAnEstimate(t *testing.T) {
	const added = `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"custom_tool_call","id":"ct","call_id":"call","name":"edit","input":""}}`
	const delta = `data: {"type":"response.custom_tool_call_input.delta","output_index":0,"item_id":"ct","delta":"change this line"}`
	const terminal = `data: {"type":"response.completed","response":{"status":"completed","output":[]}}`
	for _, tc := range []string{"disconnect", "done_write", "native_terminal_write", "native_disconnect", "buffered_disconnect"} {
		t.Run(tc, func(t *testing.T) {
			body := sseBody(added, delta)
			if tc == "done_write" {
				body = sseBody(added, delta, terminal)
			}
			if tc == "native_terminal_write" {
				body = sseBody(`data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"custom_tool_call","id":"ct","call_id":"call","name":"edit","input":"change this line"}]}}`)
			}
			c, _, resp := newStreamEstimateTestContext(t, body)
			_, _, _, info := newResponsesChatTestContext(t, body, tc != "buffered_disconnect")
			fn := OaiResponsesToChatStreamHandler
			if tc == "done_write" {
				c, _ = gin.CreateTestContext(&responsesDoneWriteFailure{httptest.NewRecorder()})
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			}
			if tc == "buffered_disconnect" {
				fn = OaiResponsesToChatBufferedStreamHandler
			}
			if strings.HasPrefix(tc, "native_") {
				fn = OaiResponsesStreamHandler
				if tc == "native_terminal_write" {
					c, _ = gin.CreateTestContext(&responsesDeliveryFailureWriter{ResponseRecorder: httptest.NewRecorder(), failure: "first_write"})
				}
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
				info.RelayFormat = types.RelayFormatOpenAIResponses
			}
			pinResponsesBillingMode(t, c, info, common.BillingModeSpeedFirst)
			info.SetEstimatePromptTokens(99)
			usage, apiErr := fn(c, info, resp)
			require.NotNil(t, apiErr)
			require.NotNil(t, usage, "retain the generated-output marker, not an estimated payload")
			require.False(t, dto.HasOpenAIUsageTokens(usage))
			require.True(t, info.BillingOutputObserved)
			require.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
		})
	}
}
