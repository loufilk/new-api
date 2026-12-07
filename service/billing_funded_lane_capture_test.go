package service

import (
	"bytes"
	"crypto/sha256"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
)

const fundedCaptureBuffered = `{"id":"chatcmpl-original","object":"chat.completion","created":1730000000,"model":"gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":128,"completion_tokens":16,"total_tokens":144}}`

const fundedCaptureStream = "data: {\"id\":\"chatcmpl-original\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello\"},\"finish_reason\":null}]}\n\n" +
	"data: {\"id\":\"chatcmpl-original\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
	"data: {\"id\":\"chatcmpl-original\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-4o-mini\",\"choices\":[],\"usage\":{\"prompt_tokens\":128,\"completion_tokens\":16,\"total_tokens\":144}}\n\n" +
	"data: [DONE]\n\n"

func fundedCaptureForTest(wire string, stream bool, chunk int) *fundedLaneCapture {
	contentType := "application/json"
	if stream {
		contentType = "text/event-stream; charset=utf-8"
	}
	reader := io.Reader(strings.NewReader(wire))
	if chunk > 0 {
		reader = &fundedChunkReader{reader: reader, chunk: chunk}
	}
	q := paidlanequote.Quote{Version: 2, Model: "gpt-4o-mini", InputLimit: 128, OutputLimit: 32,
		OutboundDigest: sha256.Sum256([]byte("exact-original-outbound"))}
	return newFundedLaneCapture(&http.Response{StatusCode: http.StatusOK,
		Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(reader)}, q, stream)
}

type fundedChunkReader struct {
	reader io.Reader
	chunk  int
}

func (r *fundedChunkReader) Read(p []byte) (int, error) {
	return r.reader.Read(p[:min(len(p), r.chunk)])
}

func TestFundedLaneCaptureNativeBufferedAndStream(t *testing.T) {
	for _, tc := range []struct {
		name   string
		wire   string
		stream bool
	}{{"buffered", fundedCaptureBuffered, false}, {"stream", fundedCaptureStream, true}} {
		for _, chunk := range []int{1, 7, 31, 65536} {
			t.Run(tc.name+"/"+string(rune('a'+chunk%26)), func(t *testing.T) {
				capture := fundedCaptureForTest(tc.wire, tc.stream, chunk)
				body, err := io.ReadAll(capture)
				require.NoError(t, err)
				require.Equal(t, tc.wire, string(body), "evidence must never rewrite native bytes")
				require.NoError(t, capture.Close())
				proof, err := capture.proof()
				require.NoError(t, err)
				require.Equal(t, sha256.Sum256([]byte(tc.wire)), proof.TerminalResponseDigest, "wire hash must be independent of TCP read fragmentation")
				require.Equal(t, capture.quote.OutboundDigest, proof.OutboundDigest)
				require.Equal(t, 128, proof.PromptTokens)
				require.Equal(t, 16, proof.CompletionTokens)
				require.Equal(t, 144, proof.TotalTokens)
				require.Equal(t, tc.stream, proof.NativeStream)
				require.Empty(t, capture.pending)
				require.Empty(t, capture.event)
			})
		}
	}
}

func TestFundedLaneCaptureRejectsIncompleteOrAlternativeUsage(t *testing.T) {
	tests := []struct {
		name, wire string
		stream     bool
	}{
		{"missing done", strings.TrimSuffix(fundedCaptureStream, "data: [DONE]\n\n"), true},
		{"missing finish", strings.Replace(fundedCaptureStream, `"finish_reason":"stop"`, `"finish_reason":null`, 1), true},
		{"missing usage", strings.Replace(fundedCaptureStream, `"usage":{"prompt_tokens":128,"completion_tokens":16,"total_tokens":144}`, `"usage":null`, 1), true},
		{"duplicate count", strings.Replace(fundedCaptureStream, `"prompt_tokens":128`, `"prompt_tokens":128,"prompt_tokens":1`, 1), true},
		{"changed stream model", strings.Replace(fundedCaptureStream, `"model":"gpt-4o-mini"`, `"model":"another-model"`, 1), true},
		{"changed attempt", strings.Replace(fundedCaptureStream, `"id":"chatcmpl-original"`, `"id":"chatcmpl-other"`, 1), true},
		{"cached price class", strings.Replace(fundedCaptureStream, `"total_tokens":144`, `"total_tokens":144,"prompt_tokens_details":{"cached_tokens":64}`, 1), true},
		{"tool output", strings.Replace(fundedCaptureStream, `"content":"hello"`, `"tool_calls":[]`, 1), true},
		{"overlong integer", strings.Replace(fundedCaptureStream, `"total_tokens":144`, `"total_tokens":2147483648`, 1), true},
		{"inconsistent total", strings.Replace(fundedCaptureStream, `"total_tokens":144`, `"total_tokens":143`, 1), true},
		{"null choices", strings.Replace(fundedCaptureStream, `"choices":[]`, `"choices":null`, 1), true},
		{"data after done", fundedCaptureStream + "data: {}\n\n", true},
		{"buffered duplicate usage", strings.Replace(fundedCaptureBuffered, `"usage":`, `"usage":null,"usage":`, 1), false},
		{"buffered absent usage", strings.Replace(fundedCaptureBuffered, `"usage":{"prompt_tokens":128,"completion_tokens":16,"total_tokens":144}`, `"usage":null`, 1), false},
		{"buffered wrong model", strings.Replace(fundedCaptureBuffered, "gpt-4o-mini", "gpt-4o", 1), false},
		{"buffered truncated", strings.TrimSuffix(fundedCaptureBuffered, "}"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			capture := fundedCaptureForTest(tc.wire, tc.stream, 13)
			wire, err := io.ReadAll(capture)
			require.NoError(t, err)
			require.Equal(t, tc.wire, string(wire))
			require.NoError(t, capture.Close())
			_, err = capture.proof()
			require.Error(t, err)
		})
	}
}

