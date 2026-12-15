package oairesponses

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

func TestResponsesCustomInputIdentityBeforeMetadata(t *testing.T) {
	first, second := 0, 1
	done := "first input"
	for _, tc := range []struct {
		name   string
		events []*dto.ResponsesStreamResponse
	}{
		{"index_only", []*dto.ResponsesStreamResponse{{Type: responsesEventCustomToolInputDelta, OutputIndex: &first, Delta: "first"}}},
		{"id_only", []*dto.ResponsesStreamResponse{{Type: responsesEventCustomToolInputDelta, ItemID: "ct_1", Delta: "first"}}},
		{"index_and_id_linked_only_at_terminal", []*dto.ResponsesStreamResponse{
			{Type: responsesEventCustomToolInputDelta, OutputIndex: &first, Delta: "first"},
			{Type: responsesEventCustomToolInputDone, ItemID: "ct_1", Input: &done},
		}},
		{"id_and_index_linked_only_at_terminal", []*dto.ResponsesStreamResponse{
			{Type: responsesEventCustomToolInputDelta, ItemID: "ct_1", Delta: "first"},
			{Type: responsesEventCustomToolInputDone, OutputIndex: &first, Input: &done},
		}},
		{"delta_then_id_done", []*dto.ResponsesStreamResponse{
			{Type: responsesEventCustomToolInputDelta, OutputIndex: &first, ItemID: "ct_1", Delta: "first"},
			{Type: responsesEventCustomToolInputDone, ItemID: "ct_1", Input: &done},
		}},
		{"delta_then_index_done", []*dto.ResponsesStreamResponse{
			{Type: responsesEventCustomToolInputDelta, ItemID: "ct_1", Delta: "first"},
			{Type: responsesEventCustomToolInputDone, ItemID: "ct_1", OutputIndex: &first, Input: &done},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := newTestResponsesStreamState()
			buffered := NewResponsesBufferedAccumulator()
			events := append(tc.events, &dto.ResponsesStreamResponse{Type: responsesEventCustomToolInputDelta, ItemID: "ct_2", OutputIndex: &second, Delta: "second"})
			final := &dto.OpenAIResponsesResponse{Output: []dto.ResponsesOutput{
				{Type: responsesOutputTypeCustomToolCall, ID: "ct_1", CallId: "call_1", Name: "edit", Input: []byte(`"first input"`)},
				{Type: responsesOutputTypeCustomToolCall, ID: "ct_2", CallId: "call_2", Name: "edit", Input: []byte(`"second input"`)},
			}}
			for _, event := range events {
				require.Empty(t, mustStreamChunks(t, state, event))
				buffered.ProcessEvent(event)
			}
			chunks := mustStreamChunks(t, state, &dto.ResponsesStreamResponse{Type: responsesEventCompleted, Response: final})
			var calls []dto.ToolCallResponse
			for _, chunk := range chunks {
				for _, c := range chunk.Choices {
					calls = append(calls, c.Delta.ToolCalls...)
				}
			}
			require.Len(t, calls, 2)
			for i, item := range final.Output {
				buffered.ProcessEvent(&dto.ResponsesStreamResponse{Type: responsesEventOutputItemDone, Item: &item, OutputIndex: &i})
				require.Equal(t, dto.CustomType, calls[i].Type)
				require.Equal(t, item.CallId, calls[i].ID)
				require.NotNil(t, calls[i].Index)
				require.Equal(t, i, *calls[i].Index)
				require.NotNil(t, calls[i].Custom)
				require.Equal(t, item.Name, calls[i].Custom.Name)
				require.Equal(t, item.InputString(), calls[i].Custom.Input)
			}
			require.Equal(t, "editfirst inputeditsecond input", state.UsageText())
			require.Equal(t, final.Output, buffered.BuildOutput())
		})
	}
}

func TestResponsesPendingCustomInputRetainsType(t *testing.T) {
	index := 2
	state := newTestResponsesStreamState()
	require.Empty(t, mustStreamChunks(t, state, &dto.ResponsesStreamResponse{
		Type: responsesEventCustomToolInputDelta, OutputIndex: &index, ItemID: "ct_1", Delta: "partial input",
	}))
	chunks := FinalizeResponsesToChatStream(state)
	require.Len(t, chunks, 3)
	calls := chunks[1].Choices[0].Delta.ToolCalls
	require.Len(t, calls, 1)
	require.Equal(t, dto.CustomType, calls[0].Type)
	require.NotNil(t, calls[0].Custom)
	require.Equal(t, "partial input", calls[0].Custom.Input)
	require.Empty(t, FinalizeResponsesToChatStream(state))
}

func TestResponsesUnlinkedCustomInputsStaySeparate(t *testing.T) {
	index := 0
	state := newTestResponsesStreamState()
	buffered := NewResponsesBufferedAccumulator()
	for _, event := range []*dto.ResponsesStreamResponse{
		{Type: responsesEventCustomToolInputDelta, OutputIndex: &index, Delta: "same"},
		{Type: responsesEventCustomToolInputDelta, ItemID: "ct_other", Delta: "same"},
	} {
		require.Empty(t, mustStreamChunks(t, state, event))
		buffered.ProcessEvent(event)
	}
	var calls []dto.ToolCallResponse
	for _, chunk := range FinalizeResponsesToChatStream(state) {
		for _, choice := range chunk.Choices {
			calls = append(calls, choice.Delta.ToolCalls...)
		}
	}
	require.Len(t, calls, 2)
	require.NotEqual(t, calls[0].ID, calls[1].ID)
	for i, call := range calls {
		require.NotNil(t, call.Index)
		require.Equal(t, i, *call.Index)
		require.NotNil(t, call.Custom)
		require.Equal(t, "same", call.Custom.Input)
	}
	require.Len(t, buffered.BuildOutput(), 2)
}
