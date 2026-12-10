package openai

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
)

// OpenaiImageHandler handles non-streaming OpenAI image responses
// (generations/edits), returning the parsed usage for billing.
func OpenaiImageHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}

	var usageResp dto.SimpleResponse
	err = common.Unmarshal(responseBody, &usageResp)
	if err != nil {
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseDecodeFailed, true)
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
	}
	if apiErr := validateImageResponseEvidence(c, responseBody, &usageResp, resp.StatusCode); apiErr != nil {
		return nil, apiErr
	}

	info.UpdateImageCount(openaiImageResponseCount(responseBody))

	normalizeOpenAIUsage(&usageResp.Usage)
	applyUsagePostProcessing(info, &usageResp.Usage, responseBody)
	if service.ImageUsageRequiresReview(info, &usageResp.Usage) {
		c.Header("X-New-Api-Billing-State", "review")
	}
	// Preserve the delivered images even when their token price is unmeasured.
	service.IOCopyBytesGracefully(c, resp, responseBody)

	return &usageResp.Usage, nil
}

// A 200 status with no delivered image is not a successful billable batch.
// Keep the reservation for review rather than charging the requested n or
// refunding/retrying work whose final disposition is unknown. Only an explicit
// provider rejection with no image/usage evidence proves unused delivery.
func validateImageResponseEvidence(c *gin.Context, body []byte, response *dto.SimpleResponse, status int) *types.NewAPIError {
	count := openaiImageResponseCount(body)
	normalizeOpenAIUsage(&response.Usage)
	if providerErr := response.GetOpenAIError(); providerErr != nil && (providerErr.Type != "" || providerErr.Message != "" || providerErr.Code != nil) {
		// xAI can report cost without OpenAI token aggregates. This is
		// evidence of charged work, never an instruction to trust that cost
		// as the gateway's bill or to refund it as an unused rejection.
		costEvidence := ojson.GetBytes(body, "usage.cost_in_usd_ticks").Float() > 0
		if count == 0 && !dto.HasOpenAIUsageTokens(&response.Usage) && !costEvidence {
			common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
		} else {
			common.SetContextKey(c, constant.ContextKeyUpstreamResponseDecodeFailed, true)
			common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
		}
		if status >= http.StatusOK && status < http.StatusMultipleChoices {
			status = http.StatusBadGateway
		}
		return types.WithOpenAIError(*providerErr, status, types.ErrOptionWithSkipRetry())
	}
	if count == 0 || count > int64(dto.MaxImageN) {
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseDecodeFailed, true)
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
		return types.NewOpenAIError(fmt.Errorf("upstream image response has no verifiable image count; check usage before submitting again"), types.ErrorCodeBadResponseBody, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
	}
	return nil
}

// openaiImageResponseCount counts billable images in an OpenAI-format image
// response body. An object-shaped data is one image when it carries url or
// b64_json. For arrays the count is the larger of the url-bearing and the
// b64_json-bearing entry counts: a standard response uses one response_format
// so this equals the entry count, an upstream that splits one image into a url
// entry and a b64_json entry bills once, and entries without any image payload
// bill nothing. A zero result leaves the requested quantity in place because
// UpdateImageCount ignores non-positive counts.
func openaiImageResponseCount(responseBody []byte) int64 {
	data := ojson.GetBytesNoCopy(responseBody, "data")
	if data.IsObject() {
		if openaiImageDataHasField(data, "url") || openaiImageDataHasField(data, "b64_json") {
			return 1
		}
		return 0
	}
	if !data.IsArray() {
		return 0
	}
	var urls, b64s int64
	data.ForEach(func(_, item ojson.Result) bool {
		if openaiImageDataHasField(item, "url") {
			urls++
		}
		if openaiImageDataHasField(item, "b64_json") {
			b64s++
		}
		return true
	})
	return max(urls, b64s)
}

