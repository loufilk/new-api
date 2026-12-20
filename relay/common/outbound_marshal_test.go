package common

import (
	stdjson "encoding/json"
	"strings"
	"testing"

	rootcommon "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertOutboundMatchesCommonMarshal[T any](t *testing.T, value T) {
	t.Helper()

	expected, err := rootcommon.Marshal(value)
	require.NoError(t, err)
	actual, err := MarshalOutboundRequest(value)
	require.NoError(t, err)
	assert.Equal(t, expected, actual)
}

func decodeChatFixture(t *testing.T, fixture string) dto.GeneralOpenAIRequest {
	t.Helper()

	var request dto.GeneralOpenAIRequest
	require.NoError(t, rootcommon.Unmarshal([]byte(fixture), &request))
	return request
}

func decodeResponsesFixture(t *testing.T, fixture string) dto.OpenAIResponsesRequest {
	t.Helper()

	var request dto.OpenAIResponsesRequest
	require.NoError(t, rootcommon.Unmarshal([]byte(fixture), &request))
	return request
}

func TestMarshalOutboundRequestChatFixtures(t *testing.T) {
	fixtures := []struct {
		name     string
		fixture  string
		expected string
	}{
		{
			name:    "plain text",
			fixture: `{"model":"chat-model","messages":[{"role":"user","content":"hello"}]}`,
		},
		{
			name:    "multimodal content",
			fixture: `{"model":"vision-model","messages":[{"role":"user","content":[{"type":"text","text":"describe this"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AA==","detail":"low"}},{"type":"input_audio","input_audio":{"data":"AA==","format":"wav"}},{"type":"file","file":{"filename":"note.txt","file_data":"SGk="}}]}]}`,
		},
		{
			name:    "tool calls and tool result",
			fixture: `{"model":"tool-model","messages":[{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"x\"}"}}]},{"role":"tool","tool_call_id":"call_1","content":"result"}],"tools":[{"type":"function","function":{"name":"lookup","description":"Look up","parameters":{"type":"object","properties":{"q":{"type":"string"}}}}}],"tool_choice":{"type":"function","function":{"name":"lookup"}}}`,
		},
		{
			name:     "unicode escapes and special characters",
			fixture:  `{"model":"unicode-model","messages":[{"role":"user","content":"\u4e16\u754c \"quotes\" \\slash\nline <>& \u2028\u2029"}]}`,
			expected: `{"model":"unicode-model","messages":[{"role":"user","content":"世界 \"quotes\" \\slash\nline \u003c\u003e\u0026 \u2028\u2029"}]}`,
		},
		{
			name:     "explicit zero values",
			fixture:  `{"model":"zero-model","messages":[{"role":"user","content":"zero"}],"stream":false,"max_tokens":0,"temperature":0,"top_p":0,"n":0,"frequency_penalty":0,"seed":0,"logprobs":false}`,
			expected: `{"model":"zero-model","messages":[{"role":"user","content":"zero"}],"stream":false,"max_tokens":0,"temperature":0,"top_p":0,"n":0,"frequency_penalty":0,"seed":0,"logprobs":false}`,
		},
		{
			name:    "null content",
			fixture: `{"model":"null-content-model","messages":[{"role":"user","content":null}]}`,
		},
		{
			name:     "kimi tool loading message",
			fixture:  `{"model":"kimi-k2","messages":[{"role":"system","tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}]}]}`,
			expected: `{"model":"kimi-k2","messages":[{"role":"system","tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}]}]}`,
		},
		{
			name:     "qwen thinking budget",
			fixture:  `{"model":"qwen-max","thinking_budget":1024,"messages":[{"role":"user","content":"think"}]}`,
			expected: `{"model":"qwen-max","messages":[{"role":"user","content":"think"}],"thinking_budget":1024}`,
		},
		{
			name:     "non qwen thinking budget",
			fixture:  `{"model":"gpt-5","thinking_budget":1024,"messages":[{"role":"user","content":"think"}]}`,
			expected: `{"model":"gpt-5","messages":[{"role":"user","content":"think"}]}`,
		},
	}

	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			request := decodeChatFixture(t, fixture.fixture)
			assertOutboundMatchesCommonMarshal(t, request)
			assertOutboundMatchesCommonMarshal(t, &request)
			if fixture.expected != "" {
				actual, err := MarshalOutboundRequest(request)
				require.NoError(t, err)
				assert.Equal(t, fixture.expected, string(actual))
			}
		})
	}
}

func largeChatFixture(t *testing.T, size int) string {
	t.Helper()

	tail := ` quote " and slash \\ `
	content := strings.Repeat("x", 4096) + tail + strings.Repeat("x", size-4096-len(tail))
	encoded, err := rootcommon.Marshal(content)
	require.NoError(t, err)
	return `{"model":"large-model","messages":[{"role":"user","content":` + string(encoded) + `}]}`
}

