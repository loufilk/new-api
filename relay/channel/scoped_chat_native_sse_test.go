package channel

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

const scopedChatSSEStart = `{"id":"synthetic-1","object":"chat.completion.chunk","created":1,"model":"gpt-4.1","choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}],"usage":null}`
const scopedChatSSEText = `{"id":"synthetic-1","object":"chat.completion.chunk","created":1,"model":"gpt-4.1","choices":[{"index":0,"delta":{"content":"synthetic text"},"finish_reason":null}],"usage":null}`
const scopedChatSSEFinish = `{"id":"synthetic-1","object":"chat.completion.chunk","created":1,"model":"gpt-4.1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":null}`
const scopedChatSSEUsageFrame = `{"id":"synthetic-1","object":"chat.completion.chunk","created":1,"model":"gpt-4.1","choices":[],"usage":{"prompt_tokens":9,"completion_tokens":2,"total_tokens":11}}`

func scopedChatSSEFixture(events ...string) []byte {
	var output strings.Builder
	for _, event := range events {
		output.WriteString("data: ")
		output.WriteString(event)
		output.WriteString("\n\n")
	}
	return []byte(output.String())
}

func TestScopedChatNativeSSEExactTerminalUsage(t *testing.T) {
	expected := scopedChatNativeWireExpectation{"gpt-4.1", 24, true}
	wire := scopedChatSSEFixture(scopedChatSSEStart, scopedChatSSEText, scopedChatSSEFinish, scopedChatSSEUsageFrame, "[DONE]")
	for _, content := range [][]byte{wire, []byte(": keepalive\r\n\r\n" + strings.ReplaceAll(string(wire), "\n", "\r\n"))} {
		evidence, err := inspectScopedChatNativeSSE(content, expected)
		require.NoError(t, err)
		require.Equal(t, 9, evidence.prompt)
		require.Equal(t, 2, evidence.completion)
		require.Equal(t, 11, evidence.total)
		require.Equal(t, sha256.Sum256(content), evidence.responseDigest)
		content[0] ^= 1
		require.NotEqual(t, sha256.Sum256(content), evidence.responseDigest, "evidence must not retain caller bytes")
	}
}

func TestScopedChatNativeSSEExplicitZeroAndSupportedDetails(t *testing.T) {
	for _, usage := range []string{
		`{"prompt_tokens":9,"completion_tokens":0,"total_tokens":9}`,
		`{"prompt_tokens":9,"completion_tokens":2,"total_tokens":11,"prompt_tokens_details":{"cached_tokens":0,"text_tokens":9},"completion_tokens_details":{"reasoning_tokens":1,"audio_tokens":0,"text_tokens":1},"usage_semantic":"openai"}`,
	} {
		frame := strings.Replace(scopedChatSSEUsageFrame, `{"prompt_tokens":9,"completion_tokens":2,"total_tokens":11}`, usage, 1)
		wire := scopedChatSSEFixture(scopedChatSSEStart, scopedChatSSEFinish, frame, "[DONE]")
		evidence, err := inspectScopedChatNativeSSE(wire, scopedChatNativeWireExpectation{"gpt-4.1", 24, true})
		require.NoError(t, err)
		require.NotNil(t, evidence)
	}
}

