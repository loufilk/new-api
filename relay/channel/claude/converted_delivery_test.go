package claude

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
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	convertedModel    = "claude-sonnet-4-5"
	convertedStart    = `{"type":"message_start","message":{"id":"msg1","model":"claude-sonnet-4-5","role":"assistant","content":[],"usage":{"input_tokens":11,"output_tokens":1}}}`
	convertedEnd      = `{"type":"message_stop"}`
	convertedMissing  = `{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`
	convertedMeasured = `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":7}}`
)

func convertedClaudeFixture(t *testing.T, format types.RelayFormat) (*gin.Context, *httptest.ResponseRecorder, *relaycommon.RelayInfo) {
	t.Helper()
	previous := constant.StreamingTimeout
	constant.StreamingTimeout = 10
	t.Cleanup(func() { constant.StreamingTimeout = previous })
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	ctx, err := common.PinRequestBillingMode(t.Context(), common.RequestBillingModeSnapshot{Mode: common.BillingModeSpeedFirst})
	require.NoError(t, err)
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/test", nil)
	info := &relaycommon.RelayInfo{
		RelayFormat: format, IsStream: true, DisablePing: true,
		OriginModelName: convertedModel, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: convertedModel},
		WebSearchBillingKey: "fixture_search",
	}
	info.SetEstimatePromptTokens(1200)
	info.SetResponsesToolState(&convmeta.ResponsesToolState{CustomToolNames: map[string]struct{}{"draft_note": {}}})
	operation_setting.SetToolPriceForTest("draft_note", 2)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest("draft_note") })
	return c, rec, info
}

func convertedClaudeResponse(start string, blocks []string, delta string) *http.Response {
	frames := append([]string{start}, blocks...)
	if delta != "" {
		frames = append(frames, delta)
	}
	frames = append(frames, convertedEnd)
	wire := "data: " + strings.Join(frames, "\n\ndata: ") + "\n\n"
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(wire))}
}

func convertedCustomBlocks() []string {
	return []string{
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"a","name":"draft_note","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"input\":\"meet "}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"at the museum\"}"}}`,
		`{"type":"content_block_stop","index":0}`,
	}
}

func TestClaudeResponsesDeliveredBufferedInput(t *testing.T) {
	search := []string{
		`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"s","name":"web_search","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"local museums\"}"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"web_search_tool_result","tool_use_id":"s","content":[]}}`,
		`{"type":"content_block_stop","index":1}`,
	}
	mcp := []string{
		`{"type":"content_block_start","index":0,"content_block":{"type":"mcp_tool_use","id":"m","name":"calendar","server_name":"local","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"day\":\"Monday\"}"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"mcp_tool_result","tool_use_id":"m","content":[{"type":"text","text":"available"}]}}`,
		`{"type":"content_block_stop","index":1}`,
	}
	two := convertedCustomBlocks()
	for _, block := range convertedCustomBlocks() {
		two = append(two, strings.NewReplacer(`"index":0`, `"index":1`, `"id":"a"`, `"id":"b"`).Replace(block))
	}
	const customText = "draft_notemeet at the museum"
	for _, tc := range []struct {
		name                      string
		blocks                    []string
		delta, event, text        string
		measured, calls, searches int
	}{
		{"custom stop reason", convertedCustomBlocks(), convertedMissing, "response.custom_tool_call_input.delta", customText, -1, 1, 0},
		{"custom finalize only", convertedCustomBlocks(), "", "response.custom_tool_call_input.delta", customText, -1, 1, 0},
		{"two deferred calls", two, "", "response.custom_tool_call_input.delta", customText + customText, -1, 2, 0},
		{"custom measured", convertedCustomBlocks(), convertedMeasured, "response.custom_tool_call_input.delta", customText, 7, 1, 0},
		{"custom explicit zero", convertedCustomBlocks(), `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":0}}`, "response.custom_tool_call_input.delta", customText, 0, 1, 0},
		{"search", search, convertedMissing, "response.web_search_call.searching", `{"type":"search","query":"local museums"}`, -1, 0, 1},
		{"search cumulative", search, `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4,"server_tool_use":{"web_search_requests":3}}}`, "response.web_search_call.searching", "", 4, 0, 3},
		{"mcp", mcp, convertedMissing, "response.mcp_call_arguments.delta", `{"day":"Monday"}`, -1, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec, info := convertedClaudeFixture(t, types.RelayFormatOpenAIResponses)
			start := convertedStart
			if tc.measured == 0 {
				start = strings.Replace(start, `"output_tokens":1`, `"output_tokens":0`, 1)
			}
			usage, failure := ClaudeResponsesStreamHandler(c, convertedClaudeResponse(start, tc.blocks, tc.delta), info)
			require.Nil(t, failure)
			require.NotNil(t, usage)
			require.NotNil(t, usage.BillingUsage)
			canonical, ok := usage.BillingUsage.CanonicalUsage()
			require.True(t, ok)
			want := tc.measured
			if want < 0 {
				want = tokenkit.Estimate(convertedModel, tc.text) + tc.calls*40
			}
			assert.Equal(t, 11, canonical.PromptTokens)
			assert.Equal(t, want, canonical.CompletionTokens)
			assert.Equal(t, want, usage.CompletionTokens)
			assert.Equal(t, tc.measured < 0, usage.BillingUsage.Estimated)
			assert.Equal(t, tc.measured < 0, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
			counts := map[string]int{}
			if info.ResponsesUsageInfo != nil {
				for key, tool := range info.BuiltInTools {
					counts[key] = tool.CallCount
				}
			}
			assert.Equal(t, tc.calls, counts["draft_note"])
			assert.Equal(t, tc.searches, counts["fixture_search"])
			assert.Equal(t, tc.calls+tc.searches > 0, info.HasObservedToolCalls())
			wire := rec.Body.String()
			assert.Equal(t, max(1, tc.calls), strings.Count(wire, "event: "+tc.event+"\n"))
			require.Equal(t, 1, strings.Count(wire, "event: response.completed\n"))
			_, body, found := strings.Cut(wire, "event: response.completed\ndata: ")
			require.True(t, found)
			var terminal dto.ResponsesStreamResponse
			require.NoError(t, common.UnmarshalJsonStr(strings.TrimSpace(body), &terminal))
			require.NotNil(t, terminal.Response)
			require.NotNil(t, terminal.Response.Usage)
			assert.Equal(t, want, terminal.Response.Usage.OutputTokens)
		})
	}
}

