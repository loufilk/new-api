package openai

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const audioUploadKey = "relay_openai_audio_upload"

func audioUnconfirmed(c *gin.Context, err error) *types.NewAPIError {
	common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
	common.SetContextKey(c, constant.ContextKeyUpstreamResponseDecodeFailed, true)
	return types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
}

func audioDurationTokens(seconds float64) int {
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return 0
	}
	return common.QuotaRound(math.Ceil(seconds) / 60 * 1000)
}

func audioMediaType(resp *http.Response) (string, map[string]string, error) {
	header := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if header == "" {
		return "", nil, nil
	}
	return mime.ParseMediaType(header)
}

func audioJSONMedia(mediaType string) bool {
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

func audioBodyStart(body []byte) []byte {
	return bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(body), []byte{0xef, 0xbb, 0xbf}))
}

// The final, verified HTTP endpoint establishes the native PCM contract. An
// Advanced Custom passthrough may keep its channel type on this same route.
func nativeSpeechPCM(resp *http.Response) bool {
	req := resp.Request
	if req == nil || req.URL == nil || req.Method != http.MethodPost || req.URL.Scheme != "https" ||
		resp.TLS == nil || !resp.TLS.HandshakeComplete || len(resp.TLS.VerifiedChains) == 0 ||
		req.Host != "" && !strings.EqualFold(req.Host, req.URL.Host) ||
		req.URL.Port() != "" && req.URL.Port() != "443" {
		return false
	}
	host, path := strings.ToLower(req.URL.Hostname()), req.URL.EscapedPath()
	if host == "api.openai.com" {
		return path == "/v1/audio/speech"
	}
	if !strings.HasSuffix(host, ".openai.azure.com") {
		return false
	}
	if path == "/openai/v1/audio/speech" {
		return true
	}
	if rest, ok := strings.CutPrefix(path, "/openai/deployments/"); ok {
		name, route, _ := strings.Cut(rest, "/")
		return name != "" && route == "audio/speech"
	}
	return false
}

func speechDurationTokens(c *gin.Context, nativePCM bool, requestFormat, mediaType string, param map[string]string, body []byte) int {
	switch requestFormat {
	case "pcm":
		// Headerless PCM has no file signature: require the explicitly
		// requested format, compatible MIME, whole samples, and binary data.
		switch mediaType {
		case "", "application/octet-stream", "audio/pcm", "audio/x-pcm", "audio/l16", "audio/raw":
		default:
			return 0
		}
		// Other adaptors need an explicit 16-bit, 24 kHz, mono declaration.
		// A generic raw/octet-stream reply is not a compatible channel's
		// implicit promise of OpenAI's particular PCM parameters.
		declaredPCM := (mediaType == "audio/l16" || mediaType == "audio/pcm" && param["bits"] == "16") &&
			param["rate"] == "24000" && param["channels"] == "1"
		if !nativePCM && !declaredPCM || len(body)%2 != 0 || http.DetectContentType(body) != "application/octet-stream" ||
			param["rate"] != "" && param["rate"] != "24000" || param["channels"] != "" && param["channels"] != "1" ||
			param["bits"] != "" && param["bits"] != "16" {
			return 0
		}
		return audioDurationTokens(float64(len(body)) / 48000) // 24 kHz, 16-bit, mono.
	default:
		switch mediaType {
		case "", "application/octet-stream", "binary/octet-stream", "application/ogg", "application/mp4", "video/mp4":
		default:
			if !strings.HasPrefix(mediaType, "audio/") {
				return 0
			}
		}
		duration, err := common.GetAudioDuration(c.Request.Context(), bytes.NewReader(body), "."+requestFormat)
		if err != nil {
			return 0 // A content type or file size alone isn't proof of speech.
		}
		return audioDurationTokens(duration)
	}
}

func OpenaiTTSHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)
	if resp == nil || resp.Body == nil {
		return nil, audioUnconfirmed(c, errors.New("missing speech response"))
	}
	if info.IsStream {
		return speechStream(c, resp, info)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, audioUnconfirmed(c, err)
	}
	if len(body) == 0 {
		return nil, audioUnconfirmed(c, errors.New("missing speech audio"))
	}
	mediaType, params, err := audioMediaType(resp)
	if err != nil {
		return nil, audioUnconfirmed(c, errors.New("invalid speech media type"))
	}
	start := audioBodyStart(body)
	if audioJSONMedia(mediaType) || bytes.HasPrefix(start, []byte("{")) {
		var envelope dto.SimpleResponse
		parsed := common.Unmarshal(start, &envelope) == nil
		if parsed {
			normalizeOpenAIUsage(&envelope.Usage)
			if e := envelope.GetOpenAIError(); e != nil {
				return helper.BufferedFailureUsage(c, &envelope.Usage, false), types.WithProviderOpenAIError(*e, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
			}
		}
		if parsed || audioJSONMedia(mediaType) {
			return nil, audioUnconfirmed(c, errors.New("unexpected speech JSON"))
		}
	}
	audioFormat := "mp3"
	if req, ok := info.Request.(*dto.AudioRequest); ok && strings.TrimSpace(req.ResponseFormat) != "" {
		audioFormat = strings.ToLower(strings.TrimSpace(req.ResponseFormat))
	}
	completion := speechDurationTokens(c, nativeSpeechPCM(resp), audioFormat, mediaType, params, body)
	if completion == 0 {
		return nil, audioUnconfirmed(c, errors.New("unverified speech audio"))
	}
	// Estimate only an identified audio body and only after successful
	// client delivery. There is no bytes-to-tokens failure fallback.
	if _, problem := helper.WriteBufferedResponse(c, info, resp, body, nil, nil); problem != nil {
		return nil, problem
	}
	common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
	prompt := info.GetEstimatePromptTokens()
	usage := &dto.Usage{PromptTokens: prompt, CompletionTokens: completion, TotalTokens: prompt + completion}
	usage.PromptTokensDetails.TextTokens = prompt
	usage.CompletionTokenDetails.AudioTokens = completion
	return usage, nil
}