func largeMultimodalChatFixture(t *testing.T) string {
	t.Helper()

	text, err := rootcommon.Marshal(strings.Repeat("t", 20*1024))
	require.NoError(t, err)
	imageURL, err := rootcommon.Marshal("data:image/png;base64," + strings.Repeat("A", 300*1024))
	require.NoError(t, err)
	return `{"model":"large-multimodal-model","messages":[{"role":"user","content":[{"type":"text","text":` + string(text) + `},{"type":"image_url","image_url":{"url":` + string(imageURL) + `}}]}]}`
}

func TestMarshalOutboundRequestLargeChatFixtures(t *testing.T) {
	fixtures := []struct {
		name    string
		fixture string
	}{
		{name: "20KB", fixture: largeChatFixture(t, 20*1024)},
		{name: "300KB", fixture: largeChatFixture(t, 300*1024)},
		{name: "multimodal", fixture: largeMultimodalChatFixture(t)},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			request := decodeChatFixture(t, fixture.fixture)
			assert.Len(t, request.Messages, 1)
			assertOutboundMatchesCommonMarshal(t, request)
			assertOutboundMatchesCommonMarshal(t, &request)
		})
	}
}

func TestMarshalOutboundRequestResponsesFixtures(t *testing.T) {
	fixtures := []struct {
		name    string
		fixture string
	}{
		{
			name:    "string input",
			fixture: `{"model":"responses-model","input":"hello"}`,
		},
		{
			name:    "item input",
			fixture: `{"model":"responses-model","input":[{"type":"input_text","text":"describe this"},{"type":"input_image","image_url":"data:image/png;base64,AA==","detail":"low"}]}`,
		},
		{
			name:    "qwen thinking budget",
			fixture: `{"model":"qwen-plus","input":"think","thinking_budget":2048}`,
		},
		{
			name:    "non qwen thinking budget",
			fixture: `{"model":"responses-model","input":"think","thinking_budget":2048}`,
		},
	}

	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			request := decodeResponsesFixture(t, fixture.fixture)
			assertOutboundMatchesCommonMarshal(t, request)
			assertOutboundMatchesCommonMarshal(t, &request)

			actual, err := MarshalOutboundRequest(request)
			require.NoError(t, err)
			if fixture.name == "qwen thinking budget" {
				assert.Contains(t, string(actual), `"thinking_budget":2048`)
			}
			if fixture.name == "non qwen thinking budget" {
				assert.NotContains(t, string(actual), `"thinking_budget"`)
			}
		})
	}
}

func TestMarshalOutboundRequestTypedNilAndNonMutation(t *testing.T) {
	var chat *dto.GeneralOpenAIRequest
	var responses *dto.OpenAIResponsesRequest

	chatExpected, err := rootcommon.Marshal(chat)
	require.NoError(t, err)
	chatActual, err := MarshalOutboundRequest(chat)
	require.NoError(t, err)
	assert.Equal(t, []byte("null"), chatActual)
	assert.Equal(t, chatExpected, chatActual)

	responsesExpected, err := rootcommon.Marshal(responses)
	require.NoError(t, err)
	responsesActual, err := MarshalOutboundRequest(responses)
	require.NoError(t, err)
	assert.Equal(t, []byte("null"), responsesActual)
	assert.Equal(t, responsesExpected, responsesActual)

	request := decodeChatFixture(t, `{"model":"gpt-5","thinking_budget":1024,"messages":[{"role":"user","content":"keep this request unchanged"}]}`)
	before := append(stdjson.RawMessage(nil), request.ThinkingBudget...)
	_, err = MarshalOutboundRequest(&request)
	require.NoError(t, err)
	assert.Equal(t, before, request.ThinkingBudget)
}

func TestMarshalOutboundRequestErrorMatchesCommonMarshal(t *testing.T) {
	invalid := dto.GeneralOpenAIRequest{
		Model:     "invalid-json",
		Verbosity: stdjson.RawMessage("{"),
	}

	for _, testCase := range []struct {
		name  string
		value any
	}{
		{name: "value", value: invalid},
		{name: "pointer", value: &invalid},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			value := testCase.value
			_, expectedErr := rootcommon.Marshal(value)
			require.Error(t, expectedErr)
			actual, actualErr := MarshalOutboundRequest(value)
			require.Error(t, actualErr)
			assert.Nil(t, actual)
			assert.EqualError(t, actualErr, expectedErr.Error())
		})
	}
}

func TestMarshalOutboundRequestOtherTypesUseCommonMarshal(t *testing.T) {
	value := struct {
		Value string `json:"value"`
	}{Value: "unchanged"}

	assertOutboundMatchesCommonMarshal(t, value)
	assertOutboundMatchesCommonMarshal(t, &value)
}
