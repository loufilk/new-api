package openai

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/pkg/privacy"
	"github.com/QuantumNous/new-api/relay/channel/openrouter"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/tokenkit"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
)

// inspectChatOutput recognizes output on the actual wire, including fields
// absent from the Chat DTO. When collecting usage evidence, add only omitted
// textual deltas to the estimator; the normal DTO path accounts for ordinary
// content, reasoning and tools. Raw/transcribed audio is never a token count.
func inspectChatOutput(data string, extraText *strings.Builder) (hasOutput, hasAudio bool) {
	ojson.Get(data, "choices").ForEach(func(_, choice ojson.Result) bool {
		hasOutput = hasOutput || choice.Get("text").Str != ""
		choice.Get("delta").ForEach(func(key, value ojson.Result) bool {
			switch key.Str {
			case "content", "reasoning", "reasoning_content":
				hasOutput = hasOutput || value.Str != ""
			case "refusal":
				hasOutput = hasOutput || value.Str != ""
				if extraText != nil {
					extraText.WriteString(value.Str)
				}
			case "audio":
				hasAudio = hasAudio || value.Get("data").Str != "" || value.Get("transcript").Str != ""
				hasOutput = hasOutput || hasAudio
			case "function_call":
				name, args := value.Get("name").Str, value.Get("arguments").Str
				hasOutput = hasOutput || name != "" || args != ""
				if extraText != nil {
					extraText.WriteString(name)
					extraText.WriteString(args)
				}
			case "tool_calls":
				if !hasOutput {
					value.ForEach(func(_, tool ojson.Result) bool {
						hasOutput = tool.Get("id").Str != "" || tool.Get("function.name").Str != "" || tool.Get("function.arguments").Str != ""
						return !hasOutput
					})
				}
			}
			return extraText != nil || !hasOutput
		})
		return extraText != nil || !hasOutput
	})
	return hasOutput, hasAudio
}

// Observe only a successful downstream write AND flush. Parse only until the
// first meaningful frame, after any channel-specific format transformations.
func writeChatFrame(c *gin.Context, info *relaycommon.RelayInfo, data string) error {
	firstContent := false
	if info != nil && info.FirstDownstreamContentTime.IsZero() {
		firstContent, _ = inspectChatOutput(data, nil)
	}
	if err := helper.StringData(c, data); err != nil {
		return err
	}
	if firstContent {
		info.FirstDownstreamContentTime = time.Now()
	}
	return nil
}

func writeChatObject(c *gin.Context, info *relaycommon.RelayInfo, object any) error {
	data, err := common.Marshal(object)
	if err != nil {
		return err
	}
	return writeChatFrame(c, info, string(data))
}