func speechAudioChunk(text string) bool {
	if text == "" {
		return false
	}
	encoding := base64.StdEncoding
	if !strings.HasSuffix(text, "=") {
		encoding = base64.RawStdEncoding
	}
	n, err := io.Copy(io.Discard, base64.NewDecoder(encoding, strings.NewReader(text)))
	return err == nil && n > 0
}

func speechStream(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	var measured *dto.Usage
	var failure *types.NewAPIError
	heard, done := false, false
	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		var frame struct {
			Type  string     `json:"type"`
			Audio string     `json:"audio"`
			Error any        `json:"error"`
			Usage *dto.Usage `json:"usage"`
		}
		if err := common.UnmarshalJsonStr(data, &frame); err != nil {
			failure = audioUnconfirmed(c, err)
			sr.Stop(failure)
			return
		}
		if frame.Usage != nil {
			normalizeOpenAIUsage(frame.Usage)
			if dto.HasOpenAIUsageTokens(frame.Usage) {
				if measured == nil {
					measured = frame.Usage
				} else {
					measured = dto.MergeUsageNonZero(measured, frame.Usage)
				}
			}
		}
		if e := dto.GetOpenAIError(frame.Error); e != nil || frame.Type == "error" {
			if e == nil {
				e = &types.OpenAIError{Type: "error", Message: "speech generation failed"}
			}
			measured = helper.BufferedFailureUsage(c, measured, heard)
			failure = types.WithProviderOpenAIError(*e, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
			sr.Stop(failure)
			return
		}
		audio := strings.TrimSpace(frame.Audio)
		if audio != "" && !speechAudioChunk(audio) {
			failure = audioUnconfirmed(c, errors.New("invalid speech audio chunk"))
			sr.Stop(failure)
			return
		}
		if err := helper.StringData(c, data); err != nil {
			failure = service.NewRelayClientGoneError(err)
			info.StreamStatus.MarkDeliveryCancelled(err)
			sr.Stop(failure)
			return
		}
		heard = heard || audio != ""
		if frame.Type == "speech.audio.done" {
			done = true
			sr.Done()
		}
	})
	status := info.StreamStatus
	status.RequireTerminal()
	if failure == nil {
		failure = status.APIError()
	}
	if failure == nil {
		failure = service.RelayRequestCancellation(c)
	}
	if failure == nil && status.ClientGone() {
		failure = service.NewRelayClientGoneError(status.EndError)
	}
	if failure == nil && (!heard || !status.IsNormalEnd() || !done && status.EndReason != relaycommon.StreamEndReasonDone) {
		failure = audioUnconfirmed(c, errors.New("incomplete speech stream"))
	}
	if failure != nil {
		if measured == nil && !common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection) {
			common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
		}
		if measured != nil {
			common.SetContextKey(c, constant.ContextKeyResponsesPartialUsage, true)
		}
		status.SetAPIError(failure)
		return measured, types.NewError(failure, failure.GetErrorCode(), types.ErrOptionWithSkipRetry())
	}
	status.MarkCompleted()
	if measured != nil {
		return measured, nil
	}
	// Preserve ordinary fixed-price delivery, but don't invent a token count.
	return unmeasuredAudio(c, info), nil
}

func unmeasuredAudio(c *gin.Context, info *relaycommon.RelayInfo) *dto.Usage {
	if info.PriceData.UsePrice && info.TieredBillingSnapshot == nil {
		info.BillingOutputObserved = true
	} else if !info.PriceData.FreeModel {
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
	}
	return &dto.Usage{}
}

// Only the first file is sent by this adaptor. Retain that exact header across
// the multipart boundary rewrite, rather than parsing all files a second time.
func uploadedAudioTokens(c *gin.Context) int {
	raw, _ := c.Get(audioUploadKey)
	header, ok := raw.(*multipart.FileHeader)
	if !ok || header == nil {
		return 0
	}
	file, err := header.Open()
	if err != nil {
		return 0
	}
	defer file.Close()
	seconds, err := common.GetAudioDuration(c.Request.Context(), file, filepath.Ext(header.Filename))
	if err != nil {
		return 0
	}
	return audioDurationTokens(seconds)
}

