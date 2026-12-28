package openai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func responsesStreamFixture(t *testing.T, reader io.Reader) (*gin.Context, *httptest.ResponseRecorder, *relaycommon.RelayInfo, *http.Response) {
	t.Helper()
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(common.RequestIdKey, "responses-stream-regression")
	info := &relaycommon.RelayInfo{
		IsStream: true, DisablePing: true, StartTime: time.Now(),
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "grok-4.6"},
	}
	resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(reader), Header: http.Header{"Content-Type": {"text/event-stream"}}}
	return c, w, info, resp
}

func responsesStreamEvents(t *testing.T, body string) []dto.ResponsesStreamResponse {
	t.Helper()
	var events []dto.ResponsesStreamResponse
	for _, frame := range strings.Split(strings.TrimSuffix(body, "\n\n"), "\n\n") {
		lines := strings.Split(frame, "\n")
		require.Len(t, lines, 2, "all output must be framed SSE, not a JSON HTTP error: %q", frame)
		require.True(t, strings.HasPrefix(lines[1], "data: "))
		var event dto.ResponsesStreamResponse
		require.NoError(t, common.UnmarshalJsonStr(strings.TrimPrefix(lines[1], "data: "), &event))
		assert.Equal(t, "event: "+event.Type, lines[0])
		events = append(events, event)
	}
	return events
}

func TestOaiResponsesStreamHandlerReportsUpstreamFailure(t *testing.T) {
	cases := []struct {
		name, event, message, code, clientMessage string
		wantEvents                                int
	}{
		{"grok model error with null code", `{"code":null,"message":"Internal server error from model.","param":null,"type":"error"}`, "Internal server error from model.", "server_error", "Internal server error from model. (request id: responses-stream-regression)", 2},
		{"provider error code", `{"type":"error","code":"rate_limit_exceeded","message":"Slow down"}`, "Slow down", "rate_limit_exceeded", "Slow down (request id: responses-stream-regression)", 2},
		{"native failed without error type", `{"type":"response.failed","response":{"id":"resp_failed","status":"failed","error":{"code":"server_error","message":"Generation failed"}}}`, "Generation failed", "server_error", "Generation failed (request id: responses-stream-regression)", 1},
		{"response error", `{"type":"response.error","message":"Generation failed"}`, "Generation failed", "server_error", "Generation failed (request id: responses-stream-regression)", 2},
		{"transport details", `{"type":"response.failed","response":{"status":"failed","error":{"code":"server_error","message":"dial tcp 192.0.2.24:8443: i/o timeout","metadata":{"provider":"unknown-merchant"}}}}`, "dial tcp 192.0.2.24:8443: i/o timeout", "server_error", "Network connection failed or server not responding (request id: responses-stream-regression)", 1},
		{"cancelled response", `{"type":"response.cancelled","response":{"status":"cancelled"}}`, "upstream response stream failed: response.cancelled", "server_error", "", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, w, info, resp := responsesStreamFixture(t, strings.NewReader("data: "+tc.event+"\n\n"))
			info.SetEstimatePromptTokens(8)
			usage, apiErr := OaiResponsesStreamHandler(c, info, resp)
			require.NotNil(t, apiErr)
			assert.Equal(t, tc.message, apiErr.Error(), "the internal error keeps upstream diagnostics for retries and admin logs")
			assert.Equal(t, types.ErrorCode(tc.code), apiErr.GetErrorCode())
			assert.True(t, types.IsSkipRetryError(apiErr))
			assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyResponsesStreamErrorHandled))
			assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
			require.NotNil(t, info.StreamStatus)
			assert.True(t, info.StreamStatus.HasErrors())
			assert.Nil(t, usage, "an explicit failure without output must remain refundable even under fixed request pricing")
			assert.Equal(t, 1, info.ReceivedResponseCount)
			assert.NotContains(t, w.Body.String(), "event: response.completed")
			events := responsesStreamEvents(t, w.Body.String())
			require.Len(t, events, tc.wantEvents)
			assert.NotContains(t, w.Body.String(), "192.0.2.24")
			assert.NotContains(t, w.Body.String(), "unknown-merchant")
			if tc.clientMessage != "" {
				assert.Equal(t, tc.wantEvents, strings.Count(w.Body.String(), tc.clientMessage), "each error event carries the diagnostic and exactly one local ID")
			}
			if tc.wantEvents == 2 {
				last := events[1]
				assert.Equal(t, "response.failed", last.Type)
				require.NotNil(t, last.Response)
				assert.JSONEq(t, `"failed"`, string(last.Response.Status))
				require.NotNil(t, last.Response.GetOpenAIError())
				assert.Equal(t, tc.clientMessage, last.Response.GetOpenAIError().Message)
			} else if tc.clientMessage == "" {
				assert.Equal(t, "response.cancelled", events[0].Type)
				assert.Equal(t, relaycommon.ResponseOutcomeCancelled, info.StreamStatus.OutcomeSnapshot().Response)
			} else {
				assert.Equal(t, "response.failed", events[0].Type)
			}
		})
	}
}

