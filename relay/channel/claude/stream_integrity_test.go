package claude

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeStreamRequiresMessageStop(t *testing.T) {
	previousTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 10
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })
	for _, format := range []types.RelayFormat{types.RelayFormatOpenAIResponses, types.RelayFormatOpenAI, types.RelayFormatClaude} {
		t.Run(string(format), func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			info := &relaycommon.RelayInfo{OriginModelName: "alias", RelayFormat: format, IsStream: true, DisablePing: true, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "provider"}}
			wire := "data: " + `{"type":"message_start","message":{"id":"msg1","model":"provider","role":"assistant","content":[],"usage":{"input_tokens":2}}}` + "\n\ndata: " + `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}` + "\n\n"
			resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(wire))}
			handler := ClaudeResponsesStreamHandler
			if format != types.RelayFormatOpenAIResponses {
				handler = ClaudeStreamHandler
			}
			usage, apiErr := handler(c, resp, info)
			require.NotNil(t, apiErr)
			assert.True(t, types.IsSkipRetryError(apiErr))
			require.NotNil(t, usage)
			assert.Equal(t, 5, usage.TotalTokens)
			assert.NotContains(t, rec.Body.String(), "response.completed")
			assert.NotContains(t, rec.Body.String(), "[DONE]")
			if format == types.RelayFormatOpenAIResponses {
				assert.Contains(t, rec.Body.String(), "event: response.failed")
			} else {
				assert.Contains(t, rec.Body.String(), `"error"`)
			}
		})
	}
}

func TestClaudeBufferFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		body                   io.Reader
		read, decode, rejected bool
	}{
		{"failed_read", iotest.ErrReader(io.ErrUnexpectedEOF), true, false, false},
		{"bad_json", strings.NewReader("{"), false, true, false},
		{"explicit_error", strings.NewReader(`{"type":"error","error":{"type":"overloaded_error","message":"temporary"}}`), false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatClaude, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "provider"}}
			_, apiErr := ClaudeHandler(c, &http.Response{StatusCode: 200, Body: io.NopCloser(tc.body)}, info)
			require.NotNil(t, apiErr)
			assert.Equal(t, tc.read, apiErr.GetErrorCode() == types.ErrorCodeReadResponseBodyFailed)
			assert.Equal(t, tc.decode, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseDecodeFailed))
			assert.Equal(t, tc.rejected, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
		})
	}
}

func TestClaudeSDKSourceErrorAndDisconnectBeatCompletion(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	info := &relaycommon.RelayInfo{StreamStatus: relaycommon.NewStreamStatus()}
	info.StreamStatus.MarkCompleted()
	require.Nil(t, StreamTerminalError(c, info, nil))
	require.NotNil(t, StreamTerminalError(c, info, io.ErrUnexpectedEOF))
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, errors.New("downstream closed"))
	require.Equal(t, service.ClientGoneErrorCode, StreamTerminalError(c, info, nil).GetErrorCode())
}

func TestSpeedClaudeInterruptedInputIsMeasured(t *testing.T) {
	previousTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 10
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx, err := common.PinRequestBillingMode(t.Context(), common.RequestBillingModeSnapshot{Mode: common.BillingModeSpeedFirst})
	require.NoError(t, err)
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/messages", nil)
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatClaude, IsStream: true, DisablePing: true, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "provider"}}
	info.SetEstimatePromptTokens(99)
	wire := "data: " + `{"type":"message_start","message":{"id":"msg1","model":"provider","role":"assistant","content":[],"usage":{"input_tokens":7,"cache_read_input_tokens":3}}}` + "\n\ndata: " + `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"partial output"}}` + "\n\n"
	usage, apiErr := ClaudeStreamHandler(c, &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(wire))}, info)
	require.NotNil(t, apiErr)
	require.NotNil(t, usage)
	assert.True(t, info.BillingOutputObserved)
	require.NotNil(t, usage.BillingUsage)
	assert.False(t, usage.BillingUsage.Estimated)
	assert.Equal(t, 7, usage.PromptTokens)
	assert.Equal(t, 3, usage.PromptTokensDetails.CachedTokens)
	assert.Zero(t, usage.CompletionTokens)
}

type failedClaudeWrite struct{ gin.ResponseWriter }

func (failedClaudeWrite) WriteString(string) (int, error) { return 0, io.ErrClosedPipe }
func (failedClaudeWrite) Write([]byte) (int, error)       { return 0, io.ErrClosedPipe }

func TestClaudeStreamDeliveryMetering(t *testing.T) {
	for _, frame := range []string{
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"not delivered"}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","name":"not_delivered","id":"t1","input":{}}}`,
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		c.Writer = failedClaudeWrite{c.Writer}
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}, StreamStatus: relaycommon.NewStreamStatus(), RelayFormat: types.RelayFormatClaude, IsStream: true}
		observed := &ClaudeResponseInfo{}
		failure := HandleStreamResponseData(c, info, observed, frame)
		require.NotNil(t, failure)
		require.Equal(t, service.ClientGoneErrorCode, failure.GetErrorCode())
		require.Empty(t, observed.ResponseText.String())
		require.Zero(t, observed.ToolUseCount)
	}
}