func transcriptionPlainFormat(responseFormat string) bool {
	return responseFormat == "text" || responseFormat == "srt" || responseFormat == "vtt"
}

func transcriptionPlainBody(responseFormat, mediaType string, body []byte) bool {
	if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
		return false
	}
	// A valid transcript may use any language, whitespace or punctuation.
	// Don't infer a provider error from natural-language text.
	switch mediaType {
	case "", "application/octet-stream", "binary/octet-stream", "text/plain":
	case "text/vtt", "application/vtt":
		if responseFormat != "vtt" {
			return false
		}
	case "application/x-subrip", "application/srt", "text/srt":
		if responseFormat != "srt" {
			return false
		}
	default:
		return false
	}
	start := audioBodyStart(body)
	detected := http.DetectContentType(start)
	if strings.HasPrefix(detected, "text/html") || strings.HasPrefix(detected, "text/xml") {
		return false
	}
	switch responseFormat {
	case "vtt":
		first, _, _ := bytes.Cut(start, []byte("\n"))
		return bytes.Equal(bytes.TrimSpace(first), []byte("WEBVTT")) || bytes.HasPrefix(first, []byte("WEBVTT ")) || bytes.HasPrefix(first, []byte("WEBVTT\t"))
	case "srt":
		return bytes.Contains(start, []byte(" --> "))
	case "text":
		return true
	}
	return false
}

func OpenaiSTTHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo, responseFormat string) (*types.NewAPIError, *dto.Usage) {
	defer service.CloseResponseBodyGracefully(resp)
	if resp == nil || resp.Body == nil {
		return audioUnconfirmed(c, errors.New("missing transcription response")), nil
	}
	mediaType, _, err := audioMediaType(resp)
	if err != nil {
		return audioUnconfirmed(c, errors.New("invalid transcription media type")), nil
	}
	responseFormat = strings.ToLower(strings.TrimSpace(responseFormat))
	if mediaType == "text/event-stream" {
		if info.RelayMode != relayconstant.RelayModeAudioTranscription || !c.GetBool(audioTranscriptionStreamKey) {
			return audioUnconfirmed(c, errors.New("unexpected transcription stream")), nil
		}
		return bufferedTranscriptionStream(c, info, resp, responseFormat)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return audioUnconfirmed(c, err), nil
	}
	start := audioBodyStart(body)
	if len(start) == 0 {
		return audioUnconfirmed(c, errors.New("missing transcription")), nil
	}
	var result struct {
		Usage    json.RawMessage `json:"usage"`
		Error    any             `json:"error"`
		Duration float64         `json:"duration"`
		Text     *string         `json:"text"`
	}
	var receipt transcriptionReceipt
	if !transcriptionPlainFormat(responseFormat) || audioJSONMedia(mediaType) || bytes.HasPrefix(start, []byte("{")) {
		if common.Unmarshal(start, &result) != nil {
			return audioUnconfirmed(c, errors.New("invalid transcription JSON")), nil
		}
		receipt = readTranscriptionReceipt(result.Usage)
		if e := dto.GetOpenAIError(result.Error); e != nil {
			return types.WithProviderOpenAIError(*e, http.StatusBadGateway, types.ErrOptionWithSkipRetry()), transcriptionFailureUsage(c, receipt, result.Text != nil)
		}
		if !audioJSONMedia(mediaType) && mediaType != "" && mediaType != "text/plain" &&
			mediaType != "application/octet-stream" && mediaType != "binary/octet-stream" {
			return audioUnconfirmed(c, errors.New("unexpected transcription JSON media type")), receipt.usage
		}
		if result.Text == nil {
			return audioUnconfirmed(c, errors.New("missing transcription text")), receipt.usage
		}
	} else if !transcriptionPlainBody(responseFormat, mediaType, body) {
		return audioUnconfirmed(c, errors.New("unexpected transcription format")), nil
	}
	return finishTranscription(c, info, resp, body, receipt, result.Duration)
}

func finishTranscription(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response, body []byte, receipt transcriptionReceipt, duration float64) (*types.NewAPIError, *dto.Usage) {
	// Release only the original provider receipt on write failure. The
	// success-only duration fallback cannot turn a failed write into usage.
	measured := receipt.usage
	if !receipt.valid {
		measured = nil
	}
	if written, problem := helper.WriteBufferedResponse(c, info, resp, body, measured, nil); problem != nil {
		if receipt.present && !receipt.valid {
			return problem, receipt.usage // invalid receipt remains audit-only
		}
		return problem, written
	}
	// Delivery is distinct from token measurement. Fixed-request prices may
	// use confirmed output even for a successful zero-token transcript.
	info.BillingOutputObserved = true
	if receipt.present {
		if !receipt.valid {
			common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
		} else if receipt.usage.TotalTokens == 0 {
			c.Set(audioTranscriptionZeroKey, true)
		}
		return nil, receipt.usage
	}
	n := audioDurationTokens(duration)
	if n == 0 {
		n = uploadedAudioTokens(c)
	}
	if n > 0 {
		common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
		return nil, &dto.Usage{PromptTokens: n, TotalTokens: n}
	}
	return nil, unmeasuredAudio(c, info)
}