func TestOaiResponsesStreamHandlerRejectsFailedResponseStatus(t *testing.T) {
	for _, eventType := range []string{"response.done", "response.completed"} {
		for _, status := range []string{"failed", "error", "cancelled", "canceled"} {
			t.Run(eventType+"/"+status, func(t *testing.T) {
				body := `data: {"type":"` + eventType + `","response":{"id":"resp_failed","status":"` + status + `","error":{"code":"server_error","message":"Generation failed"}}}` + "\n\n"
				c, w, info, resp := responsesStreamFixture(t, strings.NewReader(body))
				info.SetEstimatePromptTokens(8)

				usage, apiErr := OaiResponsesStreamHandler(c, info, resp)

				require.NotNil(t, apiErr, "a terminal event name must not override its failed response status")
				assert.True(t, types.IsSkipRetryError(apiErr))
				assert.Nil(t, usage)
				assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyResponsesStreamErrorHandled))
				assert.NotContains(t, w.Body.String(), "event: response.completed")
				assert.NotContains(t, w.Body.String(), "event: response.done")
				events := responsesStreamEvents(t, w.Body.String())
				require.Len(t, events, 1, "emit one truthful terminal, not a successful terminal followed by an error")
				wantType := "response.failed"
				if status == "cancelled" || status == "canceled" {
					wantType = "response.cancelled"
				}
				assert.Equal(t, wantType, events[0].Type)
				assert.Contains(t, w.Body.String(), "Generation failed (request id: responses-stream-regression)")
			})
		}
	}
}

func TestOaiResponsesStreamHandlerPreservesNativeMissingUsagePolicy(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		wantError  bool
	}{
		{"successful terminal without usage", `data: {"type":"response.completed","response":{"id":"resp_ok","object":"response","status":"completed","output":[]}}`, false},
		{"terminal without response object", `data: {"type":"response.completed"}`, true},
		{"created only then disconnect", `data: {"type":"response.created","response":{"status":"in_progress"}}`, true},
		{"created then bare Chat DONE", `data: {"type":"response.created","response":{"status":"in_progress"}}` + "\n\ndata: [DONE]", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, info, resp := responsesStreamFixture(t, strings.NewReader(tc.body+"\n\n"))
			info.SetEstimatePromptTokens(8)
			usage, apiErr := OaiResponsesStreamHandler(c, info, resp)
			assert.Equal(t, tc.wantError, apiErr != nil)
			if tc.wantError {
				assert.Nil(t, usage, "a prelude without a native terminal must retain unknown usage, not an estimated prompt charge")
				assert.Equal(t, relaycommon.ResponseOutcomeUnknown, info.StreamStatus.OutcomeSnapshot().Response)
				assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
				return
			}
			require.NotNil(t, usage, "a genuine successful terminal retains the existing missing-usage estimation policy")
			assert.Equal(t, 8, usage.PromptTokens)
			assert.Zero(t, usage.CompletionTokens)
		})
	}
}

