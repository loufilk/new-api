package claude

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/tokenkit"

	"github.com/gin-gonic/gin"
)

func stopReasonClaude2OpenAI(reason string) string {
	return relayconvert.StopReasonClaudeToOpenAI(reason)
}

func maybeMarkClaudeRefusal(c *gin.Context, info *relaycommon.RelayInfo, stopReason string) {
	if c == nil {
		return
	}
	if strings.EqualFold(stopReason, "refusal") {
		info.PerformanceBusinessRejection = true
		common.SetContextKey(c, constant.ContextKeyAdminRejectReason, "claude_stop_reason=refusal")
	}
}

func StreamResponseClaude2OpenAI(claudeResponse *dto.ClaudeResponse) *dto.ChatCompletionsStreamResponse {
	return relayconvert.StreamResponseClaude2OpenAI(claudeResponse)
}

func ResponseClaude2OpenAI(claudeResponse *dto.ClaudeResponse) *dto.OpenAITextResponse {
	return relayconvert.ResponseClaude2OpenAI(claudeResponse)
}

type ClaudeResponseInfo = relayconvert.ClaudeResponseInfo

func cacheCreationTokensForOpenAIUsage(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	openAIUsage := relayconvert.UsageFromClaudeUsage(usage)
	if openAIUsage == nil {
		return 0
	}
	return openAIUsage.PromptTokens - usage.PromptTokens - usage.PromptTokensDetails.CachedTokens
}

func buildOpenAIStyleUsageFromClaudeUsage(usage *dto.Usage) dto.Usage {
	mapped := relayconvert.UsageFromClaudeUsage(usage)
	if mapped == nil {
		return dto.Usage{}
	}
	return *mapped
}

func buildMessageDeltaPatchUsage(claudeResponse *dto.ClaudeResponse, claudeInfo *ClaudeResponseInfo) *dto.ClaudeUsage {
	return relayconvert.BuildMessageDeltaPatchUsage(claudeResponse, claudeInfo)
}

func shouldSkipClaudeMessageDeltaUsagePatch(info *relaycommon.RelayInfo) bool {
	if model_setting.GetGlobalSettings().PassThroughRequestEnabled {
		return true
	}
	if info == nil {
		return false
	}
	return info.ChannelSetting.PassThroughBodyEnabled
}

func patchClaudeMessageDeltaUsageData(data string, usage *dto.ClaudeUsage) string {
	return relayconvert.PatchClaudeMessageDeltaUsageData(data, usage)
}

func FormatClaudeResponseInfo(claudeResponse *dto.ClaudeResponse, oaiResponse *dto.ChatCompletionsStreamResponse, claudeInfo *ClaudeResponseInfo) bool {
	return relayconvert.FormatClaudeResponseInfo(claudeResponse, oaiResponse, claudeInfo)
}

// Keep provider token counters independent from the output observed by the
// client. Text, tool arguments and tool counts enter fallback metering only
// after their protocol frame was written and flushed successfully.
func prepareClaudeFrame(info *relaycommon.RelayInfo, frame *dto.ClaudeResponse, chat *dto.ChatCompletionsStreamResponse, observed *ClaudeResponseInfo) bool {
	if frame.Type == "content_block_start" || frame.Type == "content_block_delta" {
		// Provider progress isn't delivery. Some converters hold this frame
		// until a later event, but the stream has already started.
		observed.StreamStarted = true
		observed.FinalOutputUsageReported = false
		if chat != nil {
			chat.Id, chat.Created, chat.Model = observed.ResponseId, observed.Created, observed.Model
		}
		return true
	}
	countClaudeStreamBillableTools(info, frame)
	return FormatClaudeResponseInfo(frame, chat, observed)
}

func deliveredClaudeFrame(info *relaycommon.RelayInfo, frame *dto.ClaudeResponse, observed *ClaudeResponseInfo) {
	if frame.Type == "content_block_start" || frame.Type == "content_block_delta" {
		FormatClaudeResponseInfo(frame, nil, observed)
		countClaudeStreamBillableTools(info, frame)
	}
}

