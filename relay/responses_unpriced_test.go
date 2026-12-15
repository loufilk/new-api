package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	openaichannel "github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUnpricedSuccessfulResponsesRetainsReviewDecision(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })
	for _, report := range []string{`{"total_tokens":17}`, `{"output_tokens_details":{"reasoning_tokens":5}}`} {
		for _, route := range []string{"native_json", "converted_json", "converted_stream", "converted_buffered"} {
			t.Run(route, func(t *testing.T) {
				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
				info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-test"}, RelayFormat: types.RelayFormatOpenAI, FinalRequestRelayFormat: types.RelayFormatOpenAIResponses, DisablePing: true}
				info.SetEstimatePromptTokens(99)
				raw := `{"id":"resp_1","status":"completed","output":[{"type":"custom_tool_call","id":"c","call_id":"call","name":"draft","input":"blue sky"}],"usage":` + report + "}"
				fn := openaichannel.OaiResponsesToChatHandler
				contentType := "application/json"
				switch route {
				case "converted_stream", "converted_buffered":
					contentType = "text/event-stream"
					raw = `data: {"type":"response.completed","response":` + raw + "}\n\n"
					info.IsStream = route == "converted_stream"
					if info.IsStream {
						fn = openaichannel.OaiResponsesToChatStreamHandler
					} else {
						fn = openaichannel.OaiResponsesToChatBufferedStreamHandler
					}
				case "native_json":
					info.RelayFormat = types.RelayFormatOpenAIResponses
					fn = openaichannel.OaiResponsesHandler
				}
				resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(raw))}
				usage, apiErr := fn(c, info, resp)
				require.Nil(t, apiErr)
				require.Contains(t, recorder.Body.String(), "blue sky")
				require.True(t, dto.HasOpenAIUsageTokens(usage))
				require.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
				if route == "native_json" {
					ConsumeResponsesQuota(c, info, usage)
				} else {
					require.True(t, preserveUnpricedResponseUsage(c, info, usage))
				}
				require.True(t, RequestBillingDeliveryUnknown(c))
				require.False(t, c.GetBool(requestBillingUsageObservedKey))
				require.True(t, preserveUnpricedResponseUsage(c, info, usage))
			})
		}
	}
}

func TestUnpricedResponsesGuardDoesNotReplaceOtherReceipts(t *testing.T) {
	for _, usage := range []*dto.Usage{
		nil, {}, {PromptTokens: 5}, {CompletionTokens: 4}, {InputTokens: 3, OutputTokens: 2},
		{TotalTokens: 17, BillingUsage: dto.NewOpenAIResponsesBillingUsage(&dto.Usage{InputTokens: 9, OutputTokens: 8})},
		{TotalTokens: 17, UsageSemantic: dto.BillingUsageSemanticAnthropic},
		{TotalTokens: 17, UsageSemantic: dto.BillingUsageSemanticGemini},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIResponses}
		require.False(t, preserveUnpricedResponseUsage(c, info, usage))
		require.False(t, RequestBillingDeliveryUnknown(c))
	}
}