func TestOaiResponsesHandlerDistinguishesTerminalFromPending(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		wantError  bool
		wantTotal  int
	}{
		{"completed", `{"id":"resp_ok","status":"completed","output":[]}`, false, 0},
		{"incomplete", `{"id":"resp_partial","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`, false, 5},
		{"pending", `{"id":"resp_pending","status":"in_progress","output":[]}`, true, 0},
		{"pending with observed usage", `{"id":"resp_pending","status":"in_progress","output":[],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`, true, 5},
		{"missing response object", `{}`, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w, info, resp := responsesStreamFixture(t, strings.NewReader(tc.body))
			info.IsStream = false
			info.SetEstimatePromptTokens(8)
			usage, apiErr := OaiResponsesHandler(c, info, resp)
			if tc.wantError {
				require.NotNil(t, apiErr)
				assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
				assert.True(t, types.IsSkipRetryError(apiErr))
				assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
				assert.Equal(t, relaycommon.ResponseOutcomeUnknown, info.StreamStatus.OutcomeSnapshot().Response)
				assert.Empty(t, w.Body.String())
				assert.Equal(t, tc.wantTotal != 0, common.GetContextKeyBool(c, constant.ContextKeyResponsesPartialUsage))
				if tc.wantTotal == 0 {
					assert.Nil(t, usage)
					return
				}
			} else {
				require.Nil(t, apiErr)
				assert.JSONEq(t, tc.body, w.Body.String())
			}
			require.NotNil(t, usage)
			assert.Equal(t, tc.wantTotal, usage.TotalTokens)
		})
	}
}

func TestOaiResponsesStreamHandlerPreservesMeasuredIncompleteOutcome(t *testing.T) {
	// Compatible relays may call the terminal "done" for both incomplete
	// and completed work. The nested native outcome remains authoritative.
	body := `data: {"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}` + "\n\n" +
		`data: {"type":"response.done","response":{"id":"resp_1","status":"incomplete","output":[],"incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}}` + "\n\n"
	c, w, info, resp := responsesStreamFixture(t, strings.NewReader(body))
	usage, apiErr := OaiResponsesStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 5, usage.TotalTokens)
	assert.Equal(t, relaycommon.ResponseOutcomeIncomplete, info.StreamStatus.OutcomeSnapshot().Response)
	events := responsesStreamEvents(t, w.Body.String())
	require.Len(t, events, 2)
	assert.Equal(t, "response.incomplete", events[1].Type)
}

func TestOaiResponsesHandlerRejectsNativeFailure(t *testing.T) {
	for _, status := range []string{"failed", "error", "cancelled", "canceled"} {
		for _, withUsage := range []bool{false, true} {
			name := status + "/empty"
			body := `{"id":"resp_failed","status":"` + status + `","error":{"code":"server_error","message":"private provider failure"},"output":[]}`
			if withUsage {
				name = status + "/partial"
				body = `{"id":"resp_failed","status":"` + status + `","error":{"code":"server_error","message":"private provider failure"},"usage":{"input_tokens":8,"output_tokens":2,"total_tokens":10},"output":[]}`
			}
			t.Run(name, func(t *testing.T) {
				c, w, info, resp := responsesStreamFixture(t, strings.NewReader(body))
				info.IsStream = false
				info.SetEstimatePromptTokens(8)
				usage, apiErr := OaiResponsesHandler(c, info, resp)
				require.NotNil(t, apiErr, "HTTP 200 and an omitted error.type must not turn a failed response into success")
				assert.Equal(t, http.StatusBadGateway, apiErr.StatusCode)
				assert.True(t, types.IsSkipRetryError(apiErr))
				assert.Empty(t, w.Body.String(), "leave one sanitized error response to the outer HTTP controller")
				if withUsage {
					require.NotNil(t, usage)
					assert.Equal(t, 10, usage.TotalTokens)
				} else {
					assert.Nil(t, usage)
				}
			})
		}
	}
}

type responsesReadError struct{ err error }

func (r responsesReadError) Read([]byte) (int, error) { return 0, r.err }