// openaiImageDataHasField reports whether an image data entry carries a
// non-empty string value for field.
func openaiImageDataHasField(item ojson.Result, field string) bool {
	value := item.Get(field)
	return value.Type == ojson.String && strings.TrimSpace(value.String()) != ""
}

// normalizeOpenAIUsage maps the OpenAI Images usage shape (input_tokens /
// output_tokens / input_tokens_details / output_tokens_details) onto the
// canonical prompt/completion fields. It is used only on the OpenAI image
// relay paths (generations/edits, streaming and non-streaming): the image
// API never returns prompt_tokens / completion_tokens, so the overwrite (=)
// semantics here are equivalent to the previous additive (+=) behavior while
// avoiding any future double-counting if both field sets are ever populated.
// Do not reuse this on chat/embedding paths without revisiting the overwrite
// semantics.
func normalizeOpenAIUsage(usage *dto.Usage) {
	if usage == nil {
		return
	}
	if usage.InputTokens != 0 {
		usage.PromptTokens = usage.InputTokens
	}
	if usage.OutputTokens != 0 {
		usage.CompletionTokens = usage.OutputTokens
	}
	if usage.InputTokensDetails != nil {
		usage.PromptTokensDetails = usage.InputTokensDetails.Clone()
	}
	if usage.OutputTokensDetails != nil {
		usage.CompletionTokenDetails = *usage.OutputTokensDetails
	}
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}
}

func OpenaiImageStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, common.LogText("invalid image stream response"))
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return OpenaiImageHandler(c, info, resp)
	}
	if !strings.Contains(contentType, "text/event-stream") {
		return openaiImageJSONAsStreamHandler(c, info, resp)
	}
	// Reuse the shared streaming engine (helper.StreamScannerHandler) so the
	// image streaming path gets the same ping keepalive, streaming-timeout
	// watchdog, client-disconnect detection, panic recovery and goroutine
	// cleanup as every other relay stream. The scanner delivers only the
	// "data:" payload, so the SSE "event:" line is rebuilt from the JSON "type"
	// field (real OpenAI image events keep event == type).
	usage := &dto.Usage{}
	var lastStreamData []byte
	var completedImages int64
	var providerErr *types.NewAPIError
	generatedEvidence := false

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		raw := common.StringToByteSlice(data)
		lastStreamData = raw
		if isOpenAIImageStreamErrorEvent(raw) {
			providerErr = types.NewOpenAIError(fmt.Errorf("%s", extractOpenAIImageStreamErrorMessage(raw)), types.ErrorCodeBadResponse, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
			sr.Error(providerErr)
			// The upstream error frame is forwarded below, not appended again by
			// the outer controller after settling measured partial work.
			common.SetContextKey(c, constant.ContextKeyStreamErrorHandled, true)
		}
		var chunk struct {
			Type  string    `json:"type"`
			Usage dto.Usage `json:"usage"`
		}
		if err := common.Unmarshal(raw, &chunk); err == nil {
			normalizeOpenAIUsage(&chunk.Usage)
			if dto.HasOpenAIUsageTokens(&chunk.Usage) {
				usage = dto.MergeUsageNonZero(usage, &chunk.Usage)
			}
			if chunk.Type == "image_generation.completed" || chunk.Type == "image_edit.completed" {
				completedImages++
				generatedEvidence = true
			}
			generatedEvidence = generatedEvidence || openaiImageDataHasField(ojson.ParseBytes(raw), "b64_json") || openaiImageDataHasField(ojson.ParseBytes(raw), "url")
		} else {
			generatedEvidence = true // An undecodable event cannot prove no work.
		}
		if err := writeOpenaiImageStreamChunk(c, raw); err != nil {
			sr.Stop(err)
		}
	})

	applyUsagePostProcessing(info, usage, lastStreamData)
	upstreamFinished := info.StreamStatus != nil && !info.StreamStatus.ClientGone() && service.RelayRequestCancellation(c) == nil &&
		(info.StreamStatus.EndReason == relaycommon.StreamEndReasonDone || info.StreamStatus.EndReason == relaycommon.StreamEndReasonEOF)
	// An aborted stream cannot lower the reserved image count: upstream may
	// have generated more images than the client received.
	if upstreamFinished || completedImages > int64(info.RequestedImageCount()) {
		info.UpdateImageCount(completedImages)
	}
	apiErr := providerErr
	if apiErr == nil {
		apiErr = service.RelayRequestCancellation(c)
	}
	if apiErr == nil && (!upstreamFinished || completedImages == 0 && !service.ValidUsage(usage)) {
		apiErr = types.NewOpenAIError(fmt.Errorf("upstream image stream ended without complete accounting evidence"), types.ErrorCodeBadResponse, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
	}
	if apiErr != nil {
		if info.IsSpeedBilling(c) {
			// A preview is not a completed image. Preserve the existing
			// quantity rules when a per-image charge is substantiated.
			info.BillingOutputObserved = completedImages > 0
		}
		if !service.ValidUsage(usage) {
			if providerErr != nil && !generatedEvidence && !dto.HasOpenAIUsageTokens(usage) {
				common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
			} else {
				// Partial images and detail-only usage prove work, not its final
				// price. Keep the original hold for reconciliation.
				common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
			}
		}
		if info.StreamStatus != nil {
			info.StreamStatus.SetAPIError(apiErr)
			if providerErr == nil {
				info.StreamStatus.RecordError(apiErr.Error())
				if apiErr.GetErrorCode() == service.ClientGoneErrorCode {
					info.StreamStatus.MarkCancelled()
				} else {
					info.StreamStatus.MarkFailed(string(apiErr.GetErrorCode()), apiErr.ToOpenAIError().Type, apiErr.StatusCode)
				}
			}
		}
		return usage, apiErr
	}
	if info.StreamStatus != nil && info.StreamStatus.EndReason == relaycommon.StreamEndReasonDone {
		helper.Done(c)
	}

	return usage, nil
}

