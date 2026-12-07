package channel

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/require"
)

const scopedChatNativeQualifiedBufferedFixture = `{"id":"synthetic-buffered","object":"chat.completion","created":1,"model":"gpt-4.1","choices":[{"index":0,"message":{"role":"assistant","content":"synthetic text","refusal":null,"annotations":[]},"finish_reason":"stop","logprobs":null}],"usage":{"prompt_tokens":9,"completion_tokens":2,"total_tokens":11,"prompt_tokens_details":{"cached_tokens":0}},"service_tier":"default"}`

func TestScopedChatNativeBufferedInspectorRequiresExactAuthoritativeUsage(t *testing.T) {
	body := []byte(" \n" + scopedChatNativeQualifiedBufferedFixture + "\n")
	expected := scopedChatNativeWireExpectation{"gpt-4.1", 24, false}
	usage, ok := inspectScopedChatNativeBufferedUsage(body, expected)
	require.True(t, ok)
	require.Equal(t, scopedChatNativeBufferedUsage{sha256.Sum256(body), 9, 2, 11}, usage)
	body[0] = '!'
	require.NotEqual(t, sha256.Sum256(body), usage.responseDigest)

	zero := strings.Replace(scopedChatNativeQualifiedBufferedFixture, `"completion_tokens":2,"total_tokens":11`, `"completion_tokens":0,"total_tokens":9`, 1)
	zero = strings.Replace(zero, `"content":"synthetic text"`, `"content":""`, 1)
	usage, ok = inspectScopedChatNativeBufferedUsage([]byte(zero), expected)
	require.True(t, ok, "an explicitly reported zero is not an estimate")
	require.Zero(t, usage.completion)
}

func TestScopedChatNativeBufferedInspectorRejectsAmbiguousAndUnsupportedResponses(t *testing.T) {
	body := scopedChatNativeQualifiedBufferedFixture
	changed := func(from, to string) []byte {
		t.Helper()
		require.Contains(t, body, from)
		return []byte(strings.Replace(body, from, to, 1))
	}
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"empty", nil},
		{"truncated", []byte(body[:len(body)-1])},
		{"second JSON", []byte(body + `{}`)},
		{"missing model", changed(`"model":"gpt-4.1",`, "")},
		{"different snapshot needs canonical pricing proof", changed(`"gpt-4.1"`, `"gpt-4.1-2025-04-14"`)},
		{"wrong object", changed(`"chat.completion"`, `"chat.completion.chunk"`)},
		{"missing id", changed(`"id":"synthetic-buffered",`, "")},
		{"invalid created", changed(`"created":1`, `"created":1e0`)},
		{"error even with plausible usage", changed(`"usage":`, `"error":{"message":"do not log"},"usage":`)},
		{"wrong choice index", changed(`"index":0`, `"index":1`)},
		{"duplicate choice", changed(`"logprobs":null}],`, `"logprobs":null},{}],`)},
		{"unsupported finish", changed(`"stop"`, `"content_filter"`)},
		{"nontext content", changed(`"content":"synthetic text"`, `"content":[{"type":"text"}]`)},
		{"refusal", changed(`"refusal":null`, `"refusal":"unavailable"`)},
		{"annotations", changed(`"annotations":[]`, `"annotations":[{}]`)},
		{"tool calls", changed(`"refusal":null`, `"tool_calls":[]`)},
		{"different tier", changed(`"service_tier":"default"`, `"service_tier":"priority"`)},
		{"missing usage", changed(`"usage":`, `"not_usage":`)},
		{"missing completion", changed(`"completion_tokens":2,`, "")},
		{"zero output contradicts nonempty content", changed(`"completion_tokens":2,"total_tokens":11`, `"completion_tokens":0,"total_tokens":9`)},
		{"negative zero", changed(`"completion_tokens":2`, `"completion_tokens":-0`)},
		{"completion is string", changed(`"completion_tokens":2`, `"completion_tokens":"2"`)},
		{"completion is decimal", changed(`"completion_tokens":2`, `"completion_tokens":2.0`)},
		{"inconsistent sum", changed(`"total_tokens":11`, `"total_tokens":12`)},
		{"duplicate usage field", changed(`"prompt_tokens":9`, `"prompt_tokens":9,"prompt_tokens":9`)},
		{"escaped duplicate usage field", changed(`"prompt_tokens":9`, `"prompt_tokens":9,"\u0070rompt_tokens":9`)},
		{"cache counts", changed(`"cached_tokens":0`, `"cached_tokens":1`)},
		{"unknown pricing extension", changed(`"cached_tokens":0`, `"cached_tokens":0,"upstream_cost":0`)},
		{"invalid Unicode escape", changed(`synthetic text`, `\ud800`)},
		{"invalid UTF8", append([]byte{0xff}, []byte(body)...)},
		{"too large", []byte(strings.Repeat(" ", scopedChatNativeResponseLimit+1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			usage, ok := inspectScopedChatNativeBufferedUsage(tc.body, scopedChatNativeWireExpectation{"gpt-4.1", 24, false})
			require.False(t, ok)
			require.Zero(t, usage)
		})
	}
	for _, expectation := range []scopedChatNativeWireExpectation{
		{"gpt-4.1", 24, true}, {"", 24, false}, {"gpt-4.1", 0, false}, {"gpt-4.1", 1, false},
		{"gpt-4.1", uint64(common.MaxRequestTokens) + 1, false},
	} {
		usage, ok := inspectScopedChatNativeBufferedUsage([]byte(body), expectation)
		require.False(t, ok)
		require.Zero(t, usage)
	}
}

func TestScopedChatNativeBufferedNilOrZeroPermitCannotMintTerminal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, permit := range []*service.ScopedChatDispatchPermit{nil, {}} {
		attempt := scopedChatNativeUnsentAttempt(t)
		result, err := attempt.receiveBufferedWithPermit(ctx, permit)
		require.ErrorIs(t, err, errScopedChatNativeAttempt)
		require.Zero(t, result)
	}
}

func TestScopedChatNativeCandidatesFormattingDoesNotExposeState(t *testing.T) {
	buffered := scopedChatNativeReceivedBuffered{state: &scopedChatNativeReceivedBufferedState{
		body: []byte("sensitive fixture-response"), usage: scopedChatNativeBufferedUsage{prompt: 42},
	}}
	stream := scopedChatNativeReceivedStream{state: &scopedChatNativeReceivedStreamState{
		evidence: scopedChatNativeSSEEvidence{terminalFrames: []byte("sensitive fixture-terminal"), prompt: 42},
	}}
	for _, format := range []string{"%v", "%#v", "%+v", "%s", "%q"} {
		for _, tc := range []struct {
			value any
			want  string
		}{
			{buffered, "[scoped Chat buffered terminal candidate]"}, {&buffered, "[scoped Chat buffered terminal candidate]"},
			{stream, "[scoped Chat stream terminal candidate]"}, {&stream, "[scoped Chat stream terminal candidate]"},
		} {
			require.Equal(t, tc.want, fmt.Sprintf(format, tc.value))
		}
	}
}
