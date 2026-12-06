package geminichat

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeminiTerminalSeparateAndExactlyOnce(t *testing.T) {
	for _, tc := range []struct {
		name, reason, want string
		tool               bool
	}{
		{"stop", "STOP", "stop", false},
		{"length", "MAX_TOKENS", "length", false},
		{"filtered", "SAFETY", "content_filter", false},
		{"tool", "STOP", "tool_calls", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := NewGeminiToChatStreamState("chatcmpl-terminal", 1)
			part := dto.GeminiPart{Text: "final text"}
			if tc.tool {
				part = dto.GeminiPart{FunctionCall: &dto.FunctionCall{ID: "call_1", FunctionName: "lookup", Arguments: map[string]interface{}{"a": 1}}}
			}
			input := &dto.GeminiChatResponse{Candidates: []dto.GeminiChatCandidate{{
				Content: dto.GeminiChatContent{Role: "model", Parts: []dto.GeminiPart{part}}, FinishReason: kitutil.GetPointer(tc.reason),
			}}}
			frames, err := state.ConvertChunk(input, "public-model", nil)
			require.NoError(t, err)
			require.Len(t, frames, 2)
			require.Len(t, frames[0].Choices, 1)
			assert.Nil(t, frames[0].Choices[0].FinishReason)
			require.Len(t, frames[1].Choices, 1)
			require.NotNil(t, frames[1].Choices[0].FinishReason)
			assert.Equal(t, tc.want, *frames[1].Choices[0].FinishReason)
			assert.Empty(t, frames[1].Choices[0].Delta.GetContentString())
			assert.Empty(t, frames[1].Choices[0].Delta.ToolCalls)
			if tc.tool {
				assert.Nil(t, frames[0].Choices[0].Delta.Content, "tool-only payload omits empty content")
				require.Len(t, frames[0].Choices[0].Delta.ToolCalls, 1)
				assert.Equal(t, "lookup", frames[0].Choices[0].Delta.ToolCalls[0].Function.Name)
			}
			frames, err = state.ConvertChunk(input, "public-model", nil)
			require.NoError(t, err)
			assert.Empty(t, frames, "no duplicate terminal or payload after terminal")
			usage := &dto.Usage{PromptTokens: 11, CompletionTokens: 5, TotalTokens: 16}
			frames, err = state.ConvertChunk(&dto.GeminiChatResponse{}, "public-model", usage)
			require.NoError(t, err)
			require.Len(t, frames, 1)
			assert.Empty(t, frames[0].Choices)
			assert.Equal(t, usage, frames[0].Usage)
			assert.Equal(t, usage, state.Usage())
			frames, err = state.Finalize("public-model")
			require.NoError(t, err)
			assert.Empty(t, frames)
		})
	}
}
