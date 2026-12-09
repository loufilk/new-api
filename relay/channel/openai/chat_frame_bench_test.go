package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

func BenchmarkNativeChatStreamFrames(b *testing.B) {
	oldWriter := gin.DefaultWriter
	gin.DefaultWriter = io.Discard
	b.Cleanup(func() { gin.DefaultWriter = oldWriter })
	for _, tc := range []struct{ name, delta string }{
		{"text", `{"content":"token"}`},
		{"tool_arguments", `{"tool_calls":[{"index":0,"function":{"arguments":"abc"}}]}`},
	} {
		b.Run(tc.name, func(b *testing.B) {
			frame := `data: {"model":"gpt-4o-mini","choices":[{"index":0,"delta":` + tc.delta + `}]}` + "\n\n"
			body := strings.Repeat(frame, 128) + `data: {"choices":[],"usage":{"prompt_tokens":128,"completion_tokens":16,"total_tokens":144}}` + "\n\ndata: [DONE]\n\n"
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				writer := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(writer)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
				info := &relaycommon.RelayInfo{IsStream: true, DisablePing: true, RelayFormat: types.RelayFormatOpenAI, RelayMode: relayconstant.RelayModeChatCompletions, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-4o-mini"}}
				usage, err := OaiStreamHandler(c, info, &http.Response{Body: io.NopCloser(strings.NewReader(body))})
				if err != nil || usage == nil || usage.TotalTokens != 144 || info.ReceivedResponseCount != 129 {
					b.Fatal("incomplete stream", err)
				}
			}
		})
	}
}