func HandleStreamResponseData(c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo, data string) *types.NewAPIError {
	var claudeResponse dto.ClaudeResponse
	err := common.UnmarshalJsonStr(data, &claudeResponse)
	if err != nil {
		common.SysLog(common.LogText("error unmarshalling stream response: %s", err.Error()))
		return types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	if claudeError := claudeResponse.GetClaudeError(); claudeError != nil && claudeError.Type != "" {
		common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
		return types.WithProviderClaudeError(*claudeError, http.StatusInternalServerError)
	}
	if claudeResponse.Type == "message_start" && claudeResponse.Message != nil {
		info.ObserveResponseModel(claudeResponse.Message.Model)
	}
	if claudeResponse.StopReason != "" {
		maybeMarkClaudeRefusal(c, info, claudeResponse.StopReason)
	}
	if claudeResponse.Delta != nil && claudeResponse.Delta.StopReason != nil {
		maybeMarkClaudeRefusal(c, info, *claudeResponse.Delta.StopReason)
	}
	if info.RelayFormat == types.RelayFormatClaude {
		prepareClaudeFrame(info, &claudeResponse, nil, claudeInfo)

		if claudeResponse.Type == "message_start" {
			// message_start, 获取usage
			if claudeResponse.Message != nil {
				info.UpstreamModelName = claudeResponse.Message.Model
			}
		} else if claudeResponse.Type == "message_delta" {
			// 确保 message_delta 的 usage 包含完整的 input_tokens 和 cache 相关字段
			// 解决 AWS Bedrock 等上游返回的 message_delta 缺少这些字段的问题
			if !shouldSkipClaudeMessageDeltaUsagePatch(info) {
				data = patchClaudeMessageDeltaUsageData(data, buildMessageDeltaPatchUsage(&claudeResponse, claudeInfo))
			}
		}
		if err := helper.ClaudeChunkData(c, claudeResponse, data); err != nil {
			return service.NewRelayClientGoneError(err)
		}
		if claudeResponse.Type == "message_stop" {
			info.StreamStatus.MarkCompleted()
		}
	} else if info.RelayFormat == types.RelayFormatOpenAI {
		state, err := claudeToChatStreamState(info)
		if err != nil {
			return types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		response, err := state.ConvertChunk(&claudeResponse)
		if err != nil {
			return types.NewError(err, types.ErrorCodeBadResponseBody)
		}

		prepareClaudeFrame(info, &claudeResponse, response, claudeInfo)
		if response != nil {
			response.Id, response.Created, response.Model = claudeInfo.ResponseId, claudeInfo.Created, claudeInfo.Model
			if err := helper.ObjectData(c, response); err != nil {
				if helper.IsStreamWriteError(err) {
					return service.NewRelayClientGoneError(err)
				}
				return types.NewError(err, types.ErrorCodeJsonMarshalFailed)
			}
		}
		if claudeResponse.Type == "message_stop" {
			// Chat writes [DONE] after the transport has been checked. The
			// stop itself can still carry a finish reason to deliver first.
			info.StreamStatus.MarkCompleted()
		}
		if response == nil {
			return nil
		}
	} else if info.RelayFormat == types.RelayFormatGemini {
		state, err := claudeToGeminiStreamState(info)
		if err != nil {
			return types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		// Preserve provider counters even when conversion or delivery fails.
		// Only sendGeminiStreamResults records delivered text and tool calls.
		prepareClaudeFrame(info, &claudeResponse, nil, claudeInfo)
		results, err := service.ConvertStreamResponseChunk(c, info, state, &claudeResponse)
		if err != nil {
			return types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		if failure := sendGeminiStreamResults(c, info, claudeInfo, results); failure != nil {
			return failure
		}
		if claudeResponse.Type == "message_stop" {
			// A pending functionCall may be the first downstream write.
			// Do not make completion sticky until it has also flushed.
			// A usage-only message_delta need not produce a chunk, so give
			// Gemini the final counters here.
			usage := buildOpenAIStyleUsageFromClaudeUsage(claudeInfo.Usage)
			state.SetUsage(&usage)
			final, err := service.FinalizeStreamResponse(c, info, state)
			if err != nil {
				return types.NewError(err, types.ErrorCodeBadResponseBody)
			}
			if failure := sendGeminiStreamResults(c, info, claudeInfo, final); failure != nil {
				return failure
			}
			info.StreamStatus.MarkCompleted()
		}
		return nil
	} else {
		return nil
	}
	deliveredClaudeFrame(info, &claudeResponse, claudeInfo)
	return nil
}

func claudeToChatStreamState(info *relaycommon.RelayInfo) (*relayconvert.ClaudeToChatStreamState, error) {
	if info != nil && info.ClaudeToChatStreamState != nil {
		state, ok := info.ClaudeToChatStreamState.(*relayconvert.ClaudeToChatStreamState)
		if !ok || state == nil {
			return nil, fmt.Errorf("invalid Claude-to-Chat stream state %T", info.ClaudeToChatStreamState)
		}
		return state, nil
	}

	state := relayconvert.NewClaudeToChatStreamState()
	if info != nil {
		info.ClaudeToChatStreamState = state
	}
	return state, nil
}

func claudeToGeminiStreamState(info *relaycommon.RelayInfo) (*relayconvert.ResponseStreamState, error) {
	if info != nil && info.ChatToGeminiStreamState != nil {
		state, ok := info.ChatToGeminiStreamState.(*relayconvert.ResponseStreamState)
		if !ok || state == nil {
			return nil, fmt.Errorf("invalid Claude-to-Gemini stream state %T", info.ChatToGeminiStreamState)
		}
		return state, nil
	}

	state, err := relayconvert.NewResponseStreamState(types.RelayFormatClaude, types.RelayFormatGemini, relayconvert.ResponseStreamOptions{})
	if err != nil {
		return nil, err
	}
	if info != nil {
		info.ChatToGeminiStreamState = state
	}
	return state, nil
}

func sendGeminiStreamResults(c *gin.Context, info *relaycommon.RelayInfo, observed *ClaudeResponseInfo, results []relayconvert.ResponseResult) *types.NewAPIError {
	for _, result := range results {
		geminiResponse, ok := result.Value.(*dto.GeminiChatResponse)
		if !ok {
			return types.NewError(fmt.Errorf("expected Gemini stream response, got %T", result.Value), types.ErrorCodeBadResponseBody)
		}
		if geminiResponse == nil {
			continue
		}
		data, err := common.Marshal(geminiResponse)
		if err != nil {
			return types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		if err := helper.StringData(c, string(data)); err != nil {
			return service.NewRelayClientGoneError(err)
		}
		// Gemini buffers tool arguments until it can deliver an atomic
		// functionCall. Meter the emitted parts after the write, rather than
		// the source Claude frame that happened to flush the converter.
		for _, candidate := range geminiResponse.Candidates {
			for _, part := range candidate.Content.Parts {
				observed.ResponseText.WriteString(part.Text)
				if call := part.FunctionCall; call != nil {
					observed.ResponseText.WriteString(call.FunctionName)
					// These arguments were successfully marshaled in data above.
					arguments, _ := common.Marshal(call.Arguments)
					observed.ResponseText.Write(arguments)
					observed.ToolUseCount++
					info.CountBillableToolCall(dto.BuildInCallToolUse, call.FunctionName)
				}
			}
		}
	}
	return nil
}

func countClaudeStreamBillableTools(info *relaycommon.RelayInfo, claudeResponse *dto.ClaudeResponse) {
	if claudeResponse == nil {
		return
	}
	if claudeResponse.Type == "content_block_start" && claudeResponse.ContentBlock != nil {
		countClaudeContentBlockTools(info, claudeResponse.ContentBlock)
	}
	if claudeResponse.Type == "message_delta" && claudeResponse.Usage != nil {
		// message_delta usage is cumulative, so the last report wins.
		recordClaudeServerToolUse(info, claudeResponse.Usage.ServerToolUse)
	}
}

// countClaudeContentBlockTools counts the billable tool calls of one content
// block. On a channel whose upstream prices search itself
// (WebSearchBillingKey), every web_search_tool_result that carries results
// bills one search: usage.server_tool_use replaces that count when reported,
// and it stands when a stream ends before message_delta.
func countClaudeContentBlockTools(info *relaycommon.RelayInfo, block *dto.ClaudeMediaMessage) {
	switch block.Type {
	case "tool_use":
		info.CountBillableToolCall(dto.BuildInCallToolUse, block.Name)
	case "web_search_tool_result":
		if _, delivered := block.Content.([]any); delivered && info.WebSearchBillingKey != "" {
			info.CountBillableToolCall(dto.BuildInCallWebSearchCall, "")
		}
	}
}

// recordClaudeServerToolUse bills the server tool requests Anthropic reports
// in usage.server_tool_use. Searches and fetches use the channel's own keys
// when its adaptor sets them; otherwise web_fetch, code_execution, and
// tool_search have no built-in price and bill only once an operator prices
// them.
func recordClaudeServerToolUse(info *relaycommon.RelayInfo, serverToolUse *dto.ClaudeServerToolUse) {
	if info == nil || serverToolUse == nil {
		return
	}
	for name, count := range map[string]int{
		cmp.Or(info.WebSearchBillingKey, dto.BuildInToolWebSearch): serverToolUse.WebSearchRequests,
		cmp.Or(info.WebFetchBillingKey, "web_fetch"):               serverToolUse.WebFetchRequests,
		"code_execution": serverToolUse.CodeExecutionRequests,
		"tool_search":    serverToolUse.ToolSearchRequests,
	} {
		if count > 0 {
			info.SetBillableToolCount(name, count)
		}
	}
}

// Calculate the success-only fallback separately from provider evidence. A
// protocol that sends a final usage frame may still fail during that write.
func finalClaudeStreamUsage(info *relaycommon.RelayInfo, observed *ClaudeResponseInfo, hostedInput bool) *dto.Usage {
	input, output := observed.Usage.PromptTokens, observed.Usage.CompletionTokens
	// Cache reads and writes also account for input on fully cached prompts.
	if buildOpenAIStyleUsageFromClaudeUsage(observed.Usage).PromptTokens == 0 {
		input = info.GetEstimatePromptTokens()
	}

	// A message_start count can be just the first token. For delivered tools
	// only, fill the gap when no cumulative output count followed; never add
	// the estimate to that count or replace a provider's delta with a guess.
	missingOutput := output == 0 && observed.ResponseText.Len() > 0
	if observed.ToolUseCount > 0 || hostedInput {
		missingOutput = !observed.DeltaOutputUsageReported
	}
	if missingOutput || !observed.Done {
		// The per-tool framing estimate is separate from any per-call price.
		estimate := tokenkit.Estimate(info.UpstreamModelName, observed.ResponseText.String()) + observed.ToolUseCount*40
		output = max(output, estimate)
	}
	return observed.StreamUsageWithFallback(input, output)
}

func commitClaudeStreamUsage(c *gin.Context, observed *ClaudeResponseInfo, usage *dto.Usage) {
	if !observed.FinalOutputUsageReported {
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageUnconfirmed, true)
	}
	if usage.PromptTokens != observed.Usage.PromptTokens || usage.CompletionTokens != observed.Usage.CompletionTokens {
		common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
	}
	observed.Usage = usage
}

// HandleStreamFinalResponse commits fallback usage only after every required
// downstream frame has flushed. Failure leaves the provider snapshot intact.
func HandleStreamFinalResponse(c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo) *types.NewAPIError {
	usage := finalClaudeStreamUsage(info, claudeInfo, false)
	if info.RelayFormat == types.RelayFormatOpenAI {
		var err error
		if info.ShouldIncludeUsage {
			openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(usage)
			response := helper.GenerateFinalUsageResponse(claudeInfo.ResponseId, claudeInfo.Created, info.UpstreamModelName, openAIUsage)
			err = helper.ObjectData(c, response)
		}
		if err == nil {
			err = helper.StringData(c, "[DONE]")
		}
		if err != nil {
			if !helper.IsStreamWriteError(err) {
				return types.NewError(err, types.ErrorCodeJsonMarshalFailed)
			}
			info.StreamStatus.MarkDeliveryCancelled(err)
			return service.NewRelayClientGoneError(err)
		}
	}
	commitClaudeStreamUsage(c, claudeInfo, usage)
	return nil
}

// StreamTerminalError validates the Claude protocol independently of how the
// SSE/SDK transport ended. A clean transport EOF is not a message_stop.
func StreamTerminalError(c *gin.Context, info *relaycommon.RelayInfo, sourceErr error) *types.NewAPIError {
	if stopped := service.RelayRequestCancellation(c); stopped != nil {
		return stopped
	}
	if info.StreamStatus.ClientGone() {
		return service.NewRelayClientGoneError(info.StreamStatus.EndError)
	}
	if info.StreamStatus == nil {
		return types.NewErrorWithStatusCode(errors.New("missing Claude stream status"), types.ErrorCodeBadResponse, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
	}
	if sourceErr == nil && info.StreamStatus.ResponseOutcome() == string(relaycommon.ResponseOutcomeCompleted) {
		return nil
	}
	status := http.StatusBadGateway
	if info.StreamStatus.EndReason == relaycommon.StreamEndReasonTimeout || errors.Is(sourceErr, context.DeadlineExceeded) {
		status = http.StatusGatewayTimeout
	}
	if sourceErr == nil {
		sourceErr = fmt.Errorf("upstream Claude stream ended before message_stop")
	}
	return types.NewErrorWithStatusCode(sourceErr, types.ErrorCodeBadResponse, status, types.ErrOptionWithSkipRetry())
}

// InterruptedStreamUsage keeps native evidence without synthesizing a normal
// terminal. Text produced without a measured output count belongs in review.
func InterruptedStreamUsage(c *gin.Context, info *relaycommon.RelayInfo, observed *ClaudeResponseInfo, failure *types.NewAPIError) *dto.Usage {
	info.StreamStatus.SetAPIError(failure)
	if failure.GetErrorCode() == service.ClientGoneErrorCode {
		info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, failure)
		info.StreamStatus.MarkCancelled()
	} else {
		info.StreamStatus.MarkFailed(string(failure.GetErrorCode()), string(failure.GetErrorType()), failure.StatusCode)
	}
	common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
	missingFinalUsage := !observed.FinalOutputUsageReported || observed.Usage == nil
	missingOutputCount := observed.ResponseText.Len() != 0 && (observed.Usage == nil || observed.Usage.CompletionTokens == 0)
	if (observed.StreamStarted || observed.ResponseText.Len() != 0) && (missingFinalUsage || missingOutputCount) {
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
	}
	if observed.Usage != nil {
		observed.Usage.UsageSemantic = "anthropic"
		observed.Usage.TotalTokens = observed.Usage.PromptTokens + observed.Usage.CompletionTokens
	}
	if info.IsSpeedBilling(c) {
		// The finalizer marks unfinished streams as estimated even when the
		// provider already reported a partial input/output snapshot.
		return info.InterruptedStreamUsage(observed.Usage, observed.ResponseText.Len() > 0)
	}
	if !dto.HasOpenAIUsageTokens(observed.Usage) {
		return nil
	}
	relayconvert.FinalizeClaudeStreamBillingUsage(observed)
	return observed.Usage
}

// FailStream accounts for an interrupted SSE or Bedrock Chat/Messages stream
// and writes at most one protocol-shaped failure; it never sends a normal end.
func FailStream(c *gin.Context, info *relaycommon.RelayInfo, observed *ClaudeResponseInfo, failure *types.NewAPIError) (*dto.Usage, *types.NewAPIError) {
	if canReturnClaudeFailure(c, info, observed, failure) {
		return nil, failure
	}
	usage := InterruptedStreamUsage(c, info, observed, failure)
	common.SetContextKey(c, constant.ContextKeyStreamErrorHandled, true)
	if service.RelayRequestCancellation(c) == nil && !info.StreamStatus.ClientGone() {
		if err := openai.HandleStreamFailure(c, info, failure); err != nil && helper.IsStreamWriteError(err) {
			failure = service.NewRelayClientGoneError(err)
			info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonClientGone, err)
		}
	}
	return usage, types.NewError(failure, failure.GetErrorCode(), types.ErrOptionWithSkipRetry())
}

func ClaudeStreamHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	claudeInfo := &ClaudeResponseInfo{
		ResponseId:   helper.GetResponseID(c),
		Created:      common.GetTimestamp(),
		Model:        info.UpstreamModelName,
		ResponseText: strings.Builder{},
		Usage:        &dto.Usage{},
	}
	var err *types.NewAPIError
	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		err = HandleStreamResponseData(c, info, claudeInfo, data)
		if err != nil {
			sr.Stop(err)
		}
	})
	info.StreamStatus.RequireTerminal()
	if err == nil {
		err = info.StreamStatus.APIError()
	}
	if err == nil {
		err = StreamTerminalError(c, info, nil)
	}
	if err != nil {
		return FailStream(c, info, claudeInfo, err)
	}

	if failure := HandleStreamFinalResponse(c, info, claudeInfo); failure != nil {
		return FailStream(c, info, claudeInfo, failure)
	}
	return claudeInfo.Usage, nil
}

