package oairesponses

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/relaykit/dto"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

type ResponsesToChatStreamState struct {
	ID           string
	Model        string
	Created      int64
	IncludeUsage bool

	Usage *dto.Usage

	sentStart                  bool
	finalized                  bool
	hasSentText                bool
	sentAnnotationCount        int
	sawToolCall                bool
	hasSentReasoning           bool
	needsReasoningSummaryBreak bool
	nextToolIndex              int
	toolByKey                  map[string]*responsesStreamTool
	outputIndexToKey           map[int]string
	itemIDToKey                map[string]string
	callIDToKey                map[string]string
	pendingArgsByOutputIndex   map[int]string
	pendingArgsByItemID        map[string]string
	captureUsageText           bool
	hasUsageText               bool
	usageText                  strings.Builder
}

type responsesStreamTool struct {
	Key            string
	CallID         string
	ItemID         string
	Name           string
	Arguments      string
	Index          int
	Custom         bool
	Sent           bool
	NameSent       bool
	ArgsSentAt     int
	HasOutputIndex bool
}

func NewResponsesToChatStreamState(model string, includeUsage bool) *ResponsesToChatStreamState {
	return newResponsesToChatStreamState(model, includeUsage, true)
}

// NewResponsesToChatStreamStateWithoutUsageText is used by the response
// registry when the caller incrementally accounts for emitted chat deltas.
// The public compatibility constructor keeps the historical capture behavior.
func NewResponsesToChatStreamStateWithoutUsageText(model string, includeUsage bool) *ResponsesToChatStreamState {
	return newResponsesToChatStreamState(model, includeUsage, false)
}

func newResponsesToChatStreamState(model string, includeUsage bool, captureUsageText bool) *ResponsesToChatStreamState {
	return &ResponsesToChatStreamState{
		Model:                    model,
		Created:                  time.Now().Unix(),
		IncludeUsage:             includeUsage,
		Usage:                    &dto.Usage{},
		captureUsageText:         captureUsageText,
		toolByKey:                make(map[string]*responsesStreamTool),
		outputIndexToKey:         make(map[int]string),
		itemIDToKey:              make(map[string]string),
		callIDToKey:              make(map[string]string),
		pendingArgsByOutputIndex: make(map[int]string),
		pendingArgsByItemID:      make(map[string]string),
	}
}

func (s *ResponsesToChatStreamState) appendUsageText(text string) {
	if text != "" {
		s.hasUsageText = true
	}
	if s.captureUsageText {
		s.usageText.WriteString(text)
	}
}

// HasUsageText distinguishes generated text, reasoning and tool output from
// a role-only prelude even when the caller opts out of retaining the text.
func (s *ResponsesToChatStreamState) HasUsageText() bool {
	return s != nil && s.hasUsageText
}

func (s *ResponsesToChatStreamState) StreamUsage() *dto.Usage {
	if s == nil {
		return nil
	}
	return s.Usage
}

func (s *ResponsesToChatStreamState) SetStreamUsage(usage *dto.Usage) {
	if s != nil && usage != nil {
		s.Usage = usage
	}
}

func (s *ResponsesToChatStreamState) UsageText() string {
	if s == nil {
		return ""
	}
	return s.usageText.String()
}

func ResponsesStreamEventToChatChunks(event *dto.ResponsesStreamResponse, state *ResponsesToChatStreamState) ([]dto.ChatCompletionsStreamResponse, error) {
	if event == nil || state == nil {
		return nil, nil
	}

	switch event.Type {
	case responsesEventCreated:
		state.applyResponseMetadata(event.Response)
		return state.ensureStart(), nil
	case responsesEventReasoningSummaryDelta, responsesEventReasoningTextDelta:
		return state.reasoningDelta(event.Delta), nil
	case responsesEventReasoningSummaryDone, responsesEventReasoningTextDone:
		if state.hasSentReasoning {
			state.needsReasoningSummaryBreak = true
		}
		return nil, nil
	case responsesEventOutputTextDelta:
		return state.textDelta(event.Delta), nil
	case responsesEventOutputTextAnnotationAdded:
		return state.annotationRawDelta(event.Annotation)
	case responsesEventOutputItemAdded, responsesEventOutputItemDone:
		if event.Item == nil || !isResponsesToolOutputType(event.Item.Type) {
			return nil, nil
		}
		return state.toolItem(event), nil
	case responsesEventFunctionArgsDelta, responsesEventCustomToolInputDelta:
		return state.toolArgumentsDelta(event), nil
	case responsesEventFunctionArgsDone, responsesEventCustomToolInputDone:
		return state.flushPendingTool(event), nil
	case responsesEventCompleted, responsesEventDone, responsesEventIncomplete:
		response := event.Response
		if event.Type == responsesEventIncomplete {
			response = ensureIncompleteResponse(response)
		}
		state.applyResponseMetadata(response)
		chunks, err := state.terminalOutputChunks(response)
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, state.finalize(response)...)
		return chunks, nil
	case responsesEventFailed, responsesEventError:
		return nil, fmt.Errorf("responses stream error: %s", event.Type)
	default:
		return nil, nil
	}
}

func FinalizeResponsesToChatStream(state *ResponsesToChatStreamState) []dto.ChatCompletionsStreamResponse {
	if state == nil {
		return nil
	}
	return state.finalize(nil)
}

