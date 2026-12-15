package oaichat

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/stretchr/testify/require"
)

func TestGeminiChatCustomInputStaysFreeForm(t *testing.T) {
	message := dto.Message{Role: "assistant"}
	message.SetToolCalls([]dto.ToolCallRequest{{ID: "call", Type: dto.CustomType, Custom: []byte(`{"name":"draft","input":"blue sky"}`)}})
	converted := ResponseOpenAI2Gemini(&dto.OpenAITextResponse{Choices: []dto.OpenAITextResponseChoice{{Message: message, FinishReason: "tool_calls"}}}, nil)
	check := func(resp *dto.GeminiChatResponse) {
		require.NotNil(t, resp)
		require.Len(t, resp.Candidates, 1)
		require.Len(t, resp.Candidates[0].Content.Parts, 1)
		call := resp.Candidates[0].Content.Parts[0].FunctionCall
		require.NotNil(t, call)
		require.Equal(t, "call", call.ID)
		require.Equal(t, "draft", call.FunctionName)
		require.Equal(t, map[string]any{"input": "blue sky"}, call.Arguments)
	}
	check(converted)
	makeChunk := func(name, input string, finish *string) *dto.ChatCompletionsStreamResponse {
		return &dto.ChatCompletionsStreamResponse{Choices: []dto.ChatCompletionsStreamResponseChoice{{FinishReason: finish, Delta: dto.ChatCompletionsStreamResponseChoiceDelta{ToolCalls: []dto.ToolCallResponse{{ID: "call", Type: dto.CustomType, Custom: &dto.CustomToolCallResponse{Name: name, Input: input}}}}}}}
	}
	end := "tool_calls"
	check(StreamResponseOpenAI2Gemini(makeChunk("draft", "blue sky", &end), &convmeta.Values{}))
	state := NewChatToGeminiStreamState()
	first, err := state.ConvertChunk(makeChunk("draft", "blue ", nil), &convmeta.Values{})
	require.NoError(t, err)
	require.Empty(t, first)
	last, err := state.ConvertChunk(makeChunk("", "sky", &end), &convmeta.Values{})
	require.NoError(t, err)
	require.Len(t, last, 1)
	check(last[0])
	tail, err := state.Finalize(&convmeta.Values{})
	require.NoError(t, err)
	require.Empty(t, tail)
}
