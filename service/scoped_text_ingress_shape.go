package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/relaykit/types"
)

const (
	// MaxScopedTextIngressBytes bounds decoded ingress bytes. A future reader
	// must also enforce this limit before materializing a copy of the body.
	MaxScopedTextIngressBytes = 1 << 20
	maxScopedTextIngressDepth = 8
	maxScopedTextIngressNodes = 8192
)

var (
	errScopedTextIngressSize    = errors.New("scoped text ingress exceeds the inspection budget")
	errScopedTextIngressJSON    = errors.New("scoped text ingress requires unambiguous JSON")
	errScopedTextIngressShape   = errors.New("scoped text ingress only supports bounded plain-text requests")
	scopedTextIngressModel      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,255}$`)
	scopedTextIngressAuthorName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// ValidateScopedTextIngressShape is an offline classifier of the original
// bytes, not a router, authorizer, quote, or dispatch precondition by itself.
// A future caller must have pinned the authenticated scope and identified an
// ordinary HTTP path, then call this before any estimator or side-effecting
// hook. Successful validation does not qualify the transformed wire body.
// Non-target/global-mode requests must continue using their original parser.
func ValidateScopedTextIngressShape(data []byte, format types.RelayFormat) error {
	if len(data) > MaxScopedTextIngressBytes {
		return errScopedTextIngressSize
	}
	if !utf8.Valid(data) {
		return errScopedTextIngressJSON
	}
	// This codec-level token walk (not a map unmarshal) is required to see
	// duplicate decoded object keys and exact number lexemes. It never sends,
	// rewrites or logs the submitted body, including on a decoder error.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	nodes := 0
	value, err := decodeScopedTextIngressValue(dec, 0, &nodes)
	if err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errScopedTextIngressJSON
	}
	body, ok := value.(map[string]any)
	if !ok || !hasScopedTextIngressShape(body, format) {
		return errScopedTextIngressShape
	}
	return nil
}

func decodeScopedTextIngressValue(dec *json.Decoder, depth int, nodes *int) (any, error) {
	(*nodes)++
	if depth > maxScopedTextIngressDepth || *nodes > maxScopedTextIngressNodes {
		return nil, errScopedTextIngressSize
	}
	token, err := dec.Token()
	if err != nil {
		return nil, errScopedTextIngressJSON
	}
	switch token := token.(type) {
	case json.Delim:
		switch token {
		case '{':
			fields := make(map[string]any)
			for dec.More() {
				keyToken, err := dec.Token()
				key, isString := keyToken.(string)
				if err != nil || !isString || strings.ContainsRune(key, utf8.RuneError) {
					return nil, errScopedTextIngressJSON
				}
				if _, duplicate := fields[key]; duplicate {
					return nil, errScopedTextIngressJSON
				}
				value, err := decodeScopedTextIngressValue(dec, depth+1, nodes)
				if err != nil {
					return nil, err
				}
				fields[key] = value
			}
			if end, err := dec.Token(); err != nil || end != json.Delim('}') {
				return nil, errScopedTextIngressJSON
			}
			return fields, nil
		case '[':
			var items []any
			for dec.More() {
				value, err := decodeScopedTextIngressValue(dec, depth+1, nodes)
				if err != nil {
					return nil, err
				}
				items = append(items, value)
			}
			if end, err := dec.Token(); err != nil || end != json.Delim(']') {
				return nil, errScopedTextIngressJSON
			}
			return items, nil
		}
	case string:
		// The decoder replaces malformed escaped surrogate units with U+FFFD.
		// This conservative grammar rejects U+FFFD regardless of its provenance.
		if !strings.ContainsRune(token, utf8.RuneError) {
			return token, nil
		}
	case bool, json.Number, nil:
		return token, nil
	}
	return nil, errScopedTextIngressJSON
}

func hasScopedTextIngressShape(body map[string]any, format types.RelayFormat) bool {
	model, ok := body["model"].(string)
	if !ok || !validScopedTextIngressModel(model) {
		return false
	}
	if value, present := body["stream"]; present {
		if _, ok := value.(bool); !ok {
			return false
		}
	}
	if value, present := body["store"]; present && value != false {
		return false
	}
	if value, present := body["stream_options"]; present {
		options, ok := value.(map[string]any)
		if !ok || body["stream"] != true || len(options) != 1 || options["include_usage"] != true {
			return false
		}
	}
	switch format {
	case types.RelayFormatOpenAI:
		_, maxTokens := body["max_tokens"]
		_, maxCompletion := body["max_completion_tokens"]
		return scopedTextIngressFields(body, "model", "messages", "max_tokens", "max_completion_tokens", "stream", "stream_options", "store") &&
			maxTokens != maxCompletion &&
			(validScopedTextIngressCap(body["max_tokens"]) || validScopedTextIngressCap(body["max_completion_tokens"])) &&
			validScopedTextIngressMessages(body["messages"], format)
	case types.RelayFormatClaude:
		return scopedTextIngressFields(body, "model", "messages", "max_tokens", "system", "stream") &&
			validScopedTextIngressCap(body["max_tokens"]) && validScopedTextIngressMessages(body["messages"], format) &&
			validScopedTextIngressOptionalContent(body, "system", "text")
	case types.RelayFormatOpenAIResponses:
		if !scopedTextIngressFields(body, "model", "input", "instructions", "max_output_tokens", "stream", "store") || !validScopedTextIngressCap(body["max_output_tokens"]) {
			return false
		}
		if instructions, present := body["instructions"]; present {
			if _, ok := instructions.(string); !ok {
				return false
			}
		}
		_, stringInput := body["input"].(string)
		return stringInput || validScopedTextIngressMessages(body["input"], format)
	default:
		return false
	}
}

func validScopedTextIngressModel(model string) bool {
	if !scopedTextIngressModel.MatchString(model) {
		return false
	}
	name := strings.ToLower(model)
	if strings.HasSuffix(name, "search-preview") {
		return false
	}
	// Use the same pure positive-family grammars as host conversion, forcing
	// legacy aliases on and ignoring mutable exemptions for this narrow pilot.
	// A malformed provider alias also fails; do not surface its parse error,
	// which names the model. Slash-prefixed provider namespaces are preserved
	// by these parsers, not a way to hide a suffix.
	if effort, _ := reasoning.ParseOpenAIReasoningEffortFromModelSuffix(name, nil); effort != "" {
		return false
	}
	if _, _, found, err := reasoning.ParseKnownProviderModelSuffix(name, true); found || err != nil {
		return false
	}
	bare := name[strings.LastIndexByte(name, '/')+1:]
	_, _, _, found := reasoning.ParseDeepSeekV4ThinkingSuffix(bare)
	return !found
}

func scopedTextIngressFields(body map[string]any, allowed ...string) bool {
	for key := range body {
		if !slices.Contains(allowed, key) {
			return false
		}
	}
	return true
}

func validScopedTextIngressCap(value any) bool {
	number, ok := value.(json.Number)
	if !ok {
		return false
	}
	limit, err := strconv.ParseUint(string(number), 10, 32)
	return err == nil && limit > 0 && limit <= uint64(common.MaxRequestTokens)
}

func validScopedTextIngressMessages(value any, format types.RelayFormat) bool {
	messages, ok := value.([]any)
	if !ok || len(messages) == 0 {
		return false
	}
	for _, element := range messages {
		message, ok := element.(map[string]any)
		if !ok {
			return false
		}
		role, _ := message["role"].(string)
		blockType := "text"
		switch format {
		case types.RelayFormatOpenAI:
			if !scopedTextIngressFields(message, "role", "content", "name") {
				return false
			}
			if name, present := message["name"]; present {
				value, ok := name.(string)
				if !ok || !scopedTextIngressAuthorName.MatchString(value) {
					return false
				}
			}
		case types.RelayFormatClaude:
			if !scopedTextIngressFields(message, "role", "content") || role != "user" && role != "assistant" {
				return false
			}
		case types.RelayFormatOpenAIResponses:
			if !scopedTextIngressFields(message, "role", "content", "type") {
				return false
			}
			if itemType, present := message["type"]; present && itemType != "message" {
				return false
			}
			blockType = "input_text"
			if role == "assistant" {
				blockType = "output_text"
			}
		default:
			return false
		}
		switch role {
		case "system", "developer", "user", "assistant":
		default:
			return false
		}
		if !validScopedTextIngressContent(message["content"], blockType) {
			return false
		}
	}
	return true
}

func validScopedTextIngressOptionalContent(body map[string]any, key, blockType string) bool {
	value, present := body[key]
	return !present || validScopedTextIngressContent(value, blockType)
}

func validScopedTextIngressContent(value any, blockType string) bool {
	if _, text := value.(string); text {
		return true
	}
	blocks, ok := value.([]any)
	if !ok || len(blocks) == 0 {
		return false
	}
	for _, element := range blocks {
		block, ok := element.(map[string]any)
		if !ok || len(block) != 2 || block["type"] != blockType {
			return false
		}
		if _, text := block["text"].(string); !text {
			return false
		}
	}
	return true
}