func (s *ResponsesToChatStreamState) applyResponseMetadata(response *dto.OpenAIResponsesResponse) {
	if response == nil {
		return
	}
	if response.ID != "" && s.ID == "" {
		s.ID = response.ID
	}
	if response.Model != "" {
		s.Model = response.Model
	}
	if response.CreatedAt != 0 {
		s.Created = int64(response.CreatedAt)
	}
	if response.Usage != nil {
		s.Usage = dto.MergeUsageNonZero(s.Usage, UsageFromResponsesUsage(response.Usage))
	}
}

func (s *ResponsesToChatStreamState) ensureStart() []dto.ChatCompletionsStreamResponse {
	if s.sentStart {
		return nil
	}
	s.sentStart = true
	return []dto.ChatCompletionsStreamResponse{s.makeChunk(dto.ChatCompletionsStreamResponseChoiceDelta{
		Role:    "assistant",
		Content: kitutil.GetPointer(""),
	}, nil)}
}

func (s *ResponsesToChatStreamState) textDelta(delta string) []dto.ChatCompletionsStreamResponse {
	if delta == "" {
		return nil
	}
	s.appendUsageText(delta)
	s.hasSentText = true
	chunks := s.ensureStart()
	chunks = append(chunks, s.makeChunk(dto.ChatCompletionsStreamResponseChoiceDelta{
		Content: &delta,
	}, nil))
	return chunks
}

func (s *ResponsesToChatStreamState) terminalOutputChunks(response *dto.OpenAIResponsesResponse) ([]dto.ChatCompletionsStreamResponse, error) {
	if s == nil || response == nil || len(response.Output) == 0 {
		return nil, nil
	}

	var chunks []dto.ChatCompletionsStreamResponse
	hadSentText := s.hasSentText
	hadSentReasoning := s.hasSentReasoning
	annotationOffset := 0
	for i := range response.Output {
		out := &response.Output[i]
		switch {
		case out.Type == responsesOutputTypeMessage && !hadSentText:
			var text strings.Builder
			for _, c := range out.Content {
				if c.Type == "output_text" && c.Text != "" {
					text.WriteString(c.Text)
				}
			}
			chunks = append(chunks, s.textDelta(text.String())...)
			annotationChunks, err := s.remainingAnnotationChunks(out, annotationOffset)
			if err != nil {
				return nil, err
			}
			chunks = append(chunks, annotationChunks...)
			annotationOffset += responsesOutputAnnotationCount(out)
		case out.Type == responsesOutputTypeMessage:
			annotationChunks, err := s.remainingAnnotationChunks(out, annotationOffset)
			if err != nil {
				return nil, err
			}
			chunks = append(chunks, annotationChunks...)
			annotationOffset += responsesOutputAnnotationCount(out)
		case out.Type == responsesOutputTypeReasoning && !hadSentReasoning:
			chunks = append(chunks, s.reasoningDelta(reasoningOutputText(out))...)
		case isResponsesToolOutputType(out.Type):
			// The position in output is the output_index even if the provider
			// skipped output_item.added/done. Prefer explicit IDs if the
			// terminal is a compact snapshot of only some streamed items.
			event := &dto.ResponsesStreamResponse{Item: out, OutputIndex: &i}
			if prior := s.toolByKey[s.outputIndexToKey[i]]; prior != nil {
				if (prior.Sent || prior.ItemID != "") && conflictingToolIDs(prior.ItemID, prior.CallID, out) {
					event.OutputIndex = nil
				}
			}
			chunks = append(chunks, s.toolItem(event)...)
		}
	}
	return chunks, nil
}

func (s *ResponsesToChatStreamState) annotationRawDelta(raw []byte) ([]dto.ChatCompletionsStreamResponse, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var annotation map[string]any
	if err := kitutil.Unmarshal(raw, &annotation); err != nil {
		return nil, fmt.Errorf("invalid Responses stream annotation: %w", err)
	}
	return s.annotationDelta(annotation)
}

func (s *ResponsesToChatStreamState) annotationDelta(annotation any) ([]dto.ChatCompletionsStreamResponse, error) {
	converted, err := responseAnnotationToChat(annotation)
	if err != nil {
		return nil, err
	}
	raw, err := kitutil.Marshal([]any{converted})
	if err != nil {
		return nil, fmt.Errorf("marshal Chat annotation: %w", err)
	}
	s.sentAnnotationCount++
	chunks := s.ensureStart()
	chunks = append(chunks, s.makeChunk(dto.ChatCompletionsStreamResponseChoiceDelta{
		Annotations: raw,
	}, nil))
	return chunks, nil
}

func (s *ResponsesToChatStreamState) remainingAnnotationChunks(output *dto.ResponsesOutput, offset int) ([]dto.ChatCompletionsStreamResponse, error) {
	if output == nil {
		return nil, nil
	}
	annotations := make([]any, 0)
	for _, content := range output.Content {
		annotations = append(annotations, content.Annotations...)
	}
	start := max(s.sentAnnotationCount-offset, 0)
	if start >= len(annotations) {
		return nil, nil
	}
	var chunks []dto.ChatCompletionsStreamResponse
	for _, annotation := range annotations[start:] {
		converted, err := s.annotationDelta(annotation)
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, converted...)
	}
	return chunks, nil
}

func responsesOutputAnnotationCount(output *dto.ResponsesOutput) int {
	count := 0
	for _, content := range output.Content {
		count += len(content.Annotations)
	}
	return count
}

