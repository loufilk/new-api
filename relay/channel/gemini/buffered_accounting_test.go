package gemini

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
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func bufferedGeminiFixture(w http.ResponseWriter, body string) (*gin.Context, *relaycommon.RelayInfo, *http.Response) {
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI, OriginModelName: "public", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-2.5-flash"}}
	info.SetEstimatePromptTokens(123)
	return c, info, &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestImagenQuantityUsesWrittenImages(t *testing.T) {
	for _, tc := range []struct {
		name, predictions string
		want              int
		rejected          bool
	}{
		{"partial", `[{"raiFilteredReason":"filtered"},{"bytesBase64Encoded":"aW1n"},{"bytesBase64Encoded":" " }]`, 1, false},
		{"pair", `[{"bytesBase64Encoded":"aW1n"},{"bytesBase64Encoded":"aW1nMg=="}]`, 2, false},
		{"filtered", `[{"raiFilteredReason":"filtered"}]`, 0, true},
		{"unknown", `[]`, 0, false},
		{"mixed unknown", `[{},{"raiFilteredReason":"filtered"}]`, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, info, resp := bufferedGeminiFixture(w, `{"predictions":`+tc.predictions+"}")
			info.PriceData.UsePrice = true
			info.PriceData.AddOtherRatio("n", 3)
			usage, problem := GeminiImageHandler(c, info, resp)
			if tc.want == 0 {
				require.Nil(t, usage)
				require.NotNil(t, problem)
				require.True(t, types.IsSkipRetryError(problem))
				require.False(t, c.Writer.Written())
				require.Equal(t, tc.rejected, common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection))
				require.Equal(t, !tc.rejected, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
				return
			}
			require.Nil(t, problem)
			require.Equal(t, 258*tc.want, usage.TotalTokens)
			require.Equal(t, float64(tc.want), info.PriceData.OtherRatios()["n"])
			var result dto.ImageResponse
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
			require.Len(t, result.Data, tc.want)
		})
	}
}

func TestGeminiBufferedPromptDecisionNeverEstimates(t *testing.T) {
	for _, handler := range []func(*gin.Context, *relaycommon.RelayInfo, *http.Response) (*dto.Usage, *types.NewAPIError){GeminiChatHandler, GeminiResponsesHandler, GeminiTextGenerationHandler} {
		for _, actual := range []bool{false, true} {
			body := `{"promptFeedback":{"blockReason":"SAFETY"}`
			if actual {
				body += `,"usageMetadata":{"promptTokenCount":7,"totalTokenCount":7}`
			}
			c, info, resp := bufferedGeminiFixture(httptest.NewRecorder(), body+"}")
			usage, problem := handler(c, info, resp)
			require.NotNil(t, problem)
			require.True(t, types.IsSkipRetryError(problem))
			require.Equal(t, http.StatusBadRequest, problem.StatusCode)
			require.False(t, c.Writer.Written())
			require.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
			if actual {
				require.NotNil(t, usage)
				require.Equal(t, 7, usage.PromptTokens)
				require.True(t, common.GetContextKeyBool(c, constant.ContextKeyResponsesPartialUsage))
			} else {
				require.Nil(t, usage)
			}
		}
	}
}

func TestGeminiBufferedFailureRetainsOnlyReceipt(t *testing.T) {
	for _, failure := range []string{"write", "short_write", "flush"} {
		for _, actual := range []bool{false, true} {
			w := &geminiDeliveryFailureWriter{ResponseRecorder: httptest.NewRecorder(), match: "sample", mode: failure}
			body := `{"candidates":[{"content":{"role":"model","parts":[{"text":"sample"}]},"finishReason":"STOP"}]`
			if actual {
				body += `,"usageMetadata":{"promptTokenCount":7,"candidatesTokenCount":2,"totalTokenCount":9}`
			}
			c, info, resp := bufferedGeminiFixture(w, body+"}")
			usage, problem := GeminiChatHandler(c, info, resp)
			require.NotNil(t, problem)
			require.Equal(t, service.ClientGoneErrorCode, problem.GetErrorCode())
			require.True(t, types.IsSkipRetryError(problem))
			if actual {
				require.NotNil(t, usage)
				require.Equal(t, 9, usage.TotalTokens)
			} else {
				require.Nil(t, usage)
				require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
			}
		}
	}
}

func TestGeminiLocalMediaAndTextAreAdditive(t *testing.T) {
	c, info, _ := bufferedGeminiFixture(httptest.NewRecorder(), "")
	var resp dto.GeminiChatResponse
	require.NoError(t, common.Unmarshal([]byte(`{"candidates":[{"content":{"parts":[{"text":"sample"},{"inlineData":{"mimeType":"image/png","data":"aW1n"}}]}}]}`), &resp))
	text := service.ResponseText2Usage(c, "sample", info.OriginModelName, 123)
	result := buildUsageFromGeminiResponse(c, info, &resp)
	require.Equal(t, 1400+text.CompletionTokens, result.CompletionTokens)
	canonical, ok := result.BillingUsage.CanonicalUsage()
	require.True(t, ok)
	require.Equal(t, result.CompletionTokens, canonical.CompletionTokens)
}
