package service

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

func TestScopedTextIngressShapeAcceptsNativeTextOnly(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		format     types.RelayFormat
	}{
		{"chat-prose-url", `{"model":"gpt-4o","messages":[{"role":"user","content":"Explain https://example.invalid/path. 你好。"}],"max_tokens":80}`, types.RelayFormatOpenAI},
		{"chat-text-blocks", `{"model":"gpt-4o","messages":[{"role":"developer","content":"Use short paragraphs"},{"role":"user","name":"caller_1","content":[{"type":"text","text":"Hello"}]}],"max_completion_tokens":80,"stream":true,"stream_options":{"include_usage":true},"store":false}`, types.RelayFormatOpenAI},
		{"claude-string-system", `{"model":"claude-3-5-sonnet","system":"Answer in Chinese","messages":[{"role":"user","content":"Show an example URL"},{"role":"assistant","content":"Here it is."}],"max_tokens":20,"stream":false}`, types.RelayFormatClaude},
		{"claude-system-and-user-blocks", `{"model":"claude-3-5-sonnet","system":[{"type":"text","text":"Plain prose"}],"messages":[{"role":"user","content":[{"type":"text","text":"What is \ud83d\ude00?"}]}],"max_tokens":40}`, types.RelayFormatClaude},
		{"responses-string", `{"model":"some/model:alias","input":"Summarize an example URL, not its contents","instructions":"Use simple language","max_output_tokens":64,"store":false}`, types.RelayFormatOpenAIResponses},
		{"unrelated-model-punctuation", `{"model":"vendor/catalog:model-v2-high","input":"Hello","max_output_tokens":64}`, types.RelayFormatOpenAIResponses},
		{"responses-message-history", `{"model":"gpt-4o","input":[{"role":"developer","content":"Be brief"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Hello"}]},{"type":"message","role":"user","content":[{"type":"input_text","text":"Again please"}]}],"max_output_tokens":32,"stream":true}`, types.RelayFormatOpenAIResponses},
		{"exact-cap-boundary", fmt.Sprintf(`{"model":"gpt-4o","input":"hello","max_output_tokens":%d}`, common.MaxRequestTokens), types.RelayFormatOpenAIResponses},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := []byte(tc.body)
			require.NoError(t, ValidateScopedTextIngressShape(original, tc.format))
			require.Equal(t, tc.body, string(original))
		})
	}
}