func (s *ResponsesToChatStreamState) reasoningDelta(delta string) []dto.ChatCompletionsStreamResponse {
	if delta == "" {
		return nil
	}
	if s.needsReasoningSummaryBreak {
		if strings.HasPrefix(delta, "\n\n") {
			s.needsReasoningSummaryBreak = false
		} else if strings.HasPrefix(delta, "\n") {
			delta = "\n" + delta
			s.needsReasoningSummaryBreak = false
		} else {
			delta = "\n\n" + delta
			s.needsReasoningSummaryBreak = false
		}
	}
	s.appendUsageText(delta)
	chunks := s.ensureStart()
	chunks = append(chunks, s.makeChunk(dto.ChatCompletionsStreamResponseChoiceDelta{
		ReasoningContent: &delta,
	}, nil))
	s.hasSentReasoning = true
	return chunks
}

func conflictingToolIDs(itemID, callID string, item *dto.ResponsesOutput) bool {
	if itemID != "" && item.ID != "" {
		return itemID != item.ID
	}
	return callID != "" && callID != itemID && item.CallId != "" && callID != item.CallId
}

func (s *ResponsesToChatStreamState) toolItem(event *dto.ResponsesStreamResponse) []dto.ChatCompletionsStreamResponse {
	tool := s.ensureToolForEvent(event)
	if tool == nil {
		return nil
	}
	var args string
	if event.Item.Type == responsesOutputTypeCustomToolCall {
		args = event.Item.InputString()
	} else {
		args = event.Item.ArgumentsString()
	}
	if args != "" && strings.HasPrefix(args, tool.Arguments[:tool.ArgsSentAt]) {
		tool.Arguments = args
	}
	return s.toolDelta(tool, "")
}

func (s *ResponsesToChatStreamState) toolArgumentsDelta(event *dto.ResponsesStreamResponse) []dto.ChatCompletionsStreamResponse {
	if event.Delta == "" {
		return nil
	}
	tool := s.findToolForEvent(event)
	if event.Type == responsesEventCustomToolInputDelta {
		// Keep both identifiers and the tool kind without emitting a made-up
		// function call. Metadata can arrive on the terminal snapshot alone.
		tool = s.customInputTool(event, tool)
	}
	if tool == nil {
		if event.OutputIndex != nil {
			s.pendingArgsByOutputIndex[*event.OutputIndex] += event.Delta
		} else if itemID := strings.TrimSpace(event.ItemID); itemID != "" {
			s.pendingArgsByItemID[itemID] += event.Delta
		}
		return nil
	}
	tool.Arguments += event.Delta
	if !tool.Sent {
		// A typed input is generated output even if metadata never arrives.
		s.hasUsageText = true
		return nil
	}
	return s.toolDelta(tool, event.Delta)
}

// A bridge frame can be the first event to carry both identifiers. If
// separate index-only and ID-only fragments were queued, bind the unsent
// placeholder to the known item rather than flushing it as a second call.
func (s *ResponsesToChatStreamState) bindCustomAliases(event *dto.ResponsesStreamResponse, tool *responsesStreamTool) *responsesStreamTool {
	if event.OutputIndex == nil || !tool.Custom || tool.Sent || tool.ItemID != "" {
		return tool
	}
	known := s.toolByKey[s.itemIDToKey[responseStreamEventItemID(event)]]
	if known == nil || known == tool || !known.Custom || known.HasOutputIndex {
		return tool
	}
	if !known.Sent && len(tool.Arguments) > len(known.Arguments) {
		known.Arguments = tool.Arguments
	}
	s.toolByKey[tool.Key] = known
	s.outputIndexToKey[*event.OutputIndex] = known.Key
	return known
}

func (s *ResponsesToChatStreamState) customInputTool(event *dto.ResponsesStreamResponse, tool *responsesStreamTool) *responsesStreamTool {
	if tool == nil {
		return s.ensureFallbackToolForEvent(event)
	}
	tool = s.bindCustomAliases(event, tool)
	if event.OutputIndex != nil {
		tool.HasOutputIndex = true
		s.outputIndexToKey[*event.OutputIndex] = tool.Key
	}
	if id := responseStreamEventItemID(event); id != "" {
		tool.ItemID = id
		s.itemIDToKey[id] = tool.Key
	}
	return tool
}

func (s *ResponsesToChatStreamState) flushPendingTool(event *dto.ResponsesStreamResponse) []dto.ChatCompletionsStreamResponse {
	tool := s.findToolForEvent(event)
	if event.Type == responsesEventCustomToolInputDone {
		tool = s.customInputTool(event, tool)
	} else if tool == nil {
		tool = s.ensureFallbackToolForEvent(event)
	}
	if tool == nil {
		return nil
	}
	switch event.Type {
	case responsesEventCustomToolInputDone:
		tool.Custom = true
		if event.Input != nil && *event.Input != "" && strings.HasPrefix(*event.Input, tool.Arguments[:tool.ArgsSentAt]) {
			tool.Arguments = *event.Input
		}
		if !tool.Sent {
			// Wait for the real call ID/name, or flush as custom at EOF.
			tool.Name = strings.TrimSpace(event.Name)
			s.hasUsageText = s.hasUsageText || tool.Arguments != "" || tool.Name != ""
			return nil
		}
	case responsesEventFunctionArgsDone:
		if event.Arguments != nil && len(*event.Arguments) > len(tool.Arguments) {
			tool.Arguments = *event.Arguments
		}
	}
	return s.toolDelta(tool, "")
}