func TestClaudeConvertedTerminalDelivery(t *testing.T) {
	text := []string{
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"welcome to the museum"}}`,
		`{"type":"content_block_stop","index":0}`,
	}
	const noUsage = `{"type":"message_start","message":{"id":"msg1","model":"claude-sonnet-4-5","role":"assistant","content":[]}}`
	for _, tc := range []struct {
		name                                 string
		format                               types.RelayFormat
		marker, delta                        string
		flush, includeUsage, output, charged bool
	}{
		{"custom announcement", types.RelayFormatOpenAIResponses, "event: response.output_item.added", "", false, false, false, false},
		{"custom input flush", types.RelayFormatOpenAIResponses, "event: response.custom_tool_call_input.delta", "", true, false, false, false},
		{"custom item write", types.RelayFormatOpenAIResponses, "event: response.output_item.done", convertedMeasured, false, false, true, false},
		{"custom terminal flush", types.RelayFormatOpenAIResponses, "event: response.completed", convertedMissing, true, false, true, true},
		{"chat usage write", types.RelayFormatOpenAI, `"choices":[]`, convertedMissing, false, true, true, false},
		{"chat usage flush", types.RelayFormatOpenAI, `"choices":[]`, convertedMeasured, true, true, true, false},
		{"chat done write", types.RelayFormatOpenAI, "[DONE]", convertedMissing, false, false, true, false},
		{"chat done flush", types.RelayFormatOpenAI, "[DONE]", convertedMeasured, true, true, true, false},
		{"native stop flush", types.RelayFormatClaude, "event: message_stop", convertedMeasured, true, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec, info := convertedClaudeFixture(t, tc.format)
			info.ShouldIncludeUsage = tc.includeUsage
			writer := &terminalClaudeWriter{ResponseWriter: c.Writer, target: tc.marker, failFlush: tc.flush}
			c.Writer = writer
			handler, blocks, start := ClaudeStreamHandler, text, noUsage
			if tc.format == types.RelayFormatOpenAIResponses {
				handler, blocks = ClaudeResponsesStreamHandler, convertedCustomBlocks()
			}
			if tc.delta == convertedMeasured {
				start = convertedStart
			}
			usage, failure := handler(c, convertedClaudeResponse(start, blocks, tc.delta), info)
			require.Equal(t, 1, writer.attempts)
			require.NotNil(t, failure)
			assert.Equal(t, service.ClientGoneErrorCode, failure.GetErrorCode())
			assert.True(t, types.IsSkipRetryError(failure))
			assert.True(t, info.StreamStatus.ClientGone())
			assert.Equal(t, string(relaycommon.ResponseOutcomeCancelled), info.StreamStatus.ResponseOutcome())
			assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
			assert.Equal(t, tc.output, info.BillingOutputObserved)
			assert.Equal(t, tc.charged, info.HasObservedToolCalls())
			if !tc.output {
				info.PriceData.UsePrice = true
				assert.Nil(t, service.InterruptedBillingUsage(info, usage), "a name-only prelude is not a fixed-price delivery")
			}
			if tc.marker != "[DONE]" {
				assert.NotContains(t, rec.Body.String(), "[DONE]")
			}
			if tc.delta == convertedMeasured {
				require.NotNil(t, usage)
				require.NotNil(t, usage.BillingUsage)
				canonical, ok := usage.BillingUsage.CanonicalUsage()
				require.True(t, ok)
				assert.False(t, usage.BillingUsage.Estimated)
				assert.Equal(t, 11, canonical.PromptTokens)
				assert.Equal(t, 7, canonical.CompletionTokens)
			} else if usage != nil {
				assert.Zero(t, usage.TotalTokens)
				assert.Nil(t, usage.BillingUsage)
			}
		})
	}
}

func TestClaudeChatTerminalOnlyOnce(t *testing.T) {
	c, rec, info := convertedClaudeFixture(t, types.RelayFormatOpenAI)
	info.ShouldIncludeUsage = true
	usage, failure := ClaudeStreamHandler(c, convertedClaudeResponse(convertedStart, []string{convertedMeasured}, convertedEnd), info)
	require.Nil(t, failure)
	require.NotNil(t, usage)
	assert.Equal(t, 7, usage.CompletionTokens)
	assert.Equal(t, string(relaycommon.ResponseOutcomeCompleted), info.StreamStatus.ResponseOutcome())
	assert.Equal(t, 1, strings.Count(rec.Body.String(), `"choices":[]`))
	assert.Equal(t, 1, strings.Count(rec.Body.String(), "data: [DONE]\n\n"))
}