func sendStreamData(c *gin.Context, info *relaycommon.RelayInfo, data string, forceFormat bool, thinkToContent bool) error {
	if data == "" {
		return nil
	}

	// The upstream may return usage even when the caller opted out. Keep
	// that native measurement for settlement, but never let suppressing the
	// trailer swallow a mixed finish/tool/text chunk on the downstream wire.
	if info != nil && info.RelayFormat == types.RelayFormatOpenAI && !info.ShouldIncludeUsage && ojson.Get(data, "usage").IsObject() {
		if !ojson.Valid(data) {
			return fmt.Errorf("invalid upstream completion chunk")
		}
		if !ojson.Get(data, "choices.0").Exists() {
			return nil
		}
		var err error
		if data, err = ojson.Delete(data, "usage"); err != nil {
			return err
		}
	}

	// The default path is wire-preserving. A typed round trip strips fields
	// like refusal, audio, legacy function_call and future provider fields.
	if !forceFormat && !thinkToContent || info != nil && info.RelayMode == relayconstant.RelayModeCompletions {
		if !ojson.Valid(data) {
			return fmt.Errorf("invalid upstream completion chunk")
		}
		if info != nil {
			info.ObserveResponseModel(ojson.Get(data, "model").Str)
			// The real request context already carries its public model. Only
			// fall back to RelayInfo for internal callers without that context.
			if privacy.Restricted(c) && privacy.RequestedModel(c) == "" {
				data = string(privacy.SanitizePayload([]byte(data), info.OriginModelName, false))
			}
		}
		return writeChatFrame(c, info, data)
	}

	var lastStreamResponse dto.ChatCompletionsStreamResponse
	if err := common.UnmarshalJsonStr(data, &lastStreamResponse); err != nil {
		return err
	}
	if info != nil && info.OriginModelName != "" {
		info.ObserveResponseModel(lastStreamResponse.Model)
		lastStreamResponse.Model = info.OriginModelName
	}

	if !thinkToContent {
		return writeChatObject(c, info, lastStreamResponse)
	}

	hasThinkingContent := false
	hasContent := false
	var thinkingContent strings.Builder
	for _, choice := range lastStreamResponse.Choices {
		if len(choice.Delta.GetReasoningContent()) > 0 {
			hasThinkingContent = true
			thinkingContent.WriteString(choice.Delta.GetReasoningContent())
		}
		if len(choice.Delta.GetContentString()) > 0 {
			hasContent = true
		}
	}

	// Handle think to content conversion
	if info.ThinkingContentInfo.IsFirstThinkingContent {
		if hasThinkingContent {
			response := lastStreamResponse.Copy()
			for i := range response.Choices {
				// send `think` tag with thinking content
				response.Choices[i].Delta.SetContentString("<think>\n" + thinkingContent.String())
				response.Choices[i].Delta.ReasoningContent = nil
				response.Choices[i].Delta.Reasoning = nil
			}
			info.ThinkingContentInfo.IsFirstThinkingContent = false
			info.ThinkingContentInfo.HasSentThinkingContent = true
			return writeChatObject(c, info, response)
		}
	}

	if lastStreamResponse.Choices == nil || len(lastStreamResponse.Choices) == 0 {
		return writeChatObject(c, info, lastStreamResponse)
	}

	// Process each choice
	for i, choice := range lastStreamResponse.Choices {
		// Handle transition from thinking to content
		// only send `</think>` tag when previous thinking content has been sent
		if hasContent && !info.ThinkingContentInfo.SendLastThinkingContent && info.ThinkingContentInfo.HasSentThinkingContent {
			response := lastStreamResponse.Copy()
			for j := range response.Choices {
				response.Choices[j].Delta.SetContentString("\n</think>\n")
				response.Choices[j].Delta.ReasoningContent = nil
				response.Choices[j].Delta.Reasoning = nil
			}
			info.ThinkingContentInfo.SendLastThinkingContent = true
			if err := writeChatObject(c, info, response); err != nil {
				return err
			}
		}

		// Convert reasoning content to regular content if any
		if len(choice.Delta.GetReasoningContent()) > 0 {
			lastStreamResponse.Choices[i].Delta.SetContentString(choice.Delta.GetReasoningContent())
			lastStreamResponse.Choices[i].Delta.ReasoningContent = nil
			lastStreamResponse.Choices[i].Delta.Reasoning = nil
		} else if !hasThinkingContent && !hasContent {
			// flush thinking content
			lastStreamResponse.Choices[i].Delta.ReasoningContent = nil
			lastStreamResponse.Choices[i].Delta.Reasoning = nil
		}
	}

	return writeChatObject(c, info, lastStreamResponse)
}

func OaiStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, common.LogText("invalid response or response body"))
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}

	defer service.CloseResponseBodyGracefully(resp)

	model := info.UpstreamModelName
	var responseId string
	var createAt int64 = 0
	var systemFingerprint string
	var containStreamUsage bool
	var responseTextBuilder strings.Builder
	var toolCount int
	var wireOutput, audioOutput bool
	var usage = &dto.Usage{}
	nativeSpeed := info.IsSpeedBilling(c) && info.RelayFormat == types.RelayFormatOpenAI && info.RelayMode == relayconstant.RelayModeChatCompletions
	var reported *dto.Usage
	var lastStreamData string
	var pendingData string // only terminal candidates need native Chat lookahead
	var usageFrame string
	seenStreamToolCalls := make(map[string]struct{})
	var streamFunctionCallNames []string
	var streamFailure *types.NewAPIError
	formatFailed := false
	providerRejected := false

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		previousPending := pendingData
		pendingData = ""
		deferFrame := info.RelayFormat != types.RelayFormatOpenAI // protocol converters own final-chunk processing
		chat, envelope, decodeErr, envelopeErr := decodeChatStreamFrame(data)
		if envelopeErr == nil {
			if envelope.Usage != nil {
				// Usage frames are cumulative snapshots, not increments. Retain
				// them before a write fails or a later frame omits measurement.
				applyUsagePostProcessing(info, envelope.Usage, common.StringToByteSlice(data))
				if nativeSpeed {
					reported = service.MergeInterruptedOpenAIUsage(reported, envelope.Usage, false)
				}
				usage = dto.MergeUsageNonZero(usage, envelope.Usage)
				if dto.HasOpenAIUsageTokens(usage) {
					containStreamUsage = true
					usageFrame = data
				}
			}
			if upstreamError := envelope.Error; upstreamError != nil &&
				(upstreamError.Type != "" || upstreamError.Message != "" || upstreamError.Code != nil) {
				providerRejected = true
				common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
				streamFailure = types.WithOpenAIError(*upstreamError, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
			}
		}

		lastStreamData = data
		var finish bool
		if decodeErr == nil {
			finish = observeStreamChoices(info, chat.Choices, seenStreamToolCalls, &streamFunctionCallNames)
		}
		var frameOutput bool
		if info.RelayMode == relayconstant.RelayModeChatCompletions {
			var frameAudio bool
			frameOutput, frameAudio = inspectChatOutput(data, &responseTextBuilder)
			wireOutput = wireOutput || frameOutput
			audioOutput = audioOutput || frameAudio
		} else if finish && !deferFrame {
			frameOutput, _ = inspectChatOutput(data, nil)
		}
		if !deferFrame {
			// Never hold back the only output just because the provider combined
			// it with its finish_reason. The normal terminal still requires success.
			deferFrame = (finish && !frameOutput) || (envelope.Usage != nil && (decodeErr != nil || len(chat.Choices) == 0))
		}
		var err error
		switch info.RelayMode {
		case relayconstant.RelayModeChatCompletions:
			err = decodeErr
			if err == nil {
				info.ObserveResponseModel(chat.Model)
				err = ProcessStreamResponse(chat, &responseTextBuilder, &toolCount)
			}
		case relayconstant.RelayModeCompletions:
			var completion dto.CompletionsStreamResponse
			if err = common.UnmarshalJsonStr(data, &completion); err == nil {
				for _, choice := range completion.Choices {
					responseTextBuilder.WriteString(choice.Text)
				}
			}
		}
		if err != nil {
			logger.LogError(c, common.LogText("error processing stream token data: %s", err.Error()))
			sr.Error(err)
		}
		// Preserve wire order if a terminal candidate turns out not to be last.
		// Accounting above precedes any write that can close the connection.
		if previousPending != "" {
			if err := HandleStreamFormat(c, info, previousPending, info.ChannelSetting.ForceFormat, info.ChannelSetting.ThinkingToContent); err != nil {
				common.SysLog(common.LogText("error handling stream format: %s", err.Error()))
				formatFailed = true
				streamFailure = NewStreamResponseError(info, err)
				sr.Stop(streamFailure)
				return
			}
		}
		if providerRejected {
			sr.Stop(streamFailure)
			return
		}
		if deferFrame {
			pendingData = data
			return
		}
		if err := HandleStreamFormat(c, info, data, info.ChannelSetting.ForceFormat, info.ChannelSetting.ThinkingToContent); err != nil {
			formatFailed = true
			streamFailure = NewStreamResponseError(info, err)
			sr.Stop(streamFailure)
		}
	}, helper.WithFirstResponsePredicate(hasOpenAIStreamOutput))

	info.StreamStatus.RequireTerminal()
	if streamFailure == nil {
		streamFailure = info.StreamStatus.APIError()
	}
	if streamFailure == nil {
		streamFailure = service.RelayRequestCancellation(c)
	}
	if streamFailure == nil && info.StreamStatus.EndReason == relaycommon.StreamEndReasonClientGone {
		streamFailure = service.NewRelayClientGoneError(info.StreamStatus.EndError)
	}
	// A choice finish_reason can precede the usage frame or other choices.
	// Only the stream terminator establishes a clean upstream end.
	if streamFailure == nil && info.StreamStatus.EndReason != relaycommon.StreamEndReasonDone {
		status := http.StatusBadGateway
		if info.StreamStatus.EndReason == relaycommon.StreamEndReasonTimeout {
			status = http.StatusGatewayTimeout
		}
		streamFailure = types.NewOpenAIError(fmt.Errorf("upstream chat stream ended before a terminal event"), types.ErrorCodeBadResponse, status, types.ErrOptionWithSkipRetry())
	}

	// 处理最后的响应
	if err := handleLastResponse(lastStreamData, &responseId, &createAt, &systemFingerprint, &model, &usage,
		&containStreamUsage); err != nil {
		logger.LogError(c, common.LogText("error handling last response: %s", err.Error()))
	}

	if usageFrame == "" {
		usageFrame = lastStreamData
	}

	hasGeneratedOutput := wireOutput || responseTextBuilder.Len() > 0 || toolCount > 0
	// Keep the provider snapshot separate from the estimate built for a
	// successful response. A final write can still fail after [DONE].
	measured := usage
	if !containStreamUsage {
		if !audioOutput && (streamFailure == nil || hasGeneratedOutput && !info.IsSpeedBilling(c)) {
			usage = service.ResponseText2Usage(c, responseTextBuilder.String(), info.UpstreamModelName, info.GetEstimatePromptTokens())
			usage.CompletionTokens += toolCount * 7
			usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
		} else {
			usage = nil
		}
	}

	if (!containStreamUsage && audioOutput) || (containStreamUsage && usage.CompletionTokens == 0 && (usage.PromptTokens == 0 || hasGeneratedOutput)) {
		// A terminal event or an early prompt snapshot does not measure later
		// output. Retain every native fact, but do not settle zero or only the
		// old prompt after observing work whose quantity is still unavailable.
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
		if streamFailure == nil {
			streamFailure = types.NewOpenAIError(fmt.Errorf("upstream chat usage is incomplete for observed output"), types.ErrorCodeBadResponse, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
		}
	}

	applyUsagePostProcessing(info, usage, common.StringToByteSlice(usageFrame))

	for _, name := range streamFunctionCallNames {
		info.CountBillableToolCall(dto.BuildInCallFunctionCall, name)
	}

	if streamFailure != nil && !formatFailed && !providerRejected && !info.StreamStatus.ClientGone() && !isClientGoneStreamError(streamFailure) && service.RelayRequestCancellation(c) == nil {
		// A provider-declared failure can arrive while a valid output frame is
		// buffered. Flush that frame only while client delivery is still usable.
		if pendingData != "" {
			if err := HandleStreamFormat(c, info, pendingData, info.ChannelSetting.ForceFormat, info.ChannelSetting.ThinkingToContent); err != nil {
				streamFailure = NewStreamResponseError(info, err)
			}
		}
	}
	if streamFailure == nil && info.RelayFormat == types.RelayFormatOpenAI && pendingData != "" {
		if err := sendStreamData(c, info, pendingData, info.ChannelSetting.ForceFormat, info.ChannelSetting.ThinkingToContent); err != nil {
			streamFailure = NewStreamResponseError(info, err)
		}
	}
	if streamFailure == nil {
		if err := HandleFinalResponse(c, info, lastStreamData, responseId, createAt, model, systemFingerprint, usage, containStreamUsage); err != nil {
			streamFailure = NewStreamResponseError(info, err)
		}
	}
	if streamFailure != nil {
		if nativeSpeed {
			// A choice finish_reason is not the stream terminator. Only real
			// wire output, not toolCount scaffolding, supports a fixed price.
			info.SpeedBillingInterrupted = true
			usage = info.InterruptedOpenAIWireUsage(reported, wireOutput)
		} else if info.IsSpeedBilling(c) && info.StreamStatus.ResponseOutcome() != string(relaycommon.ResponseOutcomeCompleted) {
			usage = info.InterruptedStreamUsage(measured, hasGeneratedOutput)
		} else if !containStreamUsage && !hasGeneratedOutput {
			usage = nil
		}
		common.SetContextKey(c, constant.ContextKeyStreamErrorHandled, true)
		info.StreamStatus.SetAPIError(streamFailure)
		if !info.StreamStatus.ClientGone() && !isClientGoneStreamError(streamFailure) && service.RelayRequestCancellation(c) == nil {
			if err := HandleStreamFailure(c, info, streamFailure); err != nil {
				info.StreamStatus.RecordError(err.Error())
				if helper.IsStreamWriteError(err) {
					streamFailure = NewStreamResponseError(info, err)
				}
			}
		}
		return usage, types.NewError(streamFailure, streamFailure.GetErrorCode(), types.ErrOptionWithSkipRetry())
	}

	return usage, nil
}

