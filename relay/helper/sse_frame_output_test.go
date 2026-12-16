package helper

import (
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/privacy"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type sseFrameProbe struct {
	gin.ResponseWriter
	last            string
	writes, flushes int
	short           bool
	flushErr        error
}

func (p *sseFrameProbe) WriteString(s string) (int, error) {
	p.last = s
	p.writes++
	if p.short {
		return len(s) - 1, nil
	}
	return len(s), nil
}

func (p *sseFrameProbe) FlushError() error {
	p.flushes++
	return p.flushErr
}

func newSSEFrameProbe() (*gin.Context, *sseFrameProbe) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	p := &sseFrameProbe{ResponseWriter: c.Writer}
	c.Writer = p
	c.Set(common.RequestIdKey, "req-local")
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "public-model")
	return c, p
}

func TestSSEFrameBytesAndDelivery(t *testing.T) {
	for _, tc := range []struct{ name, event, data string }{
		{"delta", "response.output_text.delta", "{\"delta\":\"你好 100% 🚲\"}"},
		{"alias", "response.created", "{\"type\":\"response.created\",\"response\":{\"model\":\"provider\"}}"},
		{"error", "error", "{\"error\":{\"code\":\"server_error\",\"message\":\"upstream-detail\"}}"},
		{"empty", "", ""},
		{"done", "message_stop", "[DONE]"},
		{"long", "content_block_delta", "{\"delta\":\"" + strings.Repeat("x", 65537) + "\"}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, p := newSSEFrameProbe()
			clean := privacy.SanitizeClientPayload(c, []byte(tc.data))
			if tc.name == "alias" {
				require.Contains(t, string(clean), "public-model")
				require.NotContains(t, string(clean), "provider")
			}
			if tc.name == "error" {
				require.Contains(t, string(clean), "req-local")
				require.NotContains(t, string(clean), "upstream-detail")
			}
			want := fmt.Sprintf("event: %s\ndata: %s\n\n", tc.event, clean)
			require.NoError(t, ResponseChunkData(c, dto.ResponsesStreamResponse{Type: tc.event}, tc.data))
			require.Equal(t, want, p.last)
			require.NoError(t, ClaudeChunkData(c, dto.ClaudeResponse{Type: tc.event}, tc.data))
			require.Equal(t, want, p.last)
			require.NoError(t, StringData(c, tc.data))
			require.Equal(t, "data: "+string(clean)+"\n\n", p.last)
			msg := dto.ClaudeResponse{Type: tc.event, Completion: tc.data}
			raw, err := common.Marshal(msg)
			require.NoError(t, err)
			require.NoError(t, ClaudeData(c, msg))
			require.Equal(t, fmt.Sprintf("event: %s\ndata: %s\n\n", tc.event, privacy.SanitizeClientPayload(c, raw)), p.last)
			require.Equal(t, 4, p.writes)
			require.Equal(t, 4, p.flushes)
		})
	}
}

func TestSSEFrameDeliveryErrors(t *testing.T) {
	c, p := newSSEFrameProbe()
	p.short = true
	err := ResponseChunkData(c, dto.ResponsesStreamResponse{Type: "response.created"}, "{}")
	require.ErrorIs(t, err, io.ErrShortWrite)
	require.True(t, IsStreamWriteError(err))
	require.Equal(t, 0, p.flushes)
	p.short = false
	p.flushErr = errors.New("flush failed")
	err = ClaudeChunkData(c, dto.ClaudeResponse{Type: "message_stop"}, "{}")
	require.ErrorIs(t, err, p.flushErr)
	require.True(t, IsStreamWriteError(err))
	require.Equal(t, 2, p.writes)
	require.Equal(t, 1, p.flushes)
}

func BenchmarkSSEFrameOutput(b *testing.B) {
	for _, n := range []int{16, 256, 65537} {
		data := "{\"delta\":\"" + strings.Repeat("x", n) + "\"}"
		for _, kind := range []string{"responses", "claude", "data"} {
			b.Run(fmt.Sprintf("%s/%d", kind, n), func(b *testing.B) {
				c, p := newSSEFrameProbe()
				b.ReportAllocs()
				b.SetBytes(int64(len(data)))
				for b.Loop() {
					var err error
					switch kind {
					case "responses":
						err = ResponseChunkData(c, dto.ResponsesStreamResponse{Type: "response.output_text.delta"}, data)
					case "claude":
						err = ClaudeChunkData(c, dto.ClaudeResponse{Type: "content_block_delta"}, data)
					case "data":
						err = StringData(c, data)
					}
					if err != nil {
						b.Fatal(err)
					}
				}
				if p.writes != b.N || p.flushes != b.N {
					b.Fatal("wrong frame count")
				}
			})
		}
	}
}
