package openai

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

func TestSpeechRequiresDeliveryBeforeEstimate(t *testing.T) {
	for _, source := range []io.Reader{strings.NewReader(""), iotest.ErrReader(io.ErrUnexpectedEOF)} {
		c, w, info, resp := responsesStreamFixture(t, source)
		info.IsStream = false
		info.SetEstimatePromptTokens(200)
		usage, problem := OpenaiTTSHandler(c, resp, info)
		require.NotNil(t, problem)
		require.True(t, types.IsSkipRetryError(problem))
		require.Nil(t, usage)
		require.Empty(t, w.Body.Bytes())
		require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
		require.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
	}
	c, w, info, resp := responsesStreamFixture(t, strings.NewReader(strings.Repeat("\x00", 48000)))
	resp.Header = http.Header{"Content-Type": []string{"audio/pcm"}}
	resp.StatusCode = http.StatusOK
	info.IsStream = false
	info.Request = &dto.AudioRequest{ResponseFormat: "pcm"}
	info.ChannelType = constant.ChannelTypeOpenAI
	resp.Request = httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/audio/speech", nil)
	resp.TLS = speechFixtureTLS()
	info.SetEstimatePromptTokens(21)
	usage, problem := OpenaiTTSHandler(c, resp, info)
	require.Nil(t, problem)
	require.Equal(t, 21, usage.PromptTokens)
	require.Equal(t, 17, usage.CompletionTokens)
	require.Len(t, w.Body.Bytes(), 48000)
}

func TestSpeechStreamRequiresCompleteAudio(t *testing.T) {
	const reply = `data: {"type":"speech.audio.delta","audio":"YWJj"}`
	const finish = `data: {"type":"speech.audio.done","usage":{"input_tokens":7,"output_tokens":3,"total_tokens":10}}`
	for _, complete := range []bool{false, true} {
		body := reply + "\n\n"
		if complete {
			body += finish + "\n\n"
		}
		c, _, info, resp := responsesStreamFixture(t, strings.NewReader(body))
		info.IsStream = true
		info.SetEstimatePromptTokens(200)
		usage, problem := OpenaiTTSHandler(c, resp, info)
		if complete {
			require.Nil(t, problem)
			require.NotNil(t, usage)
			require.Equal(t, 10, usage.TotalTokens)
		} else {
			require.NotNil(t, problem)
			require.Nil(t, usage)
			require.True(t, types.IsSkipRetryError(problem))
		}
	}
}

func TestTranscriptionUsesFinalMeasurementNotReserve(t *testing.T) {
	for _, tc := range []struct {
		body   string
		want   int
		review bool
	}{
		{`{"text":"ok","duration":60}`, 1000, false},
		{`{"text":"ok","usage":{"type":"duration","seconds":1.2}}`, 33, false},
		{`{"text":"ok","duration":60,"usage":{"input_tokens":7,"output_tokens":3,"total_tokens":10}}`, 10, false},
		{`{"text":"ok"}`, 0, true},
	} {
		c, _, info, resp := responsesStreamFixture(t, strings.NewReader(tc.body))
		resp.Header = make(http.Header)
		resp.StatusCode = http.StatusOK
		info.IsStream = false
		info.SetEstimatePromptTokens(200)
		problem, usage := OpenaiSTTHandler(c, resp, info, "json")
		require.Nil(t, problem)
		require.NotNil(t, usage)
		require.Equal(t, tc.want, usage.TotalTokens)
		require.Equal(t, tc.review, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
	}
}

func TestBufferedSpeechFormatAndDeliveryContract(t *testing.T) {
	// One second of silence, encoded as mono 16-bit PCM with a WAV header.
	const sampleBytes = 48000
	wav := make([]byte, 44+sampleBytes)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1)
	binary.LittleEndian.PutUint16(wav[22:24], 1)
	binary.LittleEndian.PutUint32(wav[24:28], 24000)
	binary.LittleEndian.PutUint32(wav[28:32], 48000)
	binary.LittleEndian.PutUint16(wav[32:34], 2)
	binary.LittleEndian.PutUint16(wav[34:36], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:44], sampleBytes)
	for _, tc := range []struct {
		name, format, media, body string
		delivered, native         bool
	}{
		{"wav", "wav", "audio/wav", string(wav), true, false},
		{"legacy octet wav", "wav", "application/octet-stream", string(wav), true, false},
		{"native raw PCM", "pcm", "application/octet-stream", strings.Repeat("\x00", sampleBytes), true, true},
		{"declared compatible L16", "pcm", "audio/l16; rate=24000; channels=1", strings.Repeat("\x00", sampleBytes), true, false},
		{"undeclared compatible PCM", "pcm", "application/octet-stream", strings.Repeat("\x00", sampleBytes), false, false},
		{"other media", "mp3", "text/html", "<html>Preview</html>", false, false},
		{"unrecognized body", "wav", "audio/wav", "A plain preview.", false, false},
		{"unaligned raw", "pcm", "audio/pcm", "\x00\x00\x01", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w, info, resp := responsesStreamFixture(t, strings.NewReader(tc.body))
			info.IsStream = false
			info.Request = &dto.AudioRequest{ResponseFormat: tc.format}
			info.SetEstimatePromptTokens(11)
			if tc.native {
				info.ChannelType = constant.ChannelTypeAdvancedCustom
				resp.Request = httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/audio/speech", nil)
				resp.TLS = speechFixtureTLS()
			}
			resp.Header.Set("Content-Type", tc.media)
			usage, problem := OpenaiTTSHandler(c, resp, info)
			if !tc.delivered {
				require.NotNil(t, problem)
				require.Equal(t, http.StatusBadGateway, problem.StatusCode)
				require.Nil(t, usage)
				require.False(t, c.Writer.Written())
				require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
				require.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
				return
			}
			require.Nil(t, problem)
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, tc.body, w.Body.String())
			require.Equal(t, 17, usage.CompletionTokenDetails.AudioTokens)
		})
	}
}

