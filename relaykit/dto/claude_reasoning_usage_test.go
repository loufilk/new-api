package dto

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeReasoningUsageMergeKeepsOutputTotal(t *testing.T) {
	current := &ClaudeUsage{InputTokens: 11, OutputTokens: 120, OutputTokensDetails: &ClaudeOutputTokensDetails{ThinkingTokens: 40}}
	for _, tc := range []struct {
		name    string
		details *ClaudeOutputTokensDetails
		want    int
	}{
		{"absent", nil, 40},
		{"explicit zero", &ClaudeOutputTokensDetails{ThinkingTokens: 0}, 0},
		{"updated", &ClaudeOutputTokensDetails{ThinkingTokens: 75}, 75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			incoming := &ClaudeUsage{OutputTokensDetails: tc.details}
			merged := MergeClaudeUsageNonZero(current, incoming)
			require.NotNil(t, merged.OutputTokensDetails)
			assert.Equal(t, tc.want, merged.GetThinkingTokens())
			assert.Equal(t, 120, merged.OutputTokens)
			assert.NotSame(t, current.OutputTokensDetails, merged.OutputTokensDetails)
			if incoming.OutputTokensDetails != nil {
				assert.NotSame(t, incoming.OutputTokensDetails, merged.OutputTokensDetails)
			}
			canonical, ok := NewClaudeMessagesBillingUsage(merged).CanonicalUsage()
			require.True(t, ok)
			assert.Equal(t, 120, canonical.CompletionTokens, "thinking remains a subset, never an added charge")
			assert.Equal(t, 131, canonical.TotalTokens)
			merged.OutputTokensDetails.ThinkingTokens = 1
			assert.Equal(t, 40, current.OutputTokensDetails.ThinkingTokens)
			if incoming.OutputTokensDetails != nil {
				assert.Equal(t, tc.want, incoming.OutputTokensDetails.ThinkingTokens)
			}
		})
	}
}

func TestClaudeOutputCountPresenceSurvivesZero(t *testing.T) {
	for _, tc := range []struct {
		body     string
		reported bool
		count    int
	}{
		{`{"input_tokens":11}`, false, 0},
		{`{"output_tokens":null}`, false, 0},
		{`{"output_tokens":0}`, true, 0},
		{`{"output_tokens":7}`, true, 7},
	} {
		t.Run(tc.body, func(t *testing.T) {
			var usage ClaudeUsage
			require.NoError(t, kitutil.Unmarshal([]byte(tc.body), &usage))
			assert.Equal(t, tc.reported, usage.OutputTokensReported)
			assert.Equal(t, tc.count, usage.OutputTokens)
			cloned := cloneClaudeUsage(&usage)
			assert.Equal(t, tc.reported, cloned.OutputTokensReported)
			wire, err := kitutil.Marshal(&usage)
			require.NoError(t, err)
			assert.NotContains(t, string(wire), "OutputTokensReported")
		})
	}
}