// writeOpenaiImageStreamChunk rebuilds the SSE frame for an image stream chunk:
// it emits an "event:" line derived from the JSON "type" field (when present)
// followed by the verbatim "data:" payload, mirroring helper.ResponseChunkData.
func writeOpenaiImageStreamChunk(c *gin.Context, data []byte) error {
	var payload struct {
		Type string `json:"type"`
	}
	_ = common.Unmarshal(data, &payload)
	if eventName := strings.TrimSpace(payload.Type); eventName != "" {
		return helper.ResponseChunkData(c, dto.ResponsesStreamResponse{Type: eventName}, string(data))
	}
	return helper.StringData(c, string(data))
}

// isOpenAIImageStreamErrorEvent detects upstream error chunks by JSON content
// only ("type" of error/upstream_error, or a non-empty "error" field). The SSE
// "event:" line is not available here: StreamScannerHandler delivers only the
// "data:" payload. A payload carrying just a "message" key is deliberately NOT
// treated as an error to avoid false positives.
func isOpenAIImageStreamErrorEvent(data []byte) bool {
	if !json.Valid(data) {
		return false
	}
	var payload struct {
		Type  string          `json:"type"`
		Error json.RawMessage `json:"error"`
	}
	if err := common.Unmarshal(data, &payload); err != nil {
		return false
	}
	payloadType := strings.ToLower(strings.TrimSpace(payload.Type))
	errorPayload := strings.TrimSpace(string(payload.Error))
	return payloadType == "error" || payloadType == "upstream_error" || errorPayload != "" && errorPayload != "null"
}

