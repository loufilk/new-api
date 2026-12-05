package gemini

import (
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

func TestGeminiChatDedicatedTerminalPreservesPayloadAndAlias(t *testing.T) {
	previous := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = previous })
	for _, tc := range []struct{ name, parts, finish, want string }{
		{"text stop", `[{"text":"answer"}]`, "STOP", "stop"},
		{"text length", `[{"text":"answer"}]`, "MAX_TOKENS", "length"},
		{"text safety", `[{"text":"answer"}]`, "SAFETY", "content_filter"},
		{"tool stop", `[{"functionCall":{"id":"call_one","name":"lookup","args":{"value":1}}}]`, "STOP", "tool_calls"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/test", nil)
			info := &relaycommon.RelayInfo{IsStream: true, DisablePing: true, StartTime: time.Now(),
				RelayFormat: types.RelayFormatOpenAI, OriginModelName: "public-alias",
				ShouldIncludeUsage: true, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "private-upstream"}}
			body := `data: {"candidates":[{"content":{"role":"model","parts":` + tc.parts + `},"finishReason":"` + tc.finish + `"}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":4,"totalTokenCount":15}}` + "\n\n" +
				`data: {"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":5,"totalTokenCount":16}}` + "\n\n"
			usage, apiErr := GeminiChatStreamHandler(c, info, &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))})
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			assert.Equal(t, 16, usage.TotalTokens)
			assert.NotContains(t, recorder.Body.String(), "private-upstream")
			assert.Equal(t, 1, strings.Count(recorder.Body.String(), "data: [DONE]"))
			terminals, payloads, usageFrames := 0, 0, 0
			for _, line := range strings.Split(recorder.Body.String(), "\n") {
				if !strings.HasPrefix(line, "data: ") || line == "data: [DONE]" {
					continue
				}
				var frame dto.ChatCompletionsStreamResponse
				require.NoError(t, common.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &frame))
				assert.Equal(t, "public-alias", frame.Model)
				if len(frame.Choices) == 0 && frame.Usage != nil {
					usageFrames++
					assert.Equal(t, 16, frame.Usage.TotalTokens)
				}
				for _, choice := range frame.Choices {
					if choice.FinishReason != nil && *choice.FinishReason != "" {
						terminals++
						assert.Equal(t, tc.want, *choice.FinishReason)
						assert.Empty(t, choice.Delta.GetContentString())
						assert.Empty(t, choice.Delta.ToolCalls)
					} else if choice.Delta.GetContentString() != "" || len(choice.Delta.ToolCalls) != 0 {
						assert.Zero(t, terminals, "payload must precede terminal")
						payloads++
					}
				}
			}
			assert.Equal(t, 1, terminals)
			assert.Positive(t, payloads)
			assert.Equal(t, 1, usageFrames)
		})
	}
}