func HandleClaudeResponseData(c *gin.Context, info *relaycommon.RelayInfo, claudeInfo *ClaudeResponseInfo, httpResp *http.Response, data []byte) *types.NewAPIError {
	var claudeResponse dto.ClaudeResponse
	err := common.Unmarshal(data, &claudeResponse)
	if err != nil {
		common.SetContextKey(c, constant.ContextKeyUpstreamResponseDecodeFailed, true)
		return types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	if claudeError := claudeResponse.GetClaudeError(); claudeError != nil && claudeError.Type != "" {
		common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
		return types.WithProviderClaudeError(*claudeError, http.StatusInternalServerError)
	}
	info.ObserveResponseModel(claudeResponse.Model)
	maybeMarkClaudeRefusal(c, info, claudeResponse.StopReason)
	if claudeInfo.Usage == nil {
		claudeInfo.Usage = &dto.Usage{}
	}
	if claudeResponse.Usage != nil {
		claudeInfo.Usage.PromptTokens = claudeResponse.Usage.InputTokens
		claudeInfo.Usage.CompletionTokens = claudeResponse.Usage.OutputTokens
		claudeInfo.Usage.TotalTokens = claudeResponse.Usage.InputTokens + claudeResponse.Usage.OutputTokens
		claudeInfo.Usage.UsageSemantic = "anthropic"
		claudeInfo.Usage.BillingUsage = dto.CloneBillingUsage(claudeResponse.Usage.BillingUsage)
		if claudeInfo.Usage.BillingUsage == nil {
			claudeInfo.Usage.BillingUsage = dto.NewClaudeMessagesBillingUsage(claudeResponse.Usage)
		}
		claudeInfo.Usage.PromptTokensDetails.CachedTokens = claudeResponse.Usage.CacheReadInputTokens
		claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens = claudeResponse.Usage.CacheCreationInputTokens
		claudeInfo.Usage.ClaudeCacheCreation5mTokens = claudeResponse.Usage.GetCacheCreation5mTokens()
		claudeInfo.Usage.ClaudeCacheCreation1hTokens = claudeResponse.Usage.GetCacheCreation1hTokens()
		claudeInfo.Usage.CompletionTokenDetails.ReasoningTokens = claudeResponse.Usage.GetThinkingTokens()
	}
	var responseData []byte
	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		openaiResponse := ResponseClaude2OpenAI(&claudeResponse)
		openaiResponse.Usage = buildOpenAIStyleUsageFromClaudeUsage(claudeInfo.Usage)
		responseData, err = common.Marshal(openaiResponse)
		if err != nil {
			return types.NewError(err, types.ErrorCodeBadResponseBody)
		}
	case types.RelayFormatOpenAIResponses:
		convertResult, err := service.ConvertResponse(c, info, types.RelayFormatOpenAIResponses, &claudeResponse)
		if err != nil {
			return types.NewError(err, types.ErrorCodeBadResponseBody)
		}
		responsesResponse, ok := convertResult.Value.(*dto.OpenAIResponsesResponse)
		if !ok {
			return types.NewError(fmt.Errorf("expected OpenAI Responses response, got %T", convertResult.Value), types.ErrorCodeBadResponseBody)
		}
		if responseID := helper.GetResponseID(c); responseID != "" {
			responsesResponse.ID = responseID
		}
		responseData, err = common.Marshal(responsesResponse)
		if err != nil {
			return types.NewError(err, types.ErrorCodeBadResponseBody)
		}
	case types.RelayFormatClaude:
		responseData = data
	case types.RelayFormatGemini:
		{
			convertResult, convertErr := service.ConvertResponse(c, info, types.RelayFormatGemini, &claudeResponse)
			if convertErr != nil {
				return types.NewError(convertErr, types.ErrorCodeBadResponseBody)
			}
			geminiResponse, ok := convertResult.Value.(*dto.GeminiChatResponse)
			if !ok {
				return types.NewError(fmt.Errorf("expected Gemini generateContent response, got %T", convertResult.Value), types.ErrorCodeBadResponseBody)
			}
			responseData, err = common.Marshal(geminiResponse)
			if err != nil {
				return types.NewError(err, types.ErrorCodeBadResponseBody)
			}
		}
	}

	for i := range claudeResponse.Content {
		countClaudeContentBlockTools(info, &claudeResponse.Content[i])
	}
	if claudeResponse.Usage != nil {
		recordClaudeServerToolUse(info, claudeResponse.Usage.ServerToolUse)
	}

	service.IOCopyBytesGracefully(c, httpResp, responseData)
	return nil
}

func ClaudeHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	defer service.CloseResponseBodyGracefully(resp)

	claudeInfo := &ClaudeResponseInfo{
		ResponseId:   helper.GetResponseID(c),
		Created:      common.GetTimestamp(),
		Model:        info.UpstreamModelName,
		ResponseText: strings.Builder{},
		Usage:        &dto.Usage{},
	}
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeReadResponseBodyFailed)
	}
	logger.LogDebug(c, "responseBody: %s", responseBody)
	handleErr := HandleClaudeResponseData(c, info, claudeInfo, resp, responseBody)
	if handleErr != nil {
		return nil, handleErr
	}
	return claudeInfo.Usage, nil
}

// A rejection before the first write can still use normal routing. Never
// retry an ambiguous submission or a stream with native usage evidence.
func canReturnClaudeFailure(c *gin.Context, info *relaycommon.RelayInfo, observed *ClaudeResponseInfo, failure *types.NewAPIError) bool {
	if c == nil || c.Writer == nil || c.Writer.Written() || info == nil || observed == nil || observed.StreamStarted || observed.ResponseText.Len() != 0 || dto.HasOpenAIUsageTokens(observed.Usage) || failure == nil || failure.GetErrorCode() == service.ClientGoneErrorCode || service.RelayRequestCancellation(c) != nil || info.StreamStatus.ClientGone() {
		return false
	}
	return common.GetContextKeyBool(c, constant.ContextKeyUpstreamExplicitRejection) || helper.ShouldWaiveEmptyStreamFailure(c, info)
}
