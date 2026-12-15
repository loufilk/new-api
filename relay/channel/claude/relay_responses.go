package claude

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/privacy"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// The local converter emits each delta once, then repeats it in done items
// and the terminal output array. Only observe flushed frames. A bare tool
// announcement is not generated output until arguments or a completed item
// arrive. The converter assigns each call a stable, unique output index.
type claudeResponsesDelivery struct {
	observed     *ClaudeResponseInfo
	hostedInput  bool
	pendingNames map[int]string
}

// Count the name and framing once, even if the tool has no arguments.
func (d *claudeResponsesDelivery) beginTool(index *int) {
	if index == nil {
		return
	}
	if name, ok := d.pendingNames[*index]; ok {
		d.observed.ResponseText.WriteString(name)
		d.observed.ToolUseCount++
		delete(d.pendingNames, *index)
	}
}

func (d *claudeResponsesDelivery) observe(info *relaycommon.RelayInfo, event *dto.ResponsesStreamResponse) {
	switch event.Type {
	case "response.output_text.delta", "response.reasoning_summary_text.delta":
		d.observed.ResponseText.WriteString(event.Delta)
	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		if event.Delta != "" {
			d.beginTool(event.OutputIndex)
			d.observed.ResponseText.WriteString(event.Delta)
		}
	case "response.mcp_call_arguments.delta":
		d.observed.ResponseText.WriteString(event.Delta)
		d.hostedInput = true
	case dto.ResponsesOutputTypeItemAdded:
		if item := event.Item; item != nil {
			switch item.Type {
			case dto.BuildInCallFunctionCall, "custom_tool_call":
				if event.OutputIndex != nil {
					if d.pendingNames == nil {
						d.pendingNames = make(map[int]string)
					}
					d.pendingNames[*event.OutputIndex] = item.Name
				}
			case dto.BuildInCallWebSearchCall:
				// Hosted inputs have no client-tool framing or per-call fee.
				// Search result and server_tool_use pricing are separate.
				d.observed.ResponseText.Write(item.Action)
				d.hostedInput = true
			}
		}
	case dto.ResponsesOutputTypeItemDone:
		if item := event.Item; item != nil && item.Status == "completed" &&
			(item.Type == dto.BuildInCallFunctionCall || item.Type == "custom_tool_call") {
			d.beginTool(event.OutputIndex)
			info.CountBillableToolCall(dto.BuildInCallToolUse, convmeta.NamespacedToolName(item.Namespace, item.Name))
		}
	}
}