func (s *ResponsesToChatStreamState) ensureToolForEvent(event *dto.ResponsesStreamResponse) *responsesStreamTool {
	if event == nil || event.Item == nil {
		return nil
	}
	key := s.keyForEvent(event)
	if key == "" {
		key = fallbackToolKey(event.Item.ID, event.Item.CallId, event.OutputIndex)
	}
	if key == "" {
		return nil
	}

	tool := s.toolByKey[key]
	if tool == nil && event.OutputIndex != nil {
		tool = s.toolByKey[s.outputIndexToKey[*event.OutputIndex]]
	}
	if tool == nil {
		if itemID := responseStreamEventItemID(event); itemID != "" {
			if existingKey := s.itemIDToKey[itemID]; existingKey != "" {
				tool = s.toolByKey[existingKey]
			}
		}
		if tool == nil {
			if callID := strings.TrimSpace(event.Item.CallId); callID != "" {
				if existingKey := s.callIDToKey[callID]; existingKey != "" {
					tool = s.toolByKey[existingKey]
				}
			}
		}
		if tool != nil {
			s.toolByKey[key] = tool
		}
	}
	if tool == nil {
		tool = &responsesStreamTool{Key: key}
		s.toolByKey[key] = tool
	} else if event.Item.Type == responsesOutputTypeCustomToolCall {
		tool = s.bindCustomAliases(event, tool)
	}

	if event.OutputIndex != nil {
		tool.HasOutputIndex = true
		s.outputIndexToKey[*event.OutputIndex] = key
		if pending := s.pendingArgsByOutputIndex[*event.OutputIndex]; pending != "" {
			tool.Arguments += pending
			delete(s.pendingArgsByOutputIndex, *event.OutputIndex)
		}
	}
	if itemID := responseStreamEventItemID(event); itemID != "" {
		tool.ItemID = itemID
		s.itemIDToKey[itemID] = key
		if pending := s.pendingArgsByItemID[itemID]; pending != "" {
			tool.Arguments += pending
			delete(s.pendingArgsByItemID, itemID)
		}
	}
	if callID := strings.TrimSpace(event.Item.CallId); callID != "" {
		tool.CallID = callID
		s.callIDToKey[callID] = key
	} else if tool.CallID == "" || !tool.Sent && tool.ItemID != "" {
		tool.CallID = tool.ItemID
	}
	if name := strings.TrimSpace(event.Item.Name); name != "" {
		tool.Name = name
	}
	if event.Item.Type == responsesOutputTypeCustomToolCall {
		tool.Custom = true
	}
	return tool
}

func (s *ResponsesToChatStreamState) findToolForEvent(event *dto.ResponsesStreamResponse) *responsesStreamTool {
	if event == nil {
		return nil
	}
	if event.OutputIndex != nil {
		if key := s.outputIndexToKey[*event.OutputIndex]; key != "" {
			return s.toolByKey[key]
		}
	}
	if itemID := strings.TrimSpace(event.ItemID); itemID != "" {
		if key := s.itemIDToKey[itemID]; key != "" {
			return s.toolByKey[key]
		}
	}
	if event.Item != nil {
		if key := s.keyForEvent(event); key != "" {
			return s.toolByKey[key]
		}
	}
	return nil
}

func (s *ResponsesToChatStreamState) ensureFallbackToolForEvent(event *dto.ResponsesStreamResponse) *responsesStreamTool {
	if event == nil {
		return nil
	}
	key := ""
	if event.OutputIndex != nil {
		key = fmt.Sprintf("output:%d", *event.OutputIndex)
	}
	if key == "" && strings.TrimSpace(event.ItemID) != "" {
		key = "item:" + strings.TrimSpace(event.ItemID)
	}
	if key == "" {
		return nil
	}
	tool := s.toolByKey[key]
	if tool == nil {
		tool = &responsesStreamTool{Key: key, CallID: fallbackCallID(event)}
		s.toolByKey[key] = tool
	}
	if event.OutputIndex != nil {
		tool.HasOutputIndex = true
		s.outputIndexToKey[*event.OutputIndex] = key
		if pending := s.pendingArgsByOutputIndex[*event.OutputIndex]; pending != "" {
			tool.Arguments += pending
			delete(s.pendingArgsByOutputIndex, *event.OutputIndex)
		}
	}
	if itemID := responseStreamEventItemID(event); itemID != "" {
		tool.ItemID = itemID
		s.itemIDToKey[itemID] = key
		if pending := s.pendingArgsByItemID[itemID]; pending != "" {
			tool.Arguments += pending
			delete(s.pendingArgsByItemID, itemID)
		}
	}
	if event.Type == responsesEventCustomToolInputDelta || event.Type == responsesEventCustomToolInputDone {
		tool.Custom = true
	}
	return tool
}

