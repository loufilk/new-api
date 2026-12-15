package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newStreamEstimateTestContext(t *testing.T, body string) (*gin.Context, *httptest.ResponseRecorder, *http.Response) {
	t.Helper()

	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, "stream-estimate-test")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}
	return c, recorder, resp
}

func sseBody(lines ...string) string {
	return strings.Join(append(lines, "", ""), "\n")
}

func TestOaiResponsesToChatStreamFallbackMatchesResponseText2Usage(t *testing.T) {
	body := sseBody(
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.reasoning_summary_text.delta","delta":"Planning"}`,
		`data: {"type":"response.reasoning_summary_text.delta","delta":" file inspection"}`,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`data: {"type":"response.output_text.delta","delta":" world"}`,
		`data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup"}}`,
		`data: {"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"q\":\"x\"}"}`,
		`data: {"type":"response.completed","response":{"status":"completed"}}`,
		`data: [DONE]`,
	)
	c, _, resp := newStreamEstimateTestContext(t, body)
	_, _, _, info := newResponsesChatTestContext(t, body, true)

	usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)

	expectedText := "Planning file inspection" + "hello world" + "lookup" + "{\"q\":\"x\"}"
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	want := service.ResponseText2Usage(c2, expectedText, info.UpstreamModelName, info.GetEstimatePromptTokens())
	require.NotNil(t, want)

	assert.Equal(t, want.PromptTokens, usage.PromptTokens)
	assert.Equal(t, want.CompletionTokens, usage.CompletionTokens)
	assert.Equal(t, want.TotalTokens, usage.TotalTokens)
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
}

func TestOaiResponsesToChatStreamKeepsValidUpstreamUsage(t *testing.T) {
	body := sseBody(
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"hello world, this text must not affect usage"}`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":11,"output_tokens":22,"total_tokens":33}}}`,
		`data: [DONE]`,
	)
	c, _, resp := newStreamEstimateTestContext(t, body)
	_, _, _, info := newResponsesChatTestContext(t, body, true)

	usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)

	assert.Equal(t, 11, usage.PromptTokens)
	assert.Equal(t, 22, usage.CompletionTokens)
	assert.Equal(t, 33, usage.TotalTokens)
	assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
}

func TestOaiResponsesToChatStreamZeroTotalFallsBackToLocalEstimate(t *testing.T) {
	body := sseBody(
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"fallback text"}`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":0,"output_tokens":0,"total_tokens":0}}}`,
		`data: [DONE]`,
	)
	c, _, resp := newStreamEstimateTestContext(t, body)
	_, _, _, info := newResponsesChatTestContext(t, body, true)

	usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)

	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	want := service.ResponseText2Usage(c2, "fallback text", info.UpstreamModelName, info.GetEstimatePromptTokens())
	assert.Equal(t, want.CompletionTokens, usage.CompletionTokens)
	assert.Equal(t, want.TotalTokens, usage.TotalTokens)
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
}

func TestOaiResponsesToChatStreamCustomToolUsage(t *testing.T) {
	const input = "*** Begin Patch\n*** Add File: README.md\n+Hello world\n*** End Patch"
	const added = `data: {"type":"response.output_item.added","output_index":0,"item":{"type":"custom_tool_call","id":"custom_1","call_id":"call_1","name":"apply_patch","input":""}}`
	const delta = `data: {"type":"response.custom_tool_call_input.delta","output_index":0,"item_id":"custom_1","delta":"*** Begin Patch\n*** Add File: README.md\n+Hello world\n*** End Patch"}`
	const done = `data: {"type":"response.custom_tool_call_input.done","output_index":0,"item_id":"custom_1","input":"*** Begin Patch\n*** Add File: README.md\n+Hello world\n*** End Patch"}`
	const item = `{"type":"custom_tool_call","id":"custom_1","call_id":"call_1","name":"apply_patch","input":"*** Begin Patch\n*** Add File: README.md\n+Hello world\n*** End Patch"}`
	for _, tc := range []struct {
		name          string
		events        []string
		expectedText  string
		reportedUsage bool
	}{
		{
			name:         "delta_and_snapshots_count_once",
			events:       []string{added, delta, done, `data: {"type":"response.output_item.done","output_index":0,"item":` + item + `}`},
			expectedText: "apply_patch" + input,
		},
		{
			name:         "input_done_without_delta",
			events:       []string{added, done},
			expectedText: "apply_patch" + input,
		},
		{
			name:         "terminal_snapshot_without_deltas",
			expectedText: "apply_patch" + input,
		},
		{
			name:         "indexed_partial_delta_then_terminal",
			events:       []string{`data: {"type":"response.custom_tool_call_input.delta","output_index":0,"item_id":"custom_1","delta":"*** Begin Patch"}`},
			expectedText: "apply_patch" + input,
		},
		{
			name:         "delta_then_terminal_without_item_metadata",
			events:       []string{delta},
			expectedText: "apply_patch" + input,
		},
		{
			name: "delta_and_done_linked_only_by_terminal",
			events: []string{
				`data: {"type":"response.custom_tool_call_input.delta","output_index":0,"delta":"*** Begin Patch"}`,
				`data: {"type":"response.custom_tool_call_input.done","item_id":"custom_1","input":"*** Begin Patch\n*** Add File: README.md\n+Hello world\n*** End Patch"}`,
			},
			expectedText: "apply_patch" + input,
		},
		{
			name:         "done_then_terminal_without_item_metadata",
			events:       []string{done},
			expectedText: "apply_patch" + input,
		},
		{
			name:          "reported_usage_remains_authoritative",
			events:        []string{added, delta, done},
			reportedUsage: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := []string{`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`}
			lines = append(lines, tc.events...)
			usageJSON := ""
			if tc.reportedUsage {
				usageJSON = `,"usage":{"input_tokens":11,"output_tokens":7,"total_tokens":18}`
			}
			lines = append(lines, `data: {"type":"response.completed","response":{"status":"completed","output":[`+item+`]`+usageJSON+`}}`, `data: [DONE]`)
			body := sseBody(lines...)
			c, recorder, resp := newStreamEstimateTestContext(t, body)
			_, _, _, info := newResponsesChatTestContext(t, body, true)
			info.SetEstimatePromptTokens(23)

			usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			wantPrompt, wantCompletion := 11, 7
			if !tc.reportedUsage {
				wantPrompt, wantCompletion = 23, tokenkit.Estimate(info.UpstreamModelName, tc.expectedText)
			}
			assert.Equal(t, wantPrompt, usage.PromptTokens)
			assert.Equal(t, wantCompletion, usage.CompletionTokens)
			assert.Equal(t, wantPrompt+wantCompletion, usage.TotalTokens)
			assert.Equal(t, !tc.reportedUsage, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
			assert.Contains(t, recorder.Body.String(), `"type":"custom"`)
			assert.NotContains(t, recorder.Body.String(), `"type":"function"`)
			assert.NotContains(t, recorder.Body.String(), "call_output_")
			assert.Contains(t, recorder.Body.String(), `"id":"call_1"`)
			assert.Equal(t, 1, strings.Count(recorder.Body.String(), "*** Begin Patch"))
			assert.Contains(t, recorder.Body.String(), `"name":"apply_patch"`)
			assert.Equal(t, 1, strings.Count(recorder.Body.String(), "Hello world"), "snapshots must not repeat delivered custom input")
		})
	}
}