func extractOpenAIImageStreamErrorMessage(data []byte) string {
	if len(data) == 0 || !json.Valid(data) {
		return "upstream image stream returned error event"
	}
	var payload struct {
		Message string          `json:"message"`
		Error   json.RawMessage `json:"error"`
	}
	if err := common.Unmarshal(data, &payload); err != nil {
		return "upstream image stream returned error event"
	}
	if msg := strings.TrimSpace(payload.Message); msg != "" {
		return msg
	}
	if len(payload.Error) > 0 {
		var nested struct {
			Message string `json:"message"`
		}
		if err := common.Unmarshal(payload.Error, &nested); err == nil {
			if msg := strings.TrimSpace(nested.Message); msg != "" {
				return msg
			}
		}
		if msg := strings.TrimSpace(common.JsonRawMessageToString(payload.Error)); msg != "" {
			return msg
		}
	}
	return "upstream image stream returned error event"
}

func openaiImageJSONAsStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}

	// Only decode usage/error. Do not Unmarshal data[] into dto.ImageResponse —
	// b64_json values are large and would be copied into Go strings then
	// re-marshaled for each SSE event.
	var usageResp dto.SimpleResponse
	if err := common.Unmarshal(responseBody, &usageResp); err != nil {
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseDecodeFailed, true)
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
	}
	if apiErr := validateImageResponseEvidence(c, responseBody, &usageResp, resp.StatusCode); apiErr != nil {
		return nil, apiErr
	}
	normalizeOpenAIUsage(&usageResp.Usage)
	applyUsagePostProcessing(info, &usageResp.Usage, responseBody)

	info.UpdateImageCount(openaiImageResponseCount(responseBody))

	if service.ImageUsageRequiresReview(info, &usageResp.Usage) {
		c.Header("X-New-Api-Billing-State", "review")
	}

	helper.SetEventStreamHeaders(c)
	c.Status(http.StatusOK)

	created := ojson.GetBytes(responseBody, "created").Int()
	if created == 0 {
		created = time.Now().Unix()
	}
	if info != nil {
		info.SetFirstResponseTime()
	}

	validUsage := service.ValidUsage(&usageResp.Usage)
	var usageJSON []byte
	if validUsage {
		usageJSON, err = common.Marshal(usageResp.Usage)
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
	}

	// ojson.Result.Array returns the element list for an array and a single
	// element for an object-shaped data. The results share memory with
	// responseBody, which stays unchanged here, so the fields are forwarded
	// without copying. Entries without url or b64_json carry no image and are
	// not forwarded.
	emitted := 0
	for _, image := range ojson.GetBytesNoCopy(responseBody, "data").Array() {
		if !openaiImageDataHasField(image, "url") && !openaiImageDataHasField(image, "b64_json") {
			continue
		}
		payload := ojson.NewDocString(`{"type":"image_generation.completed"}`)
		if err := payload.Set("created_at", created); err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		if validUsage {
			if err := payload.SetRawBytes("usage", usageJSON); err != nil {
				return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			}
		}
		// The event keeps its field order with b64_json last. The Doc writes
		// the event once, so the large blob is copied only into the output.
		for _, field := range []string{"url", "revised_prompt", "b64_json"} {
			value := image.Get(field)
			if value.Type != ojson.String || value.Raw == `""` {
				continue
			}
			if err := payload.SetRaw(field, value.Raw); err != nil {
				return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			}
		}
		if writeErr := helper.ResponseChunkData(c, dto.ResponsesStreamResponse{Type: "image_generation.completed"}, payload.String()); writeErr != nil {
			if info != nil && info.StreamStatus != nil {
				info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, writeErr)
			}
			return &usageResp.Usage, nil
		}
		emitted++
	}
	if err := writeOpenaiImageStreamDone(c); err != nil {
		if info != nil && info.StreamStatus != nil {
			info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, err)
		}
		return &usageResp.Usage, nil
	}
	if info != nil {
		info.ReceivedResponseCount += emitted
		if info.StreamStatus == nil {
			info.StreamStatus = relaycommon.NewStreamStatus()
		}
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonDone, nil)
	}
	return &usageResp.Usage, nil
}

func writeOpenaiImageStreamDone(c *gin.Context) error {
	return helper.StringData(c, "[DONE]")
}
