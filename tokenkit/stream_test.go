package tokenkit

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStreamingEstimatePreservesChunkBoundaries(t *testing.T) {
	for _, model := range []string{"gpt-5", "claude-sonnet-4-6", "gemini-2.5-pro", "unknown"} {
		t.Run(model, func(t *testing.T) {
			text := "Hello123 中文🙂\nαβ=42 https://example.com"
			estimator := NewStreamingEstimate(model)
			for i := range len(text) {
				estimator.Write([]byte{text[i]})
				assert.Equal(t, Estimate(model, text[:i+1]), estimator.Tokens(), "UTF-8 snapshot at byte %d", i)
			}
			assert.Equal(t, Estimate(model, text), estimator.Tokens())
		})
	}
}

func TestStreamingEstimateAcrossMalformedUTF8(t *testing.T) {
	// Include an incomplete rune followed by ASCII, a new lead byte, invalid
	// continuations, a valid encoded replacement character, and a partial EOF.
	text := "start1\xf0\x9fZ\xe2\xe2\x82\xac\xe0\x80\x80\xff\uFFFD中文😀9\xe2\x82"
	for a := 0; a <= len(text); a++ {
		for b := a; b <= len(text); b++ {
			stream := NewStreamingEstimate("gpt-4o")
			input := []byte(text[:a])
			stream.Write(input)
			clear(input)
			assert.Equal(t, Estimate("gpt-4o", text[:a]), stream.Tokens())
			stream.WriteString(text[a:b])
			assert.Equal(t, Estimate("gpt-4o", text[:b]), stream.Tokens())
			stream.Write([]byte(text[b:]))
			assert.Equal(t, Estimate("gpt-4o", text), stream.Tokens())
		}
	}
}

func BenchmarkEstimateChunkBoundary(b *testing.B) {
	payload := "😀" + strings.Repeat("model output. 123! ", 4096)
	expected := Estimate("gpt-4o", payload)
	raw := []byte(payload)
	for _, split := range []struct {
		name string
		at   int
	}{{"aligned", 4}, {"split", 2}} {
		b.Run(split.name+"/string", func(b *testing.B) {
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			for b.Loop() {
				est := NewStreamingEstimate("gpt-4o")
				est.WriteString(payload[:split.at])
				est.WriteString(payload[split.at:])
				if est.Tokens() != expected {
					b.Fatal("estimate mismatch")
				}
			}
		})
		b.Run(split.name+"/bytes", func(b *testing.B) {
			b.SetBytes(int64(len(raw)))
			b.ReportAllocs()
			for b.Loop() {
				est := NewStreamingEstimate("gpt-4o")
				est.Write(raw[:split.at])
				est.Write(raw[split.at:])
				if est.Tokens() != expected {
					b.Fatal("estimate mismatch")
				}
			}
		})
	}
}
