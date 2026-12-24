package common_test

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeepCopyResponsesOptionalValues(t *testing.T) {
	missing, err := common.DeepCopy[dto.OpenAIResponsesRequest](nil)
	require.EqualError(t, err, "copy source cannot be nil")
	assert.Nil(t, missing)

	budget, stream, limit, temp := new(int), new(bool), new(uint), new(float64)
	src := &dto.OpenAIResponsesRequest{
		Model: "example", Input: make(json.RawMessage, 3, 32), Include: json.RawMessage{},
		MaxOutputTokens: limit, MaxToolCalls: limit, Stream: stream, TopLogProbs: budget,
		Temperature: temp, TopP: temp,
		Reasoning:           &dto.Reasoning{Mode: []byte(`"x"`), Context: json.RawMessage{}},
		ReasoningConversion: &dto.ReasoningConversionState{Mode: "enabled", BudgetTokens: budget, IncludeThoughts: stream},
	}
	copy(src.Input, `"a"`)
	dst, err := common.DeepCopy(src)
	require.NoError(t, err)
	require.Equal(t, src, dst)
	assert.Nil(t, dst.Tools)
	assert.NotNil(t, dst.Include)
	assert.NotNil(t, dst.Reasoning.Context)
	assert.Equal(t, len(dst.Input), cap(dst.Input))
	assert.Equal(t, len(dst.Reasoning.Mode), cap(dst.Reasoning.Mode))
	dst.Input = append(dst.Input, '!')
	assert.Zero(t, src.Input[:4][3])
	dst.Reasoning.Mode[1] = 'y'
	assert.Equal(t, json.RawMessage(`"x"`), src.Reasoning.Mode)
	assert.Same(t, dst.MaxOutputTokens, dst.MaxToolCalls)
	assert.Same(t, dst.Temperature, dst.TopP)
	assert.Same(t, dst.Stream, dst.ReasoningConversion.IncludeThoughts)
	assert.Same(t, dst.TopLogProbs, dst.ReasoningConversion.BudgetTokens)
	*dst.MaxOutputTokens = 1
	*dst.Temperature = 1
	*dst.Stream = true
	*dst.TopLogProbs = 1
	assert.Zero(t, *limit)
	assert.Zero(t, *temp)
	assert.False(t, *stream)
	assert.Zero(t, *budget)
}