func (s *ResponsesToChatStreamState) toolDelta(tool *responsesStreamTool, explicitDelta string) []dto.ChatCompletionsStreamResponse {
	if tool == nil {
		return nil
	}

	argsDelta := explicitDelta
	if argsDelta == "" && len(tool.Arguments) > tool.ArgsSentAt {
		argsDelta = tool.Arguments[tool.ArgsSentAt:]
	}
	if tool.Sent && argsDelta == "" && (tool.Name == "" || tool.NameSent) {
		return nil
	}

	chunks := s.ensureStart()
	callID := strings.TrimSpace(tool.CallID)
	if callID == "" {
		callID = tool.Key
	}
	// Allocate client indices only for calls that are actually emitted.
	if !tool.Sent {
		tool.Index = s.nextToolIndex
		s.nextToolIndex++
	}
	var responseTool dto.ToolCallResponse
	if tool.Custom {
		responseTool = dto.ToolCallResponse{
			ID:   callID,
			Type: dto.CustomType,
			Custom: &dto.CustomToolCallResponse{
				Input: argsDelta,
			},
		}
		responseTool.SetIndex(tool.Index)
		if !tool.NameSent && tool.Name != "" {
			responseTool.Custom.Name = tool.Name
			tool.NameSent = true
		}
	} else {
		responseTool = dto.ToolCallResponse{
			ID:   callID,
			Type: "function",
			Function: dto.FunctionResponse{
				Arguments: argsDelta,
			},
		}
		responseTool.SetIndex(tool.Index)
		if !tool.NameSent && tool.Name != "" {
			responseTool.Function.Name = tool.Name
			tool.NameSent = true
		}
	}
	if !tool.Sent {
		tool.Sent = true
	}
	if responseTool.Custom != nil {
		s.appendUsageText(responseTool.Custom.Name)
	}
	if argsDelta != "" {
		tool.ArgsSentAt += len(argsDelta)
		s.appendUsageText(argsDelta)
	}
	if responseTool.Function.Name != "" {
		s.appendUsageText(responseTool.Function.Name)
	}

	chunks = append(chunks, s.makeChunk(dto.ChatCompletionsStreamResponseChoiceDelta{
		ToolCalls: []dto.ToolCallResponse{responseTool},
	}, nil))
	s.sawToolCall = true
	return chunks
}

func (s *ResponsesToChatStreamState) finalize(response *dto.OpenAIResponsesResponse) []dto.ChatCompletionsStreamResponse {
	if s.finalized {
		return nil
	}
	s.finalized = true

	chunks := s.flushAllPendingTools()
	chunks = append(chunks, s.ensureStart()...)

	finishReason := "stop"
	if mappedReason, ok := ResponsesFinishReasonFromStatus(response); ok {
		finishReason = mappedReason
	} else if s.sawToolCall {
		finishReason = "tool_calls"
	}
	chunks = append(chunks, s.makeChunk(dto.ChatCompletionsStreamResponseChoiceDelta{}, &finishReason))
	if s.IncludeUsage && s.Usage != nil {
		chunks = append(chunks, dto.ChatCompletionsStreamResponse{
			Id:      s.ID,
			Object:  "chat.completion.chunk",
			Created: s.Created,
			Model:   s.Model,
			Choices: make([]dto.ChatCompletionsStreamResponseChoice, 0),
			Usage:   s.Usage,
		})
	}
	return chunks
}

func (s *ResponsesToChatStreamState) flushAllPendingTools() []dto.ChatCompletionsStreamResponse {
	keys := make([]string, 0, len(s.toolByKey)+len(s.pendingArgsByOutputIndex)+len(s.pendingArgsByItemID))
	seen := make(map[string]bool)
	for key := range s.toolByKey {
		keys = append(keys, key)
		seen[key] = true
	}
	for outputIndex := range s.pendingArgsByOutputIndex {
		key := fmt.Sprintf("output:%d", outputIndex)
		if !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	for itemID := range s.pendingArgsByItemID {
		key := "item:" + itemID
		if !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	sort.Strings(keys)

	var chunks []dto.ChatCompletionsStreamResponse
	for _, key := range keys {
		tool := s.toolByKey[key]
		if tool == nil {
			callID := strings.TrimPrefix(key, "item:")
			if after, ok := strings.CutPrefix(key, "output:"); ok {
				callID = "call_output_" + after
			}
			tool = &responsesStreamTool{Key: key, CallID: callID}
			s.toolByKey[key] = tool
		}
		if strings.HasPrefix(key, "output:") {
			var outputIndex int
			if _, err := fmt.Sscanf(key, "output:%d", &outputIndex); err == nil {
				tool.Arguments += s.pendingArgsByOutputIndex[outputIndex]
				delete(s.pendingArgsByOutputIndex, outputIndex)
			}
		}
		if after, ok := strings.CutPrefix(key, "item:"); ok {
			itemID := after
			tool.Arguments += s.pendingArgsByItemID[itemID]
			delete(s.pendingArgsByItemID, itemID)
		}
		chunks = append(chunks, s.toolDelta(tool, "")...)
	}
	return chunks
}

func (s *ResponsesToChatStreamState) makeChunk(delta dto.ChatCompletionsStreamResponseChoiceDelta, finishReason *string) dto.ChatCompletionsStreamResponse {
	return dto.ChatCompletionsStreamResponse{
		Id:      s.ID,
		Object:  "chat.completion.chunk",
		Created: s.Created,
		Model:   s.Model,
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				Index:        0,
				Delta:        delta,
				FinishReason: finishReason,
			},
		},
	}
}

func (s *ResponsesToChatStreamState) keyForEvent(event *dto.ResponsesStreamResponse) string {
	if event == nil {
		return ""
	}
	if event.OutputIndex != nil {
		return fmt.Sprintf("output:%d", *event.OutputIndex)
	}
	if event.Item != nil {
		if itemID := strings.TrimSpace(event.Item.ID); itemID != "" {
			return "item:" + itemID
		}
		if callID := strings.TrimSpace(event.Item.CallId); callID != "" {
			return "call:" + callID
		}
	}
	if itemID := strings.TrimSpace(event.ItemID); itemID != "" {
		return "item:" + itemID
	}
	return ""
}

type ResponsesBufferedAccumulator struct {
	items                []*responsesBufferedItem
	outputIndexToItemIdx map[int]int
	itemIDToItemIdx      map[string]int
	lastUnindexedItemIdx int
	tools                []*responsesBufferedTool
	outputIndexToToolIdx map[int]int
	itemIDToToolIdx      map[string]int
	pendingByOutputIndex map[int]string
	pendingByItemID      map[string]string
}