func TestScopedChatNativeSSEUnsupportedAndAmbiguousNeverConfersUsage(t *testing.T) {
	valid := scopedChatSSEFixture(scopedChatSSEStart, scopedChatSSEText, scopedChatSSEFinish, scopedChatSSEUsageFrame, "[DONE]")
	join := func(events ...string) []byte { return scopedChatSSEFixture(events...) }
	for _, tc := range []struct {
		name string
		wire []byte
	}{
		{"empty", nil},
		{"only DONE", join("[DONE]")},
		{"finish without usage", join(scopedChatSSEStart, scopedChatSSEFinish, "[DONE]")},
		{"usage without finish", join(scopedChatSSEStart, scopedChatSSEUsageFrame, "[DONE]")},
		{"missing DONE", join(scopedChatSSEStart, scopedChatSSEFinish, scopedChatSSEUsageFrame)},
		{"unterminated DONE", []byte(strings.TrimSuffix(string(valid), "\n"))},
		{"truncated frame", valid[:len(valid)-12]},
		{"duplicate DONE", append(append([]byte{}, valid...), join("[DONE]")...)},
		{"data after DONE", append(append([]byte{}, valid...), join(scopedChatSSEText)...)},
		{"comment after DONE", append(append([]byte{}, valid...), []byte(": late\n\n")...)},
		{"duplicate usage", join(scopedChatSSEStart, scopedChatSSEFinish, scopedChatSSEUsageFrame, scopedChatSSEUsageFrame, "[DONE]")},
		{"text after finish", join(scopedChatSSEStart, scopedChatSSEFinish, scopedChatSSEText, scopedChatSSEUsageFrame, "[DONE]")},
		{"role missing", join(scopedChatSSEText, scopedChatSSEFinish, scopedChatSSEUsageFrame, "[DONE]")},
		{"role repeated", join(scopedChatSSEStart, scopedChatSSEStart, scopedChatSSEFinish, scopedChatSSEUsageFrame, "[DONE]")},
		{"tools", []byte(strings.Replace(string(valid), `"content":"synthetic text"`, `"tool_calls":[]`, 1))},
		{"content filter", []byte(strings.Replace(string(valid), `"stop"`, `"content_filter"`, 1))},
		{"inline error", []byte(strings.Replace(string(valid), `"usage":null`, `"error":{"message":"never log this"}`, 1))},
		{"wrong model", []byte(strings.Replace(string(valid), `"model":"gpt-4.1"`, `"model":"other"`, 1))},
		{"wrong id", []byte(strings.Replace(string(valid), `"id":"synthetic-1"`, `"id":"foreign"`, 1))},
		{"different created", []byte(strings.Replace(string(valid), `"created":1`, `"created":2`, 1))},
		{"different index", []byte(strings.Replace(string(valid), `"index":0`, `"index":1`, 1))},
		{"missing index", []byte(strings.Replace(string(valid), `"index":0,`, ``, 1))},
		{"priority pricing", []byte(strings.Replace(string(valid), `"usage":null`, `"service_tier":"priority","usage":null`, 1))},
		{"duplicate key", []byte(strings.Replace(string(valid), `"prompt_tokens":9`, `"prompt_tokens":9,"prompt_tokens":8`, 1))},
		{"escaped duplicate key", []byte(strings.Replace(string(valid), `"prompt_tokens":9`, `"prompt_tokens":9,"\u0070rompt_tokens":8`, 1))},
		{"case key", []byte(strings.Replace(string(valid), `"prompt_tokens":9`, `"Prompt_Tokens":9`, 1))},
		{"missing completion", []byte(strings.Replace(string(valid), `"completion_tokens":2,`, ``, 1))},
		{"null completion", []byte(strings.Replace(string(valid), `"completion_tokens":2`, `"completion_tokens":null`, 1))},
		{"decimal completion", []byte(strings.Replace(string(valid), `"completion_tokens":2`, `"completion_tokens":2.0`, 1))},
		{"exponent completion", []byte(strings.Replace(string(valid), `"completion_tokens":2`, `"completion_tokens":2e0`, 1))},
		{"zero output contradicts nonempty content", []byte(strings.Replace(string(valid), `"completion_tokens":2,"total_tokens":11`, `"completion_tokens":0,"total_tokens":9`, 1))},
		{"negative zero", []byte(strings.Replace(string(valid), `"completion_tokens":2`, `"completion_tokens":-0`, 1))},
		{"overflow", []byte(strings.Replace(string(valid), `"prompt_tokens":9`, `"prompt_tokens":9223372036854775808`, 1))},
		{"wrong total", []byte(strings.Replace(string(valid), `"total_tokens":11`, `"total_tokens":10`, 1))},
		{"cache pricing", []byte(strings.Replace(string(valid), `"total_tokens":11`, `"total_tokens":11,"prompt_tokens_details":{"cached_tokens":1}`, 1))},
		{"audio pricing", []byte(strings.Replace(string(valid), `"total_tokens":11`, `"total_tokens":11,"completion_tokens_details":{"audio_tokens":1}`, 1))},
		{"unknown usage extension", []byte(strings.Replace(string(valid), `"total_tokens":11`, `"total_tokens":11,"cost":0`, 1))},
		{"reasoning exceeds output", []byte(strings.Replace(string(valid), `"total_tokens":11`, `"total_tokens":11,"completion_tokens_details":{"reasoning_tokens":3}`, 1))},
		{"invalid UTF8", append([]byte{0xff}, valid...)},
		{"invalid surrogate", []byte(strings.Replace(string(valid), `synthetic text`, `\ud800`, 1))},
		{"event field", append([]byte("event: message\n"), valid...)},
		{"multiline data", []byte(strings.Replace(string(valid), "data: ", "data: {}\ndata: ", 1))},
		{"bare CR", []byte(strings.Replace(string(valid), "data:", "data:\r", 1))},
		{"long line", append([]byte(":"+strings.Repeat("x", scopedChatSSELineLimit)+"\n"), valid...)},
		{"body cap", []byte(strings.Repeat("\n", scopedChatNativeResponseLimit+1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence, err := inspectScopedChatNativeSSE(tc.wire, scopedChatNativeWireExpectation{"gpt-4.1", 24, true})
			require.Nil(t, evidence)
			require.ErrorIs(t, err, errScopedChatNativeSSE)
		})
	}
	for _, expectation := range []scopedChatNativeWireExpectation{
		{"gpt-4.1", 24, false}, {"gpt-4.1", 0, true}, {"gpt-4.1", 1, true}, {"", 24, true},
	} {
		evidence, err := inspectScopedChatNativeSSE(valid, expectation)
		require.Nil(t, evidence)
		require.ErrorIs(t, err, errScopedChatNativeSSE)
	}
}

type scopedChatSSERecordingSink struct {
	frames  [][]byte
	err     error
	onFrame func()
}

func (s *scopedChatSSERecordingSink) pushScopedChatNativeFrame(_ context.Context, frame []byte) error {
	if s.err != nil {
		return s.err
	}
	s.frames = append(s.frames, append([]byte{}, frame...))
	if s.onFrame != nil {
		s.onFrame()
	}
	return nil
}

func TestScopedChatNativeSSEReaderBackpressureAndNoEarlyDONE(t *testing.T) {
	wire := scopedChatSSEFixture(scopedChatSSEStart, scopedChatSSEText, scopedChatSSEFinish, scopedChatSSEUsageFrame, "[DONE]")
	expected := scopedChatNativeWireExpectation{"gpt-4.1", 24, true}
	sink := &scopedChatSSERecordingSink{}
	evidence, err := readScopedChatNativeSSE(context.Background(), strings.NewReader(string(wire)), expected, sink)
	require.NoError(t, err)
	require.Equal(t, sha256.Sum256(wire), evidence.responseDigest)
	require.Len(t, sink.frames, 2, "finish, usage and DONE belong to the future committed-ledger adapter, not the content sink")
	require.Equal(t, scopedChatSSEFixture(scopedChatSSEFinish, scopedChatSSEUsageFrame, "[DONE]"), evidence.terminalFrames)
	for _, frame := range sink.frames {
		require.NotContains(t, string(frame), "[DONE]")
		require.NotContains(t, string(frame), `"finish_reason":"stop"`)
		require.NotContains(t, string(frame), `"prompt_tokens"`)
	}
	sink = &scopedChatSSERecordingSink{err: errors.New("synthetic bounded sink failure")}
	evidence, err = readScopedChatNativeSSE(context.Background(), strings.NewReader(string(wire)), expected, sink)
	require.Error(t, err)
	require.Nil(t, evidence)
	require.Empty(t, sink.frames)
	ctx, cancel := context.WithCancel(context.Background())
	sink = &scopedChatSSERecordingSink{onFrame: cancel}
	evidence, err = readScopedChatNativeSSE(ctx, strings.NewReader(string(wire)), expected, sink)
	require.Error(t, err)
	require.Nil(t, evidence)
	require.Len(t, sink.frames, 1)
}

func TestScopedChatNativeSSEQuotaDomainAndRequestCap(t *testing.T) {
	large := strings.Replace(scopedChatSSEUsageFrame, `"prompt_tokens":9`, `"prompt_tokens":2147483648`, 1)
	large = strings.Replace(large, `"total_tokens":11`, `"total_tokens":2147483650`, 1)
	for _, tc := range []struct {
		usage string
		cap   uint64
	}{
		{large, 24}, {scopedChatSSEUsageFrame, uint64(common.MaxRequestTokens) + 1},
	} {
		evidence, err := inspectScopedChatNativeSSE(scopedChatSSEFixture(scopedChatSSEStart, scopedChatSSEFinish, tc.usage, "[DONE]"), scopedChatNativeWireExpectation{"gpt-4.1", tc.cap, true})
		require.ErrorIs(t, err, errScopedChatNativeSSE)
		require.Nil(t, evidence)
	}
}

func TestScopedChatNativeSSEHoldsSuccessFramesWhenLaterTerminalFails(t *testing.T) {
	for _, suffix := range [][]byte{
		scopedChatSSEFixture(scopedChatSSEFinish),
		scopedChatSSEFixture(scopedChatSSEFinish, "[DONE]"),
		scopedChatSSEFixture(scopedChatSSEFinish, scopedChatSSEUsageFrame),
		scopedChatSSEFixture(scopedChatSSEFinish, scopedChatSSEUsageFrame, "[DONE]", scopedChatSSEText),
	} {
		wire := append(scopedChatSSEFixture(scopedChatSSEStart), suffix...)
		sink := &scopedChatSSERecordingSink{}
		evidence, err := readScopedChatNativeSSE(context.Background(), strings.NewReader(string(wire)), scopedChatNativeWireExpectation{"gpt-4.1", 24, true}, sink)
		require.ErrorIs(t, err, errScopedChatNativeSSE)
		require.Nil(t, evidence)
		require.Equal(t, [][]byte{scopedChatSSEFixture(scopedChatSSEStart)}, sink.frames, "later failure must not have leaked finish, usage or DONE")
	}
}
