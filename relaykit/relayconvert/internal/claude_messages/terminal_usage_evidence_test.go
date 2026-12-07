package claudemessages

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeTerminalUsageNeedsExplicitFinalCount(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		final      bool
	}{
		{"no output field", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":11}}`, false},
		{"no stop reason", `{"type":"message_delta","usage":{"output_tokens":7}}`, false},
		{"negative output", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":-7}}`, false},
		{"explicit zero", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`, true},
		{"measured terminal", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := &ClaudeResponseInfo{Usage: &dto.Usage{PromptTokens: 11}}
			var event dto.ClaudeResponse
			require.NoError(t, kitutil.Unmarshal([]byte(tc.body), &event))
			require.True(t, FormatClaudeResponseInfo(&event, nil, state))
			assert.True(t, state.StreamStarted)
			assert.Equal(t, tc.final, state.FinalOutputUsageReported)
			if tc.final {
				require.NoError(t, kitutil.Unmarshal([]byte(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"later"}}`), &event))
				require.True(t, FormatClaudeResponseInfo(&event, nil, state))
				assert.False(t, state.FinalOutputUsageReported, "later content invalidates the earlier terminal measurement")
			}
		})
	}
}