type responsesBufferedItem struct {
	Type                string
	ID                  string
	Text                strings.Builder
	Annotations         []any
	ToolIndex           int
	NeedsReasoningBreak bool
}

type responsesBufferedTool struct {
	Complete       bool
	CallID         string
	ItemID         string
	Name           string
	Arguments      strings.Builder
	HasOutputIndex bool
}

func NewResponsesBufferedAccumulator() *ResponsesBufferedAccumulator {
	return &ResponsesBufferedAccumulator{
		outputIndexToItemIdx: make(map[int]int),
		itemIDToItemIdx:      make(map[string]int),
		lastUnindexedItemIdx: -1,
		outputIndexToToolIdx: make(map[int]int),
		itemIDToToolIdx:      make(map[string]int),
		pendingByOutputIndex: make(map[int]string),
		pendingByItemID:      make(map[string]string),
	}
}

func (a *ResponsesBufferedAccumulator) ProcessEvent(event *dto.ResponsesStreamResponse) {
	if a == nil || event == nil {
		return
	}
	switch event.Type {
	case responsesEventOutputTextDelta:
		item := a.ensureItem(event, responsesOutputTypeMessage)
		item.Text.WriteString(event.Delta)
	case responsesEventOutputTextAnnotationAdded:
		item := a.ensureItem(event, responsesOutputTypeMessage)
		var annotation any
		if err := kitutil.Unmarshal(event.Annotation, &annotation); err == nil && annotation != nil {
			item.Annotations = append(item.Annotations, annotation)
		}
	case responsesEventReasoningSummaryDelta, responsesEventReasoningTextDelta:
		item := a.ensureItem(event, responsesOutputTypeReasoning)
		if item.NeedsReasoningBreak {
			appendSeparatedText(&item.Text, event.Delta)
			item.NeedsReasoningBreak = false
		} else {
			item.Text.WriteString(event.Delta)
		}
	case responsesEventReasoningSummaryDone, responsesEventReasoningTextDone:
		item := a.ensureItem(event, responsesOutputTypeReasoning)
		if item.Text.Len() == 0 && event.Text != nil {
			item.Text.WriteString(*event.Text)
		}
		if item.Text.Len() > 0 {
			item.NeedsReasoningBreak = true
		}
	case responsesEventOutputItemAdded, responsesEventOutputItemDone:
		if event.Item == nil {
			return
		}
		switch {
		case event.Item.Type == responsesOutputTypeReasoning:
			item := a.ensureItem(event, event.Item.Type)
			if item.Text.Len() == 0 {
				item.Text.WriteString(reasoningOutputText(event.Item))
			}
		case event.Item.Type == responsesOutputTypeMessage:
			item := a.ensureItem(event, event.Item.Type)
			seedText := item.Text.Len() == 0
			seedAnnotations := len(item.Annotations) == 0
			for _, content := range event.Item.Content {
				if content.Type == "output_text" {
					if seedText {
						item.Text.WriteString(content.Text)
					}
					if seedAnnotations {
						item.Annotations = append(item.Annotations, content.Annotations...)
					}
				}
			}
		case isResponsesToolOutputType(event.Item.Type):
			if event.OutputIndex != nil {
				if idx, ok := a.outputIndexToToolIdx[*event.OutputIndex]; ok {
					prior := a.tools[idx]
					if conflictingToolIDs(prior.ItemID, prior.CallID, event.Item) {
						byID := *event
						byID.OutputIndex = nil
						event = &byID
					}
				}
			}
			tool := a.ensureTool(event)
			tool.Complete = tool.Complete || event.Type == responsesEventOutputItemDone || event.Item.Status == "completed"
			var args string
			if event.Item.Type == responsesOutputTypeCustomToolCall {
				args = event.Item.InputString()
			} else {
				args = event.Item.ArgumentsString()
			}
			if args != "" {
				tool.Arguments.Reset()
				tool.Arguments.WriteString(args)
			}
		}
	case responsesEventCustomToolInputDelta, responsesEventCustomToolInputDone:
		// A typed placeholder keeps both index and item ID available while
		// waiting for a real output item. A done input replaces its deltas.
		input := *event
		input.Item = &dto.ResponsesOutput{Type: responsesOutputTypeCustomToolCall, ID: event.ItemID, Name: event.Name}
		tool := a.ensureTool(&input)
		tool.Complete = tool.Complete || event.Type == responsesEventCustomToolInputDone
		if event.Type == responsesEventCustomToolInputDelta {
			tool.Arguments.WriteString(event.Delta)
		} else if event.Input != nil && *event.Input != "" {
			tool.Arguments.Reset()
			tool.Arguments.WriteString(*event.Input)
		}
	case responsesEventFunctionArgsDone:
		arguments := event.Arguments
		if arguments == nil || *arguments == "" {
			return
		}
		if idx, ok := a.findToolIndex(event); ok {
			a.tools[idx].Arguments.Reset()
			a.tools[idx].Arguments.WriteString(*arguments)
		} else if event.OutputIndex != nil {
			a.pendingByOutputIndex[*event.OutputIndex] = *arguments
		} else if itemID := strings.TrimSpace(event.ItemID); itemID != "" {
			a.pendingByItemID[itemID] = *arguments
		}
	case responsesEventFunctionArgsDelta:
		if idx, ok := a.findToolIndex(event); ok {
			a.tools[idx].Arguments.WriteString(event.Delta)
			return
		}
		if event.OutputIndex != nil {
			a.pendingByOutputIndex[*event.OutputIndex] += event.Delta
		} else if itemID := strings.TrimSpace(event.ItemID); itemID != "" {
			a.pendingByItemID[itemID] += event.Delta
		}
	}
}