func TestOaiResponsesStreamHandlerRejectsMissingTerminal(t *testing.T) {
	created := "data: {\"type\":\"response.created\",\"sequence_number\":7,\"response\":{\"id\":\"resp_original\",\"created_at\":123,\"model\":\"grok-4.6\",\"status\":\"in_progress\"}}\n\n"
	partialTool := "data: {\"type\":\"response.function_call_arguments.delta\",\"sequence_number\":8,\"delta\":\"{\\\"path\\\":\"}\n\n"
	cases := []struct {
		name string
		tail io.Reader
	}{
		{"EOF after a partial tool argument", strings.NewReader("")},
		{"DONE without a Responses terminal", strings.NewReader("data: [DONE]\n\n")},
		{"malformed terminal JSON", strings.NewReader("data: {\"type\":\"response.completed\"\n\n")},
		{"socket read error", responsesReadError{io.ErrUnexpectedEOF}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, w, info, resp := responsesStreamFixture(t, io.MultiReader(strings.NewReader(created+partialTool), tc.tail))
			_, apiErr := OaiResponsesStreamHandler(c, info, resp)
			require.NotNil(t, apiErr)
			assert.True(t, info.StreamStatus.HasErrors())
			assert.True(t, types.IsSkipRetryError(apiErr))
			assert.NotContains(t, w.Body.String(), "event: response.completed")
			assert.NotContains(t, w.Body.String(), "event: response.function_call_arguments.done")
			events := responsesStreamEvents(t, w.Body.String())
			require.Len(t, events, 3)
			last := events[2]
			assert.Equal(t, "response.failed", last.Type)
			require.NotNil(t, last.SequenceNumber)
			assert.Equal(t, 9, *last.SequenceNumber)
			require.NotNil(t, last.Response)
			assert.Equal(t, "resp_original", last.Response.ID)
			assert.Equal(t, dto.IntValue(123), last.Response.CreatedAt)
			assert.Equal(t, "server_error", last.Response.GetOpenAIError().Code)
			assert.Empty(t, last.Response.Output, "do not mark partial tool arguments as a complete output")
		})
	}
}

func TestOaiResponsesStreamHandlerStopsAtTerminalWithoutWaitingForEOF(t *testing.T) {
	for _, kind := range []string{"response.completed", "response.incomplete"} {
		t.Run(kind, func(t *testing.T) {
			pr, pw := io.Pipe()
			t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
			c, w, info, resp := responsesStreamFixture(t, pr)
			resp.Body = pr
			status := strings.TrimPrefix(kind, "response.")
			body := `data: {"type":"` + kind + `","response":{"status":"` + status + `","usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}}` + "\n\n"
			writeDone := make(chan error, 1)
			go func() { _, err := io.WriteString(pw, body); writeDone <- err }()
			usage, apiErr := OaiResponsesStreamHandler(c, info, resp)
			require.Nil(t, apiErr)
			require.NoError(t, <-writeDone)
			assert.Equal(t, 5, usage.TotalTokens)
			assert.Equal(t, 3, usage.PromptTokens)
			assert.Equal(t, 2, usage.CompletionTokens)
			assert.False(t, info.StreamStatus.HasErrors())
			events := responsesStreamEvents(t, w.Body.String())
			require.Len(t, events, 1)
			assert.Equal(t, kind, events[0].Type)
		})
	}
}

func TestOaiResponsesStreamHandlerTimeoutSendsFailure(t *testing.T) {
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
	c, w, info, resp := responsesStreamFixture(t, pr)
	constant.StreamingTimeout = 1
	resp.Body = pr
	_, apiErr := OaiResponsesStreamHandler(c, info, resp)
	require.NotNil(t, apiErr)
	assert.Equal(t, http.StatusGatewayTimeout, apiErr.StatusCode)
	assert.Equal(t, relaycommon.StreamEndReasonTimeout, info.StreamStatus.EndReason)
	events := responsesStreamEvents(t, w.Body.String())
	require.Len(t, events, 1)
	assert.Equal(t, "response.failed", events[0].Type)
}

func TestOaiResponsesStreamHandlerDoesNotWriteAfterClientCancellation(t *testing.T) {
	c, w, info, resp := responsesStreamFixture(t, strings.NewReader(""))
	ctx, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(ctx)
	cancel()
	_, apiErr := OaiResponsesStreamHandler(c, info, resp)
	require.NotNil(t, apiErr)
	assert.ErrorIs(t, apiErr, context.Canceled)
	assert.Empty(t, w.Body.String())
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyResponsesStreamErrorHandled))
}

type responsesBrokenWriter struct {
	header http.Header
	writes int
	err    error
}