func TestFundedLaneCaptureTerminalEvidenceAndEarlyClose(t *testing.T) {
	t.Run("complete done before transport EOF", func(t *testing.T) {
		capture := fundedCaptureForTest(fundedCaptureStream, true, 0)
		data := make([]byte, len(fundedCaptureStream))
		_, err := io.ReadFull(capture, data)
		require.NoError(t, err)
		require.False(t, capture.eof)
		require.NoError(t, capture.Close())
		_, err = capture.proof()
		require.NoError(t, err, "the native terminal marker closes the SSE protocol")
	})
	t.Run("client cancellation after usage before done", func(t *testing.T) {
		capture := fundedCaptureForTest(fundedCaptureStream, true, 0)
		prefix := strings.TrimSuffix(fundedCaptureStream, "data: [DONE]\n\n")
		_, err := io.ReadFull(capture, make([]byte, len(prefix)))
		require.NoError(t, err)
		require.NoError(t, capture.Close())
		_, err = capture.proof()
		require.Error(t, err)
	})
	t.Run("over-contract counts retained for model review", func(t *testing.T) {
		wire := strings.ReplaceAll(strings.ReplaceAll(fundedCaptureStream, `"prompt_tokens":128`, `"prompt_tokens":129`), `"total_tokens":144`, `"total_tokens":145`)
		capture := fundedCaptureForTest(wire, true, 0)
		_, err := io.Copy(io.Discard, capture)
		require.NoError(t, err)
		proof, err := capture.proof()
		require.NoError(t, err)
		require.Greater(t, proof.PromptTokens, capture.quote.InputLimit)
	})
	t.Run("bounded response memory", func(t *testing.T) {
		capture := fundedCaptureForTest(strings.Repeat("x", maxPaidLaneTerminalResponseBytes+1), false, 4096)
		_, err := io.Copy(io.Discard, capture)
		require.NoError(t, err)
		_, err = capture.proof()
		require.Error(t, err)
		require.Empty(t, capture.pending)
	})
	for _, status := range []int{http.StatusBadRequest, http.StatusTooManyRequests, http.StatusInternalServerError} {
		c := newFundedLaneCapture(&http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(bytes.NewBufferString(fundedCaptureBuffered))}, paidlanequote.Quote{Model: "gpt-4o-mini"}, false)
		_, err := io.Copy(io.Discard, c)
		require.NoError(t, err)
		_, err = c.proof()
		require.Error(t, err)
	}
}

func TestFundedLaneMaximumChargeCeilingAndDomain(t *testing.T) {
	quote := paidlanequote.Quote{InputLimit: 128, OutputLimit: 32, ModelRatio: 0.075, GroupRatio: 1, CompletionRatio: 4}
	held, err := fundedLaneMaximumCharge(quote)
	require.NoError(t, err)
	require.Equal(t, 20, held, "ceil((128+32*4)*.075)")
	for _, ratio := range []float64{0, -1, math.NaN(), math.Inf(1), math.MaxFloat64} {
		q := quote
		q.ModelRatio = ratio
		_, err := fundedLaneMaximumCharge(q)
		require.Error(t, err)
	}
	quote.ModelRatio = float64(common.MaxQuota)
	_, err = fundedLaneMaximumCharge(quote)
	require.Error(t, err, "funding bounds cannot pass by saturation")
}