func ClaudeResponsesStreamHandler(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	responseID := helper.GetResponseID(c)
	created := common.GetTimestamp()
	state, err := relayconvert.NewResponseStreamState(types.RelayFormatClaude, types.RelayFormatOpenAIResponses, relayconvert.ResponseStreamOptions{
		ID:                 responseID,
		Model:              info.UpstreamModelName,
		Created:            created,
		EmitSequenceNumber: true,
	})
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	hostedBridge := relayconvert.NewClaudeHostedStreamBridge()

	claudeInfo := &ClaudeResponseInfo{
		ResponseId:   responseID,
		Created:      created,
		Model:        info.UpstreamModelName,
		ResponseText: strings.Builder{},
		Usage:        &dto.Usage{},
	}
	delivered := claudeResponsesDelivery{observed: claudeInfo}
	var streamErr *types.NewAPIError
	var finalUsage *dto.Usage

	sendResponsesEvent := func(eventType string, payload dto.ResponsesStreamResponse) bool {
		payload.Type = eventType
		if (eventType == "response.completed" || eventType == "response.incomplete") && payload.Response != nil {
			// Finalize can itself release the last custom input before this
			// event. Preview usage now, but commit it only after delivery.
			finalUsage = finalClaudeStreamUsage(info, claudeInfo, delivered.hostedInput)
			openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(finalUsage)
			payload.Response.Usage = relayconvert.UsageFromChatUsage(&openAIUsage)
		}
		data, err := common.Marshal(payload)
		if err != nil {
			streamErr = types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
			return false
		}
		if err := helper.ResponseChunkData(c, dto.ResponsesStreamResponse{Type: eventType}, string(data)); err != nil {
			streamErr = service.NewRelayClientGoneError(err)
			return false
		}
		delivered.observe(info, &payload)
		return true
	}
	sendResult := func(result relayconvert.ResponseResult) bool {
		event, ok := result.Value.(relayconvert.ChatToResponsesStreamEvent)
		if !ok {
			streamErr = types.NewOpenAIError(
				fmt.Errorf("expected OpenAI Responses stream event, got %T", result.Value),
				types.ErrorCodeBadResponse,
				http.StatusInternalServerError,
			)
			return false
		}
		return sendResponsesEvent(event.Type, event.Payload)
	}

	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		var claudeResponse dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(data, &claudeResponse); err != nil {
			streamErr = types.NewErrorWithStatusCode(err, types.ErrorCodeBadResponseBody, http.StatusBadGateway)
			sr.Stop(streamErr)
			return
		}
		if claudeError := claudeResponse.GetClaudeError(); claudeError != nil && claudeError.Type != "" {
			common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
			streamErr = types.WithProviderClaudeError(*claudeError, http.StatusBadGateway)
			sr.Stop(streamErr)
			return
		}

		if claudeResponse.StopReason != "" {
			maybeMarkClaudeRefusal(c, info, claudeResponse.StopReason)
		}
		if claudeResponse.Delta != nil && claudeResponse.Delta.StopReason != nil {
			maybeMarkClaudeRefusal(c, info, *claudeResponse.Delta.StopReason)
		}
		if claudeResponse.Type == "message_start" && claudeResponse.Message != nil {
			info.ObserveResponseModel(claudeResponse.Message.Model)
			info.UpstreamModelName = claudeResponse.Message.Model
		}
		prepareClaudeFrame(info, &claudeResponse, nil, claudeInfo)
		hostedEvents, consumed, err := hostedBridge.Convert(&claudeResponse, state)
		if err != nil {
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			sr.Stop(streamErr)
			return
		}
		for _, event := range hostedEvents {
			if !sendResponsesEvent(event.Type, event.Payload) {
				sr.Stop(streamErr)
				return
			}
		}
		if consumed {
			if len(hostedEvents) > 0 {
				countClaudeStreamBillableTools(info, &claudeResponse)
			}
			return
		}

		results, err := service.ConvertStreamResponseChunk(c, info, state, &claudeResponse)
		if err != nil {
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
			sr.Stop(streamErr)
			return
		}
		for _, result := range results {
			if !sendResult(result) {
				sr.Stop(streamErr)
				return
			}
		}
		if claudeResponse.Type == "message_stop" {
			finalResults, err := service.FinalizeStreamResponse(c, info, state)
			if err != nil {
				streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusInternalServerError)
				sr.Stop(streamErr)
				return
			}
			for _, result := range finalResults {
				if !sendResult(result) {
					sr.Stop(streamErr)
					return
				}
			}
			if finalUsage == nil {
				streamErr = types.NewOpenAIError(fmt.Errorf("missing Responses terminal event"), types.ErrorCodeBadResponse, http.StatusBadGateway)
				sr.Stop(streamErr)
				return
			}
			info.StreamStatus.MarkCompleted()
			sr.Done()
		}
	})
	info.StreamStatus.RequireTerminal()
	failed := func(apiErr *types.NewAPIError) (*dto.Usage, *types.NewAPIError) {
		if canReturnClaudeFailure(c, info, claudeInfo, apiErr) {
			return nil, apiErr
		}
		failure := apiErr
		if failure.GetErrorCode() != service.ClientGoneErrorCode && service.RelayRequestCancellation(c) == nil && !info.StreamStatus.ClientGone() {
			results, _ := state.FailResponsesStream("server_error", privacy.ClientOpenAIError(c, failure).Message, "")
			for _, result := range results {
				if !sendResult(result) {
					failure = streamErr
					break
				}
			}
		}
		common.SetContextKey(c, constant.ContextKeyResponsesStreamErrorHandled, true)
		return InterruptedStreamUsage(c, info, claudeInfo, failure), types.NewError(failure, failure.GetErrorCode(), types.ErrOptionWithSkipRetry())
	}
	if streamErr != nil {
		return failed(streamErr)
	}
	if terminalErr := StreamTerminalError(c, info, nil); terminalErr != nil {
		return failed(terminalErr)
	}

	commitClaudeStreamUsage(c, claudeInfo, finalUsage)
	return claudeInfo.Usage, nil
}