func (a *ResponsesBufferedAccumulator) SupplementResponseOutput(resp *dto.OpenAIResponsesResponse) {
	if a == nil || resp == nil {
		return
	}
	if len(resp.Output) == 0 {
		resp.Output = a.BuildOutput()
		return
	}
	if len(a.tools) == 0 {
		return
	}

	// Some compatible providers compact the final output array. Preserve
	// whole terminal items (including fields the buffer cannot model), and
	// restore only earlier, independently completed, identifiable calls.
	byID, byCall, byPosition := make(map[string]int), make(map[string]int), make(map[int]int)
	for i := range resp.Output {
		item := &resp.Output[i]
		if !isResponsesToolOutputType(item.Type) {
			continue
		}
		if item.ID != "" {
			byID[item.ID] = i
		}
		if item.CallId != "" {
			byCall[item.CallId] = i
		}
		if idx, ok := a.outputIndexToToolIdx[i]; ok && (item.ID == "" || item.CallId == "") {
			prior := a.tools[idx]
			if !conflictingToolIDs(prior.ItemID, prior.CallID, item) && (item.Name == "" || prior.Name == item.Name) {
				byPosition[idx] = i
			}
		}
	}
	for _, item := range a.items {
		if item == nil || item.ToolIndex < 0 || !isResponsesToolOutputType(item.Type) {
			continue
		}
		tool := a.tools[item.ToolIndex]
		if !tool.Complete || tool.Name == "" || tool.ItemID == "" && tool.CallID == "" {
			continue
		}
		pos, found := byID[tool.ItemID]
		if !found {
			pos, found = byCall[tool.CallID]
		}
		if !found {
			pos, found = byPosition[item.ToolIndex]
		}
		if !found {
			pos = len(resp.Output)
			resp.Output = append(resp.Output, dto.ResponsesOutput{Type: item.Type, ID: tool.ItemID, CallId: tool.CallID})
			if tool.ItemID != "" {
				byID[tool.ItemID] = pos
			}
			if tool.CallID != "" {
				byCall[tool.CallID] = pos
			}
		}
		out := &resp.Output[pos]
		if out.Type != item.Type {
			continue
		}
		if out.ID == "" {
			out.ID = tool.ItemID
		}
		if out.CallId == "" {
			out.CallId = tool.CallID
		}
		if out.Name == "" {
			out.Name = tool.Name
		}
		// An explicit empty string is a real final input, not a missing field.
		if item.Type == responsesOutputTypeCustomToolCall && len(out.Input) == 0 {
			out.Input, _ = kitutil.Marshal(tool.Arguments.String())
		}
		if item.Type == responsesOutputTypeFunctionCall && len(out.Arguments) == 0 {
			out.Arguments, _ = kitutil.Marshal(tool.Arguments.String())
		}
	}
}

func (a *ResponsesBufferedAccumulator) BuildOutput() []dto.ResponsesOutput {
	if a == nil {
		return nil
	}
	out := make([]dto.ResponsesOutput, 0, len(a.items))
	for _, item := range a.items {
		if item == nil {
			continue
		}
		switch item.Type {
		case responsesOutputTypeReasoning:
			if item.Text.Len() == 0 {
				continue
			}
			out = append(out, dto.ResponsesOutput{
				Type: item.Type,
				ID:   item.ID,
				Summary: []dto.ResponsesReasoningSummaryPart{
					{Type: "summary_text", Text: item.Text.String()},
				},
			})
		case responsesOutputTypeMessage:
			if item.Text.Len() == 0 {
				continue
			}
			out = append(out, dto.ResponsesOutput{
				Type: item.Type,
				ID:   item.ID,
				Role: "assistant",
				Content: []dto.ResponsesOutputContent{
					{Type: "output_text", Text: item.Text.String(), Annotations: item.Annotations},
				},
			})
		case responsesOutputTypeFunctionCall, responsesOutputTypeCustomToolCall:
			if item.ToolIndex < 0 || item.ToolIndex >= len(a.tools) || a.tools[item.ToolIndex] == nil {
				continue
			}
			tool := a.tools[item.ToolIndex]
			payloadRaw, _ := kitutil.Marshal(tool.Arguments.String())
			output := dto.ResponsesOutput{
				Type:   item.Type,
				ID:     tool.ItemID,
				CallId: tool.CallID,
				Name:   tool.Name,
			}
			if item.Type == responsesOutputTypeCustomToolCall {
				output.Input = payloadRaw
			} else {
				output.Arguments = payloadRaw
			}
			out = append(out, output)
		}
	}
	return out
}

func (a *ResponsesBufferedAccumulator) ensureItem(event *dto.ResponsesStreamResponse, itemType string) *responsesBufferedItem {
	if idx, ok := a.findItemIndex(event); ok {
		item := a.items[idx]
		if item.Type == "" {
			item.Type = itemType
		}
		a.applyItemMetadata(idx, item, event)
		return item
	}
	if event != nil && event.OutputIndex == nil && responseStreamEventItemID(event) == "" && a.lastUnindexedItemIdx >= 0 {
		item := a.items[a.lastUnindexedItemIdx]
		if item != nil && item.Type == itemType {
			return item
		}
	}
	item := &responsesBufferedItem{Type: itemType, ToolIndex: -1}
	idx := len(a.items)
	a.items = append(a.items, item)
	a.lastUnindexedItemIdx = idx
	a.applyItemMetadata(idx, item, event)
	return item
}