type chatStreamEnvelope struct {
	Usage *dto.Usage         `json:"usage"`
	Error *types.OpenAIError `json:"error"`
}

func decodeChatStreamFrame(data string) (dto.ChatCompletionsStreamResponse, chatStreamEnvelope, error, error) {
	var frame struct {
		dto.ChatCompletionsStreamResponse
		Error *types.OpenAIError `json:"error"`
	}
	if err := common.UnmarshalJsonStr(data, &frame); err == nil {
		return frame.ChatCompletionsStreamResponse, chatStreamEnvelope{Usage: frame.Usage, Error: frame.Error}, nil, nil
	}
	// A provider's malformed choice must not discard valid usage or a rejection.
	// Conversely, a malformed error member must not discard a valid choice.
	var chat dto.ChatCompletionsStreamResponse
	var envelope chatStreamEnvelope
	chatErr := common.UnmarshalJsonStr(data, &chat)
	envelopeErr := common.UnmarshalJsonStr(data, &envelope)
	return chat, envelope, chatErr, envelopeErr
}

// observeStreamChoices collects billable function call names and records the
// finish reason facts used by health sampling from one parsed chunk.
func observeStreamChoices(info *relaycommon.RelayInfo, choices []dto.ChatCompletionsStreamResponseChoice, seen map[string]struct{}, names *[]string) (finish bool) {
	for _, choice := range choices {
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			if *choice.FinishReason == constant.FinishReasonContentFilter {
				info.PerformanceBusinessRejection = true
			}
			info.StreamStatus.MarkCompleted()
			finish = true
		}
		for i, tc := range choice.Delta.ToolCalls {
			name := strings.TrimSpace(tc.Function.Name)
			if name == "" {
				continue
			}
			toolIdx := i
			if tc.Index != nil {
				toolIdx = *tc.Index
			}
			fallbackKey := fmt.Sprintf("index\x00%d\x00%d\x00%s", choice.Index, toolIdx, name)
			activeKey := fmt.Sprintf("active\x00%d\x00%d\x00%s", choice.Index, toolIdx, name)
			callID := strings.TrimSpace(tc.ID)
			if callID != "" {
				idKey := fmt.Sprintf("id\x00%d\x00%s", choice.Index, callID)
				if _, ok := seen[idKey]; ok {
					continue
				}
				seen[idKey] = struct{}{}
				seen[activeKey] = struct{}{}
				if _, delayedID := seen[fallbackKey]; delayedID {
					delete(seen, fallbackKey)
					continue
				}
			} else {
				if _, ok := seen[fallbackKey]; ok {
					continue
				}
				if _, ok := seen[activeKey]; ok {
					continue
				}
				seen[fallbackKey] = struct{}{}
				seen[activeKey] = struct{}{}
			}
			*names = append(*names, name)
		}
	}
	return finish
}

func OpenaiHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	info.NativeBufferedOpenAIChatUsage = false
	defer service.CloseResponseBodyGracefully(resp)

	var simpleResponse dto.OpenAITextResponse
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	logger.LogDebug(c, "upstream response body: %s", responseBody)
	// Unmarshal to simpleResponse
	if info.ChannelType == constant.ChannelTypeOpenRouter && info.ChannelOtherSettings.IsOpenRouterEnterprise() {
		// 尝试解析为 openrouter enterprise
		var enterpriseResponse openrouter.OpenRouterEnterpriseResponse
		err = common.Unmarshal(responseBody, &enterpriseResponse)
		if err != nil {
			common.SetContextKey(c, constant.ContextKeyUpstreamResponseDecodeFailed, true)
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		if enterpriseResponse.Success {
			responseBody = enterpriseResponse.Data
		} else {
			if common.IsPrivateKeyDiagnosticLog(c) {
				logger.LogError(c, "openrouter enterprise request unsuccessful")
			} else {
				logger.LogError(c, common.LogText("openrouter enterprise response success=false, data: %s", enterpriseResponse.Data))
			}
			return nil, types.NewOpenAIError(fmt.Errorf("openrouter response success=false"), types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
	}

	err = common.Unmarshal(responseBody, &simpleResponse)
	if err != nil {
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseDecodeFailed, true)
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	if oaiError := simpleResponse.GetOpenAIError(); oaiError != nil && oaiError.Type != "" {
		common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
		return nil, types.WithOpenAIError(*oaiError, resp.StatusCode)
	}

	info.ObserveResponseModel(simpleResponse.Model)
	for _, choice := range simpleResponse.Choices {
		if choice.FinishReason == constant.FinishReasonContentFilter {
			info.PerformanceBusinessRejection = true
			common.SetContextKey(c, constant.ContextKeyAdminRejectReason, "openai_finish_reason=content_filter")
			break
		}
	}

	for _, choice := range simpleResponse.Choices {
		for _, tc := range choice.Message.ParseToolCalls() {
			info.CountBillableToolCall(dto.BuildInCallFunctionCall, tc.Function.Name)
		}
	}
	info.ApplyVendorToolUsage(responseBody)

	forceFormat := false
	if info.ChannelSetting.ForceFormat {
		forceFormat = true
	}

	observedNativeUsage := resp.StatusCode == http.StatusOK && hasNativeBufferedChatUsage(info, responseBody, &simpleResponse)
	// Restrict the new strict-mode provenance check to this native wire contract;
	// converted and legacy-off billing retain their existing behaviour.
	if info.OutputReservation != nil && info.OutputReservation.Mode == "enforce" &&
		!info.IsStream && info.ChannelType == constant.ChannelTypeOpenAI &&
		info.RelayMode == relayconstant.RelayModeChatCompletions && info.RelayFormat == types.RelayFormatOpenAI &&
		info.GetFinalRequestRelayFormat() == types.RelayFormatOpenAI &&
		!hasConfirmedBufferedChatTokenCounts(responseBody, &simpleResponse) {
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageUnconfirmed, true)
	}

	usageModified := false
	if simpleResponse.Usage.PromptTokens == 0 {
		// Estimation provenance is needed by strict reservation and recovery too,
		// not only the diagnostic UI. Legacy-off price calculation stays unchanged.
		common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
		completionTokens := simpleResponse.Usage.CompletionTokens
		if completionTokens == 0 {
			for _, choice := range simpleResponse.Choices {
				ctkm := tokenkit.Count(info.UpstreamModelName, choice.Message.StringContent()+choice.Message.GetReasoningContent())
				completionTokens += ctkm
			}
		}
		fallbackUsage := &dto.Usage{
			PromptTokens:     info.GetEstimatePromptTokens(),
			CompletionTokens: completionTokens,
			TotalTokens:      info.GetEstimatePromptTokens() + completionTokens,
		}
		simpleResponse.Usage = *fallbackUsage
		usageModified = true
	}

	applyUsagePostProcessing(info, &simpleResponse.Usage, responseBody)

	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		if usageModified {
			usageJSON, err := common.Marshal(simpleResponse.Usage)
			if err != nil {
				return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			}
			responseBody, err = ojson.SetRawBytes(responseBody, "usage", usageJSON)
			if err != nil {
				return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
			}
		}
		if forceFormat {
			responseBody, err = common.Marshal(simpleResponse)
			if err != nil {
				return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
			}
		} else {
			break
		}
	case types.RelayFormatClaude:
		convertResult, err := service.ConvertResponse(c, info, types.RelayFormatClaude, &simpleResponse)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		claudeRespStr, err := common.Marshal(convertResult.Value)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		responseBody = claudeRespStr
	case types.RelayFormatGemini:
		convertResult, err := service.ConvertResponse(c, info, types.RelayFormatGemini, &simpleResponse)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		geminiRespStr, err := common.Marshal(convertResult.Value)
		if err != nil {
			return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		responseBody = geminiRespStr
	}

	service.IOCopyBytesGracefully(c, resp, responseBody)
	info.NativeBufferedOpenAIChatUsage = observedNativeUsage

	return &simpleResponse.Usage, nil
}
