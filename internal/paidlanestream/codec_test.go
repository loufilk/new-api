package paidlanestream

import (
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

const request = `{"model":"fixture-model","messages":[{"role":"user","content":"原始文本"}],"max_tokens":10,"stream":true,"stream_options":{"include_usage":true}}`
const first = `data: {"id":"chatcmpl-original","created":1,"object":"chat.completion.chunk","model":"fixture-model","choices":[{"index":0,"delta":{"role":"assistant","content":"你"},"finish_reason":null}],"usage":null}` + "\n\n"
const finish = `data: {"id":"chatcmpl-original","created":1,"object":"chat.completion.chunk","model":"fixture-model","choices":[{"index":0,"delta":{"content":"好"},"finish_reason":"stop"}],"usage":null}` + "\n\n"
const usage = `data: {"id":"chatcmpl-original","created":1,"object":"chat.completion.chunk","model":"fixture-model","choices":[],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}` + "\n\n"
const done = "data: [DONE]\n\n"
const terminal = first + ": heartbeat\n\n" + finish + usage + done

func TestSealedNativeSSERequestBindsProtocol(t *testing.T) {
	got, err := DecodeRequest([]byte(request))
	require.NoError(t, err)
	require.Equal(t, Request{Model: "fixture-model", OutputLimit: 10}, got)
	for name, body := range map[string]string{
		"buffered":       strings.Replace(request, `"stream":true`, `"stream":false`, 1),
		"missing_usage":  strings.Replace(request, `,"stream_options":{"include_usage":true}`, "", 1),
		"false_usage":    strings.Replace(request, `"include_usage":true`, `"include_usage":false`, 1),
		"duplicate_mode": strings.Replace(request, `"stream":true`, `"stream":true,"stream":true`, 1),
		"duplicate_text": strings.Replace(request, `"content":"原始文本"`, `"content":"原始文本","content":"replacement"`, 1),
		"tools":          strings.TrimSuffix(request, "}") + `,"tools":[]}`,
		"null_text":      strings.Replace(request, `"原始文本"`, "null", 1),
		"oversized_cap":  strings.Replace(request, `"max_tokens":10`, `"max_tokens":2147483648`, 1),
		"two_caps":       strings.Replace(request, `"max_tokens":10`, `"max_tokens":10,"max_completion_tokens":10`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := DecodeRequest([]byte(body))
			require.ErrorIs(t, err, ErrInvalid)
			require.Equal(t, Request{}, got)
		})
	}
}

func TestSealedNativeSSERequiresOriginalCompleteTerminal(t *testing.T) {
	for name, wire := range map[string]string{"lf": terminal, "crlf": strings.ReplaceAll(terminal, "\n", "\r\n")} {
		t.Run(name, func(t *testing.T) {
			got, err := Read(iotest.OneByteReader(strings.NewReader(wire)), "fixture-model")
			require.NoError(t, err)
			require.Equal(t, Evidence{ResponseDigest: sha256.Sum256([]byte(wire)), PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3}, got)
		})
	}
	for name, wire := range map[string]string{
		"missing_done":         first + finish + usage,
		"unterminated_done":    first + finish + usage + "data: [DONE]\n",
		"missing_finish":       first + usage + done,
		"missing_usage":        first + finish + done,
		"duplicate_usage":      first + finish + usage + usage + done,
		"duplicate_done":       terminal + done,
		"conflicting_usage":    first + finish + usage + strings.Replace(usage, `"total_tokens":3`, `"total_tokens":4`, 1) + done,
		"other_attempt":        first + strings.Replace(finish, "chatcmpl-original", "chatcmpl-other", 1) + usage + done,
		"other_model":          first + strings.Replace(finish, "fixture-model", "other-model", 1) + usage + done,
		"other_created":        first + strings.Replace(finish, `"created":1`, `"created":2`, 1) + usage + done,
		"usage_before_finish":  first + usage + finish + done,
		"extra_after_terminal": terminal + first,
		"duplicate_count":      first + finish + strings.Replace(usage, `"prompt_tokens":2`, `"prompt_tokens":2,"prompt_tokens":2`, 1) + done,
		"cache_extension":      first + finish + strings.Replace(usage, `"prompt_tokens":2`, `"prompt_tokens":2,"cached_tokens":1`, 1) + done,
		"bad_sum":              first + finish + strings.Replace(usage, `"total_tokens":3`, `"total_tokens":4`, 1) + done,
		"overflow_sum":         first + finish + strings.Replace(usage, `"prompt_tokens":2,"completion_tokens":1,"total_tokens":3`, `"prompt_tokens":2147483647,"completion_tokens":1,"total_tokens":2147483648`, 1) + done,
		"null_counts":          first + finish + strings.Replace(usage, `"prompt_tokens":2`, `"prompt_tokens":null`, 1) + done,
		"null_choices":         first + finish + strings.Replace(usage, `"choices":[]`, `"choices":null`, 1) + done,
		"tool_delta":           strings.Replace(first, `"role":"assistant"`, `"role":"assistant","tool_calls":[]`, 1) + finish + usage + done,
		"no_role":              strings.Replace(first, `"role":"assistant",`, "", 1) + finish + usage + done,
		"resumption":           "retry: 1\n\n" + terminal,
		"line_bound":           ":" + strings.Repeat("x", maxLineBytes) + "\n\n" + terminal,
		"stream_bound":         strings.Repeat(":"+strings.Repeat("x", 1021)+"\n\n", MaxBytes/1024) + terminal,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Read(strings.NewReader(wire), "fixture-model")
			require.ErrorIs(t, err, ErrInvalid)
			require.Equal(t, Evidence{}, got, "no partial counts may escape a truncated or conflicting stream")
		})
	}
	t.Run("read_error_even_after_done", func(t *testing.T) {
		got, err := Read(io.MultiReader(strings.NewReader(terminal), iotest.ErrReader(errors.New("upstream reset"))), "fixture-model")
		require.ErrorIs(t, err, ErrInvalid)
		require.Equal(t, Evidence{}, got)
	})
}