func TestClaudeGeminiBufferedToolDeliveryMetering(t *testing.T) {
	operation_setting.SetToolPriceForTest("buffered_lookup", 2)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest("buffered_lookup") })
	for _, tc := range []struct {
		name       string
		finalDelta string
		wantTokens int
		failWrite  bool
	}{
		{name: "measured usage", finalDelta: `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":20}}`, wantTokens: 20},
		{name: "missing output usage", finalDelta: `{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`},
		{name: "flush at message stop"},
		{name: "failed tool write", finalDelta: `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":20}}`, failWrite: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/claude:streamGenerateContent", nil)
			info := &relaycommon.RelayInfo{
				OriginModelName: "claude-sonnet-4-5", RelayFormat: types.RelayFormatGemini,
				IsStream: true, StreamStatus: relaycommon.NewStreamStatus(),
				ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-sonnet-4-5"},
			}
			observed := &ClaudeResponseInfo{Usage: &dto.Usage{}}
			for _, frame := range []string{
				`{"type":"message_start","message":{"id":"msg1","model":"claude-sonnet-4-5","role":"assistant","content":[],"usage":{"input_tokens":10,"output_tokens":0}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call1","name":"buffered_lookup","input":{}}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"key\":\"value\"}"}}`,
				`{"type":"content_block_stop","index":0}`,
			} {
				require.Nil(t, HandleStreamResponseData(c, info, observed, frame))
			}
			assert.NotContains(t, rec.Body.String(), "functionCall")
			assert.Empty(t, observed.ResponseText.String())
			assert.Zero(t, observed.ToolUseCount)
			assert.Nil(t, info.ResponsesUsageInfo)

			if tc.failWrite {
				c.Writer = failedClaudeWrite{c.Writer}
				failure := HandleStreamResponseData(c, info, observed, tc.finalDelta)
				require.NotNil(t, failure)
				assert.Equal(t, service.ClientGoneErrorCode, failure.GetErrorCode())
				assert.Empty(t, observed.ResponseText.String())
				assert.Zero(t, observed.ToolUseCount)
				assert.Nil(t, info.ResponsesUsageInfo)
				return
			}
			if tc.finalDelta != "" {
				require.Nil(t, HandleStreamResponseData(c, info, observed, tc.finalDelta))
			}
			require.Nil(t, HandleStreamResponseData(c, info, observed, `{"type":"message_stop"}`))
			HandleStreamFinalResponse(c, info, observed)

			assert.Contains(t, rec.Body.String(), `"functionCall":{"id":"call1","name":"buffered_lookup","args":{"key":"value"}}`)
			assert.Equal(t, `buffered_lookup{"key":"value"}`, observed.ResponseText.String())
			assert.Equal(t, 1, observed.ToolUseCount)
			require.NotNil(t, info.ResponsesUsageInfo)
			require.Contains(t, info.ResponsesUsageInfo.BuiltInTools, "buffered_lookup")
			assert.Equal(t, 1, info.ResponsesUsageInfo.BuiltInTools["buffered_lookup"].CallCount)
			assert.Equal(t, 10, observed.Usage.PromptTokens)
			if tc.wantTokens > 0 {
				assert.Equal(t, tc.wantTokens, observed.Usage.CompletionTokens)
				assert.True(t, observed.FinalOutputUsageReported)
			} else {
				assert.Greater(t, observed.Usage.CompletionTokens, 40, "delivered tool name and JSON add to the per-call output overhead")
			}
		})
	}
}

func TestClaudeGeminiBufferedToolNotMeteredWithUnrelatedText(t *testing.T) {
	operation_setting.SetToolPriceForTest("pending_lookup", 2)
	t.Cleanup(func() { operation_setting.DeleteToolPriceForTest("pending_lookup") })
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/claude:streamGenerateContent", nil)
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatGemini, IsStream: true,
		StreamStatus: relaycommon.NewStreamStatus(), ChannelMeta: &relaycommon.ChannelMeta{},
	}
	observed := &ClaudeResponseInfo{Usage: &dto.Usage{}}
	for _, frame := range []string{
		`{"type":"message_start","message":{"id":"msg1","model":"claude-sonnet-4-5","role":"assistant","content":[],"usage":{"input_tokens":10}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call1","name":"pending_lookup","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"key\":\"value\"}"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"delivered text"}}`,
	} {
		require.Nil(t, HandleStreamResponseData(c, info, observed, frame))
	}
	assert.Contains(t, rec.Body.String(), "delivered text")
	assert.NotContains(t, rec.Body.String(), "functionCall")
	assert.Equal(t, "delivered text", observed.ResponseText.String())
	assert.Zero(t, observed.ToolUseCount)
	assert.Nil(t, info.ResponsesUsageInfo)
}

func TestClaudeStreamFirstRejectionCanUseNormalRouting(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}, StreamStatus: relaycommon.NewStreamStatus(), RelayFormat: types.RelayFormatClaude, IsStream: true}
	observed := &ClaudeResponseInfo{}
	err := HandleStreamResponseData(c, info, observed, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`)
	require.NotNil(t, err)
	require.True(t, canReturnClaudeFailure(c, info, observed, err))
	_, returned := FailStream(c, info, observed, err)
	require.Same(t, err, returned)
	require.False(t, c.Writer.Written())
	_, _ = c.Writer.Write([]byte("data: hello\n\n"))
	require.False(t, canReturnClaudeFailure(c, info, observed, err))
}