func (w *responsesBrokenWriter) Header() http.Header { return w.header }
func (w *responsesBrokenWriter) WriteHeader(int)     {}
func (w *responsesBrokenWriter) Flush()              {}
func (w *responsesBrokenWriter) Write([]byte) (int, error) {
	w.writes++
	return 0, w.err
}

func TestOaiResponsesStreamHandlerPropagatesClientWriteFailure(t *testing.T) {
	for _, writeErr := range []error{errors.New("client write failed"), nil} {
		c, _, info, resp := responsesStreamFixture(t, strings.NewReader(`data: {"type":"response.completed","response":{"id":"resp_ok","status":"completed","output":[]}}`+"\n\n"))
		broken := &responsesBrokenWriter{header: make(http.Header), err: writeErr}
		writerContext, _ := gin.CreateTestContext(broken)
		c.Writer = writerContext.Writer
		_, apiErr := OaiResponsesStreamHandler(c, info, resp)
		require.NotNil(t, apiErr)
		if writeErr == nil {
			assert.ErrorIs(t, apiErr, io.ErrShortWrite)
		} else {
			assert.ErrorIs(t, apiErr, writeErr)
		}
		assert.Equal(t, 1, broken.writes, "do not try to append failure events to an already broken writer")
		assert.True(t, info.StreamStatus.HasErrors())
	}
}

type responsesFlushErrorWriter struct {
	*httptest.ResponseRecorder
	err error
}

func (w *responsesFlushErrorWriter) FlushError() error { return w.err }

func TestOaiResponsesStreamHandlerPropagatesClientFlushFailure(t *testing.T) {
	c, _, info, resp := responsesStreamFixture(t, strings.NewReader(`data: {"type":"response.completed","response":{"id":"resp_ok","status":"completed","output":[]}}`+"\n\n"))
	broken := &responsesFlushErrorWriter{ResponseRecorder: httptest.NewRecorder(), err: errors.New("socket flush failed")}
	writerContext, _ := gin.CreateTestContext(broken)
	c.Writer = writerContext.Writer
	_, apiErr := OaiResponsesStreamHandler(c, info, resp)
	require.NotNil(t, apiErr)
	assert.ErrorIs(t, apiErr, broken.err)
	assert.True(t, info.StreamStatus.HasErrors())
	assert.NotContains(t, broken.Body.String(), "event: response.failed", "the socket already failed while flushing")
}

func TestResponsesFirstOutputExcludesLifecycleEvents(t *testing.T) {
	const meta = `data: {"type":"response.created","response":{"id":"resp_metric","status":"in_progress"}}` + "\n\n" +
		`data: {"type":"response.in_progress","response":{"id":"resp_metric","status":"in_progress"}}` + "\n\n"
	const complete = `data: {"type":"response.completed","response":{"id":"resp_metric","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}` + "\n\n"
	for _, tc := range []struct {
		name, extra string
		want        bool
	}{
		{"metadata and terminal only", "", false},
		{"empty message placeholders", `data: {"type":"response.output_item.added","item":{"type":"message","content":[]}}` + "\n\n" + `data: {"type":"response.content_part.added","part":{"type":"output_text","text":""}}` + "\n\n", false},
		{"function call starts output", `data: {"type":"response.output_item.added","item":{"type":"function_call","name":"local","call_id":"abc"}}` + "\n\n", true},
		{"text", `data: {"type":"response.output_text.delta","delta":"visible"}` + "\n\n", true},
		{"tool", `data: {"type":"response.function_call_arguments.delta","delta":"{}"}` + "\n\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, fixture, resp := responsesStreamFixture(t, strings.NewReader(meta+tc.extra+complete))
			info, err := relaycommon.GenRelayInfo(c, types.RelayFormatOpenAIResponses, &dto.OpenAIResponsesRequest{Model: "public-model"}, nil)
			require.NoError(t, err)
			info.ChannelMeta = fixture.ChannelMeta
			info.IsStream = true
			info.DisablePing = true
			_, apiErr := OaiResponsesStreamHandler(c, info, resp)
			require.Nil(t, apiErr)
			assert.False(t, info.FirstUpstreamEventTime.IsZero())
			assert.Equal(t, tc.want, info.HasSendResponse())
			assert.Equal(t, !tc.want, info.IsFirstResponsePending())
		})
	}
}