func (a *ResponsesBufferedAccumulator) applyItemMetadata(idx int, item *responsesBufferedItem, event *dto.ResponsesStreamResponse) {
	if item == nil || event == nil {
		return
	}
	if event.OutputIndex != nil {
		a.outputIndexToItemIdx[*event.OutputIndex] = idx
	}
	if itemID := responseStreamEventItemID(event); itemID != "" {
		item.ID = itemID
		a.itemIDToItemIdx[itemID] = idx
	}
}

func (a *ResponsesBufferedAccumulator) findItemIndex(event *dto.ResponsesStreamResponse) (int, bool) {
	if event == nil {
		return 0, false
	}
	if event.OutputIndex != nil {
		if idx, ok := a.outputIndexToItemIdx[*event.OutputIndex]; ok {
			return idx, true
		}
	}
	if itemID := responseStreamEventItemID(event); itemID != "" {
		idx, ok := a.itemIDToItemIdx[itemID]
		return idx, ok
	}
	return 0, false
}

func (a *ResponsesBufferedAccumulator) bindCustomAliases(event *dto.ResponsesStreamResponse) {
	if event.OutputIndex == nil || event.Item.Type != responsesOutputTypeCustomToolCall {
		return
	}
	pos, id := *event.OutputIndex, responseStreamEventItemID(event)
	pending, hasPos := a.outputIndexToToolIdx[pos]
	known, hasID := a.itemIDToToolIdx[id]
	if !hasPos || !hasID || pending == known || a.tools[pending].ItemID != "" || a.tools[known].HasOutputIndex {
		return
	}
	byPos, posFound := a.outputIndexToItemIdx[pos]
	byID, idFound := a.itemIDToItemIdx[id]
	if !posFound || !idFound || byPos == byID || a.items[byPos] == nil || a.items[byID] == nil ||
		a.items[byPos].Type != responsesOutputTypeCustomToolCall || a.items[byID].Type != responsesOutputTypeCustomToolCall {
		return
	}
	// Keep the first logical position. The incoming snapshot supersedes
	// provisional fragments; never concatenate two views of the same input.
	if a.tools[pending].Arguments.Len() > a.tools[known].Arguments.Len() {
		a.tools[known].Arguments.Reset()
		a.tools[known].Arguments.WriteString(a.tools[pending].Arguments.String())
	}
	a.tools[known].Complete = a.tools[known].Complete || a.tools[pending].Complete
	a.items[max(byPos, byID)] = nil
	a.outputIndexToItemIdx[pos], a.itemIDToItemIdx[id] = min(byPos, byID), min(byPos, byID)
	a.outputIndexToToolIdx[pos] = known
}

func (a *ResponsesBufferedAccumulator) ensureTool(event *dto.ResponsesStreamResponse) *responsesBufferedTool {
	a.bindCustomAliases(event)
	if idx, ok := a.findToolIndex(event); ok {
		tool := a.tools[idx]
		a.applyToolMetadata(tool, event)
		if event.OutputIndex != nil {
			a.outputIndexToToolIdx[*event.OutputIndex] = idx
		}
		if tool.ItemID != "" {
			a.itemIDToToolIdx[tool.ItemID] = idx
		}
		item := a.ensureItem(event, event.Item.Type)
		item.ToolIndex = idx
		return tool
	}
	tool := &responsesBufferedTool{}
	a.applyToolMetadata(tool, event)
	idx := len(a.tools)
	a.tools = append(a.tools, tool)
	item := a.ensureItem(event, event.Item.Type)
	item.ToolIndex = idx
	if event.OutputIndex != nil {
		a.outputIndexToToolIdx[*event.OutputIndex] = idx
		if pending := a.pendingByOutputIndex[*event.OutputIndex]; pending != "" {
			tool.Arguments.WriteString(pending)
			delete(a.pendingByOutputIndex, *event.OutputIndex)
		}
	}
	if tool.ItemID != "" {
		a.itemIDToToolIdx[tool.ItemID] = idx
		if pending := a.pendingByItemID[tool.ItemID]; pending != "" {
			tool.Arguments.WriteString(pending)
			delete(a.pendingByItemID, tool.ItemID)
		}
	}
	return tool
}

func (a *ResponsesBufferedAccumulator) applyToolMetadata(tool *responsesBufferedTool, event *dto.ResponsesStreamResponse) {
	if tool == nil || event == nil || event.Item == nil {
		return
	}
	tool.HasOutputIndex = tool.HasOutputIndex || event.OutputIndex != nil
	if itemID := responseStreamEventItemID(event); itemID != "" {
		tool.ItemID = itemID
	}
	if callID := strings.TrimSpace(event.Item.CallId); callID != "" {
		tool.CallID = callID
	} else if tool.CallID == "" {
		tool.CallID = strings.TrimSpace(event.Item.ID)
	}
	if name := strings.TrimSpace(event.Item.Name); name != "" {
		tool.Name = name
	}
}

func (a *ResponsesBufferedAccumulator) findToolIndex(event *dto.ResponsesStreamResponse) (int, bool) {
	if event == nil {
		return 0, false
	}
	if event.OutputIndex != nil {
		if idx, ok := a.outputIndexToToolIdx[*event.OutputIndex]; ok {
			return idx, true
		}
	}
	itemID := strings.TrimSpace(event.ItemID)
	if itemID == "" && event.Item != nil {
		itemID = strings.TrimSpace(event.Item.ID)
	}
	if itemID != "" {
		idx, ok := a.itemIDToToolIdx[itemID]
		return idx, ok
	}
	return 0, false
}