func TestScopedTextIngressShapeRejectsUnsafeAndAmbiguousControls(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		format     types.RelayFormat
	}{
		{"duplicate-model", `{"model":"gpt-4o","\u006dodel":"other","input":"hi","max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"case-folded-cap", `{"model":"gpt-4o","input":"hi","max_output_tokens":8,"MAX_OUTPUT_TOKENS":9999}`, types.RelayFormatOpenAIResponses},
		{"duplicate-nested", `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"text","text":"hi","text":"again"}]}],"max_tokens":8}`, types.RelayFormatClaude},
		{"duplicate-object-before-null", `{"model":"gpt-4o","input":null,"input":"hi","max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"malformed-surrogate", `{"model":"gpt-4o","input":"\ud800","max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"trailing-body", `{"model":"gpt-4o","input":"hi","max_output_tokens":8}{}`, types.RelayFormatOpenAIResponses},
		{"image-url-chat", `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.invalid/a"}}]}],"max_tokens":8}`, types.RelayFormatOpenAI},
		{"text-block-with-hidden-media", `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"text","text":"hi","image_url":null}]}],"max_tokens":8}`, types.RelayFormatOpenAI},
		{"inline-claude-media", `{"model":"claude","system":[{"type":"image","source":{"type":"base64","data":"aGk="}}],"messages":[{"role":"user","content":"Hi"}],"max_tokens":8}`, types.RelayFormatClaude},
		{"responses-file", `{"model":"gpt-4o","input":[{"role":"user","content":[{"type":"input_file","file_url":"https://example.invalid/a"}]}],"max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"responses-item-reference", `{"model":"gpt-4o","input":[{"type":"item_reference","id":"opaque"}],"max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"responses-carried-id", `{"model":"gpt-4o","input":[{"type":"message","id":"opaque","role":"user","content":"hi"}],"max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"tools-even-empty", `{"model":"gpt-4o","input":"hi","tools":[],"max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"continuation-even-null", `{"model":"gpt-4o","input":"hi","previous_response_id":null,"max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"vendor-extra-even-empty", `{"model":"gpt-4o","input":"hi","extra_body":{},"max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"tool-role", `{"model":"gpt-4o","messages":[{"role":"tool","content":"hi"}],"max_tokens":8}`, types.RelayFormatOpenAI},
		{"claude-thinking", `{"model":"claude","messages":[{"role":"user","content":"hi"}],"thinking":{"type":"enabled","budget_tokens":8},"max_tokens":24}`, types.RelayFormatClaude},
		{"model-modifier", `{"model":"gpt-4o@high","input":"hi","max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"search-preview-model", `{"model":"gpt-4o-search-preview","input":"hi","max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"stream-usage-not-enabled", `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"stream":true,"stream_options":{"include_usage":false},"max_tokens":8}`, types.RelayFormatOpenAI},
		{"stream-null", `{"model":"gpt-4o","input":"hi","stream":null,"max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"store-true", `{"model":"gpt-4o","input":"hi","store":true,"max_output_tokens":8}`, types.RelayFormatOpenAIResponses},
		{"dual-cap", `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"max_tokens":8,"max_completion_tokens":8}`, types.RelayFormatOpenAI},
		{"wrong-format", `{"model":"gpt-4o","input":"hi","max_output_tokens":8}`, types.RelayFormatOpenAIResponsesCompaction},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateScopedTextIngressShape([]byte(tc.body), tc.format)
			require.Error(t, err)
			// Never propagate raw parse errors, request text, Key, or field name.
			require.Contains(t, []error{errScopedTextIngressShape, errScopedTextIngressJSON}, err)
		})
	}
	for _, cap := range []string{"null", "0", "-1", `"8"`, "8.0", "1e3", "18446744073709551615", fmt.Sprint(common.MaxRequestTokens + 1)} {
		body := fmt.Sprintf(`{"model":"gpt-4o","input":"hi","max_output_tokens":%s}`, cap)
		require.ErrorIs(t, ValidateScopedTextIngressShape([]byte(body), types.RelayFormatOpenAIResponses), errScopedTextIngressShape, cap)
	}
}

func TestScopedTextIngressShapeRejectsModelAliasesRecognizedByHost(t *testing.T) {
	for _, name := range []string{
		"gpt-5.6-sol-high", "vendor/gpt-5.6-sol-high", "partner/o3-mini-none", "vendor/GPT-5.6-sol-HIGH",
		"gpt-5.1-codex-max", // A mutable exemption does not open the pilot parser.
		"claude-sonnet-4-6-thinking-32768", "partner/vendor/claude-sonnet-4-6-thinking-bad",
		"vendor/claude-sonnet-4-6-nothinking", "vendor/claude-sonnet-4-6-thinking-",
		"google/gemini-2.5-pro-thinking-2048", "google/gemini-2.5-pro-thinking-failed",
		"deepseek-v4-flash-max", "vendor/deepseek-flash-low",
	} {
		body := fmt.Sprintf(`{"model":%q,"input":"hi","max_output_tokens":8}`, name)
		require.ErrorIs(t, ValidateScopedTextIngressShape([]byte(body), types.RelayFormatOpenAIResponses), errScopedTextIngressShape, name)
	}
}

func TestScopedTextIngressShapeBoundsInspection(t *testing.T) {
	base := `{"model":"gpt-4o","input":"hi","max_output_tokens":8}`
	boundary := base + strings.Repeat(" ", MaxScopedTextIngressBytes-len(base))
	require.NoError(t, ValidateScopedTextIngressShape([]byte(boundary), types.RelayFormatOpenAIResponses))
	for _, body := range []string{
		boundary + " ",
		strings.Repeat("[", maxScopedTextIngressDepth+1) + "null" + strings.Repeat("]", maxScopedTextIngressDepth+1),
		"[" + strings.Repeat("0,", maxScopedTextIngressNodes) + "0]",
	} {
		require.ErrorIs(t, ValidateScopedTextIngressShape([]byte(body), types.RelayFormatOpenAIResponses), errScopedTextIngressSize)
	}
	require.ErrorIs(t, ValidateScopedTextIngressShape([]byte{'"', 0xff, '"'}, types.RelayFormatOpenAIResponses), errScopedTextIngressJSON)
}
