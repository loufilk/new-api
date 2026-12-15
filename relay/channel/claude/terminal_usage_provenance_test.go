package claude

import (
	"context"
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
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeTerminalUsageProvenance(t *testing.T) {
	previous := constant.StreamingTimeout
	constant.StreamingTimeout = 10
	t.Cleanup(func() { constant.StreamingTimeout = previous })
	start := `{"type":"message_start","message":{"id":"msg-1","role":"assistant","model":"claude-opus-4-8","content":[],"usage":{"input_tokens":11,"output_tokens":1}}}`
	startZero := strings.Replace(start, `"output_tokens":1`, `"output_tokens":0`, 1)
	startBlock := `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`
	content := `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"fixture output"}}`
	endBlock := `{"type":"content_block_stop","index":0}`
	stop := `{"type":"message_stop"}`
	missing := `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`
	missingOutput := `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":11}}`
	explicit := `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`
	zero := `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`
	providerError := `{"type":"error","error":{"type":"overloaded_error","message":"fixture overload"}}`
	for _, format := range []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAI, types.RelayFormatOpenAIResponses} {
		for _, tc := range []struct {
			name                            string
			events                          []string
			wantOutput                      int
			failed, incomplete, unconfirmed bool
		}{
			{"completed missing usage", []string{start, startBlock, content, endBlock, missing, stop}, 1, false, false, true},
			{"completed missing output", []string{start, startBlock, content, endBlock, missingOutput, stop}, 1, false, false, true},
			{"completed explicit usage", []string{start, startBlock, content, endBlock, explicit, stop}, 7, false, false, false},
			{"start EOF", []string{startZero}, 0, true, true, false},
			{"start error", []string{startZero, providerError}, 0, true, true, false},
			{"stop reason no output", []string{startZero, missingOutput}, 0, true, true, false},
			{"explicit zero terminal", []string{startZero, zero}, 0, true, false, false},
			{"pre-generation error", []string{providerError}, -1, true, false, false},
			{"partial output error", []string{startZero, startBlock, content, providerError}, 0, true, true, false},
			{"measured output error", []string{startZero, startBlock, content, endBlock, explicit, providerError}, 7, true, false, false},
		} {
			t.Run(string(format)+"/"+tc.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
				info := &relaycommon.RelayInfo{OriginModelName: "public-alias", RelayFormat: format, IsStream: true, DisablePing: true, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-opus-4-8"}}
				info.SetEstimatePromptTokens(1200)
				wire := "data: " + strings.Join(tc.events, "\n\ndata: ") + "\n\n"
				resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(wire))}
				handler := ClaudeStreamHandler
				if format == types.RelayFormatOpenAIResponses {
					handler = ClaudeResponsesStreamHandler
				}
				usage, apiErr := handler(c, resp, info)
				if tc.failed {
					require.NotNil(t, apiErr)
					assert.Equal(t, tc.wantOutput >= 0, types.IsSkipRetryError(apiErr), "a rejection before generation leaves normal channel retry available")
					assert.True(t, info.StreamStatus.ResponseFailed())
					assert.NotContains(t, rec.Body.String(), "[DONE]")
					assert.NotContains(t, rec.Body.String(), "event: message_stop")
					assert.NotContains(t, rec.Body.String(), "event: response.completed")
					if strings.Contains(wire, "fixture output") && format == types.RelayFormatOpenAIResponses {
						assert.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed\n"))
					} else if strings.Contains(wire, "fixture output") {
						assert.Equal(t, 1, strings.Count(rec.Body.String(), `"error":`))
					}
				} else {
					require.Nil(t, apiErr)
					assert.Equal(t, string(relaycommon.ResponseOutcomeCompleted), info.StreamStatus.ResponseOutcome())
					assert.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
				}
				assert.Equal(t, tc.unconfirmed, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageUnconfirmed))
				assert.Equal(t, tc.incomplete, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
				if tc.wantOutput < 0 {
					assert.Nil(t, usage)
					assert.False(t, c.Writer.Written())
					return
				}
				require.NotNil(t, usage)
				canonical, ok := usage.BillingUsage.CanonicalUsage()
				require.True(t, ok)
				assert.Equal(t, 11, canonical.PromptTokens)
				assert.Equal(t, tc.wantOutput, canonical.CompletionTokens)
				if !tc.failed {
					assert.False(t, usage.BillingUsage.Estimated, "the existing canonical classification is unchanged")
				}
			})
		}
	}
}

func TestClaudeStartOnlyCancellationKeepsUnknownWithoutErrorWrite(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	ctx, cancel := context.WithCancel(context.Background())
	c.Request = httptest.NewRequest(http.MethodPost, "/test", nil).WithContext(ctx)
	info := &relaycommon.RelayInfo{IsStream: true, RelayFormat: types.RelayFormatClaude, StreamStatus: relaycommon.NewStreamStatus()}
	observed := &ClaudeResponseInfo{Usage: &dto.Usage{}}
	require.True(t, FormatClaudeResponseInfo(&dto.ClaudeResponse{Type: "message_start", Message: &dto.ClaudeMediaMessage{Usage: &dto.ClaudeUsage{InputTokens: 11}}}, nil, observed))
	cancel()
	usage, apiErr := FailStream(c, info, observed, service.NewRelayClientGoneError(context.Canceled))
	require.NotNil(t, apiErr)
	assert.Equal(t, service.ClientGoneErrorCode, apiErr.GetErrorCode())
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
	require.NotNil(t, usage)
	assert.Equal(t, 11, usage.PromptTokens)
	assert.Zero(t, recorder.Body.Len())
}
