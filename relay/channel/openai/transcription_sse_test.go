package openai

import (
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

func TestBufferedTranscriptionSSEPreservesDocumentedEvents(t *testing.T) {
	const delta = "event: transcript.text.delta\r\ndata: " + `{"type":"transcript.text.delta","delta":"早上好"}` + "\r\n\r\n"
	const done = "event: transcript.text.done\r\ndata: " + `{"type":"transcript.text.done","text":"早上好","languages":[{"code":"zh"}],"usage":{"type":"tokens","input_tokens":7,"input_token_details":{"audio_tokens":4,"text_tokens":3},"output_tokens":3,"total_tokens":10}}` + "\r\n\r\n"
	const segment = "data: " + `{"type":"transcript.text.segment","id":"seg_1","start":0,"end":1,"text":"早上好","speaker":"A"}` + "\n\n"
	const unmeasured = "data: " + `{"type":"transcript.text.done","text":"早上好"}` + "\n\n"
	for _, tc := range []struct {
		name, format, body string
		optedIn, delivered bool
		tokens             int
	}{
		{"token receipt", "", delta + done, true, true, 10},
		{"speaker and review", "diarized_json", delta + segment + unmeasured, true, true, 0},
		{"unsolicited stream", "json", delta + done, false, false, 0},
		{"no terminal", "json", delta, true, false, 0},
		{"transport marker alone", "json", delta + "data: [DONE]\n\n", true, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, w, info, resp := responsesStreamFixture(t, strings.NewReader(tc.body))
			c.Set(audioTranscriptionStreamKey, tc.optedIn)
			info.IsStream = false // The previous STT transport buffered this body.
			info.RelayMode = relayconstant.RelayModeAudioTranscription
			info.SetEstimatePromptTokens(101)
			resp.Header.Set("Content-Type", "text/event-stream; charset=utf-8")
			problem, usage := OpenaiSTTHandler(c, resp, info, tc.format)
			if !tc.delivered {
				require.NotNil(t, problem)
				require.True(t, types.IsSkipRetryError(problem))
				require.False(t, c.Writer.Written())
				require.Nil(t, usage)
				require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
				return
			}
			require.Nil(t, problem)
			require.NotNil(t, usage)
			require.Equal(t, tc.tokens, usage.TotalTokens)
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, tc.body, w.Body.String())
			require.Equal(t, "text/event-stream; charset=utf-8", w.Header().Get("Content-Type"))
			require.Equal(t, tc.tokens == 0, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
			if tc.tokens != 0 {
				require.Equal(t, 4, usage.PromptTokensDetails.AudioTokens)
				require.Equal(t, 3, usage.PromptTokensDetails.TextTokens)
			}
		})
	}
}

func TestTranscriptionMismatchedMediaKeepsReviewReceipt(t *testing.T) {
	c, _, info, resp := responsesStreamFixture(t, strings.NewReader(`{"text":"bonjour","usage":{"type":"tokens","input_tokens":7,"output_tokens":3,"total_tokens":10}}`))
	resp.Header.Set("Content-Type", "application/xml")
	problem, usage := OpenaiSTTHandler(c, resp, info, "json")
	require.NotNil(t, problem)
	require.True(t, types.IsSkipRetryError(problem))
	require.NotNil(t, usage)
	require.Equal(t, 10, usage.TotalTokens)
	require.True(t, common.GetContextKeyBool(c, constant.ContextKeyUpstreamResponseUsageIncomplete))
	require.False(t, common.GetContextKeyBool(c, constant.ContextKeyResponsesPartialUsage))
	require.False(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
	require.False(t, c.Writer.Written())
}
