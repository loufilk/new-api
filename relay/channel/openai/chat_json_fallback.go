package openai

import (
	"encoding/json"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// bufferedChatChunk turns a complete Chat reply into a single terminal chunk.
// Reuse the normal SSE delivery, privacy, usage and choice-count checks. Keep
// provider extensions in the message and never fabricate a missing finish.
func bufferedChatChunk(document string) (string, bool) {
	var obj map[string]json.RawMessage
	if common.UnmarshalJsonStr(document, &obj) != nil || obj == nil {
		return "", false
	}
	if raw := obj["error"]; len(raw) != 0 && string(raw) != "null" {
		var envelope dto.SimpleResponse
		if common.UnmarshalJsonStr(document, &envelope) != nil {
			return "", false
		}
		e := envelope.GetOpenAIError()
		if e == nil || (e.Message == "" && e.Type == "" && e.Code == nil) {
			return "", false
		}
		// Preserve explicit failure and receipt together; mixed output
		// cannot be certified unused and must go to manual review.
		if raw := obj["choices"]; len(raw) > 0 {
			var choices []json.RawMessage
			if common.Unmarshal(raw, &choices) != nil || len(choices) > 0 {
				return "", false
			}
		}
		encoded, err := common.Marshal(e)
		if err != nil {
			return "", false
		}
		obj["error"] = encoded
	} else {
		var choices []map[string]json.RawMessage
		if common.Unmarshal(obj["choices"], &choices) != nil || len(choices) == 0 {
			return "", false
		}
		for _, choice := range choices {
			message := choice["message"]
			var finish string
			if len(message) == 0 || message[0] != '{' || choice["delta"] != nil ||
				common.Unmarshal(choice["finish_reason"], &finish) != nil || finish == "" {
				return "", false
			}
			choice["delta"] = message
			delete(choice, "message")
		}
		encoded, err := common.Marshal(choices)
		if err != nil {
			return "", false
		}
		obj["choices"] = encoded
		obj["object"] = json.RawMessage(`"chat.completion.chunk"`)
	}
	body, err := common.Marshal(obj)
	if err != nil {
		return "", false
	}
	var frame dto.ChatCompletionsStreamResponse
	if common.Unmarshal(body, &frame) != nil {
		return "", false
	}
	return string(body), true
}