func TestTranscriptionExplicitFormatKeepsOriginalLanguageAndBytes(t *testing.T) {
	for _, tc := range []struct {
		name, format, media, body string
		delivered                 bool
	}{
		{"default JSON", "", "application/json; charset=utf-8", `{"text":"早上好","language":"zh","duration":5}`, true},
		{"verbose JSON", "verbose_json", "text/plain", `{"text":"bonjour","language":"fr","duration":5}`, true},
		{"diarized JSON", "diarized_json", "application/json", `{"text":"hello","segments":[{"speaker":"A"}]}`, true},
		{"explicit text", "text", "text/plain; charset=utf-8", "早上好\r\n", true},
		{"SubRip", "srt", "application/x-subrip", "1\r\n00:00:00,000 --> 00:00:01,000\r\n早上好\r\n", true},
		{"WebVTT", "vtt", "text/vtt", "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\n早上好\n", true},
		{"default expects JSON", "", "text/plain", "早上好", false},
		{"format mismatch", "srt", "text/plain", "早上好", false},
		{"non-transcript", "text", "text/html", "<html>Preview</html>", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w, info, resp := responsesStreamFixture(t, strings.NewReader(tc.body))
			info.IsStream = false
			resp.Header.Set("Content-Type", tc.media)
			problem, usage := OpenaiSTTHandler(c, resp, info, tc.format)
			if !tc.delivered {
				require.NotNil(t, problem)
				require.Equal(t, http.StatusBadGateway, problem.StatusCode)
				require.True(t, types.IsSkipRetryError(problem))
				require.Nil(t, usage)
				require.False(t, c.Writer.Written())
				require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
				return
			}
			require.Nil(t, problem)
			require.NotNil(t, usage)
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, tc.body, w.Body.String())
			require.Equal(t, tc.media, w.Header().Get("Content-Type"))
		})
	}
}

func TestSpeechAudioPayloadRequiresBinaryBase64(t *testing.T) {
	require.True(t, speechAudioChunk("AA=="))
	require.True(t, speechAudioChunk("AA"))
	require.False(t, speechAudioChunk(""))
	require.False(t, speechAudioChunk("sample audio"))
}

func speechFixtureTLS() *tls.ConnectionState {
	// Metadata supplied by the fixture; no TLS handshake or network traffic.
	return &tls.ConnectionState{HandshakeComplete: true, VerifiedChains: [][]*x509.Certificate{{{}}}}
}

func TestSpeechRawPCMRequiresDocumentedRouteOrDeclaration(t *testing.T) {
	for _, tc := range []struct {
		endpoint    string
		mkTLS, want bool
	}{
		{"https://api.openai.com/v1/audio/speech", true, true},
		{"https://example.openai.azure.com/openai/v1/audio/speech", true, true},
		{"https://example.openai.azure.com/openai/deployments/demo/audio/speech?api-version=2025-04-01-preview", true, true},
		{"https://api.openai.com/v1/models", true, false},
		{"https://provider.invalid/v1/audio/speech", true, false},
		{"https://api.openai.com/v1/audio/speech", false, false},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.endpoint, nil)
		resp := &http.Response{Request: req}
		if tc.mkTLS {
			resp.TLS = speechFixtureTLS()
		}
		require.Equal(t, tc.want, nativeSpeechPCM(resp), tc.endpoint)
	}
}
