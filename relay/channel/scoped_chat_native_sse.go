package channel

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

const (
	scopedChatSSELineLimit  = 64 << 10
	scopedChatSSEFrameLimit = 65536
)

var errScopedChatNativeSSE = errors.New("scoped Chat stream has no qualified native terminal usage")

// A source inspection result, NOT a dispatch, claim, settlement or refund
// capability. The complete isolated sender must bind it to its OWN response and
// original claim before any ledger observation. There is deliberately no caller.
// Counts are copied scalars, never fabricated from text, finish_reason or DONE.
// Owned terminal bytes are retained, not emitted by the incremental content sink.
type scopedChatNativeSSEEvidence struct {
	responseDigest            [sha256.Size]byte
	terminalFrames            []byte
	prompt, completion, total int
}

type scopedChatSSEState struct {
	id, model                                     string
	created                                       int
	seenRole, seenText, finished, seenUsage, done bool
	usage                                         dto.Usage
}

// inspectScopedChatNativeSSE is a bounded offline qualifier, not a streaming
// relay. It neither starts a request nor forwards buffered text to a client.
// Deliberately accepts only native one-choice plain text with one explicit usage
// event AFTER finish, then DONE, then clean EOF. Unsupported extensions stay
// manual/unknown; there is no fallthrough to OaiStreamHandler's usage estimator.
func inspectScopedChatNativeSSE(wire []byte, expected scopedChatNativeWireExpectation) (*scopedChatNativeSSEEvidence, error) {
	if len(wire) == 0 || len(wire) > scopedChatNativeResponseLimit {
		return nil, errScopedChatNativeSSE
	}
	return readScopedChatNativeSSE(context.Background(), bytes.NewReader(wire), expected, nil)
}

// Private backpressure seam, not an authority or exported route. A real client
// writer must implement context-aware bounded writes; currently only test sinks
// implement it. No detached goroutine, unbounded channel or automatic retry.
// Finish, usage and DONE are withheld until clean EOF/trailer checks and the
// future original-ledger adapter; even a finish chunk can look like success.
type scopedChatNativeSSEFrameSink interface {
	pushScopedChatNativeFrame(context.Context, []byte) error
}

// This reader receives only the private transport-owned body at its network
// callsite. Offline fixtures call it with their own bytes; neither path grants
// a settlement capability. It holds at most one bounded frame, not the stream.
func readScopedChatNativeSSE(ctx context.Context, input io.Reader, expected scopedChatNativeWireExpectation, sink scopedChatNativeSSEFrameSink) (*scopedChatNativeSSEEvidence, error) {
	if ctx == nil || ctx.Err() != nil || input == nil || !expected.stream || expected.model == "" || expected.outputCap == 0 || expected.outputCap > uint64(common.MaxRequestTokens) {
		return nil, errScopedChatNativeSSE
	}
	reader := bufio.NewReaderSize(input, scopedChatSSELineLimit+2)
	digest := sha256.New()
	var state scopedChatSSEState
	var data, frame, terminal []byte
	frames, total := 0, 0
	for {
		if ctx.Err() != nil {
			return nil, errScopedChatNativeSSE
		}
		line, readErr := reader.ReadSlice('\n')
		total += len(line)
		if total > scopedChatNativeResponseLimit || len(line) > scopedChatSSELineLimit+1 {
			return nil, errScopedChatNativeSSE
		}
		_, _ = digest.Write(line)
		if readErr != nil {
			if readErr != io.EOF || len(line) != 0 || len(frame) != 0 || data != nil || !state.done || !state.finished || !state.seenRole || !state.seenUsage || ctx.Err() != nil {
				return nil, errScopedChatNativeSSE
			}
			var exactDigest [sha256.Size]byte
			copy(exactDigest[:], digest.Sum(nil))
			return &scopedChatNativeSSEEvidence{
				responseDigest: exactDigest,
				terminalFrames: terminal,
				prompt:         state.usage.PromptTokens, completion: state.usage.CompletionTokens, total: state.usage.TotalTokens,
			}, nil
		}
		if len(frame)+len(line) > scopedChatSSELineLimit+2 || !utf8.Valid(line) {
			return nil, errScopedChatNativeSSE
		}
		frame = append(frame, line...)
		line = line[:len(line)-1]
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		if bytes.IndexByte(line, '\r') >= 0 || bytes.IndexByte(line, 0) >= 0 {
			return nil, errScopedChatNativeSSE
		}
		if len(line) == 0 {
			if data != nil {
				frames++
				if frames > scopedChatSSEFrameLimit || state.done || !state.accept(data, expected) {
					return nil, errScopedChatNativeSSE
				}
				if state.finished {
					// Exactly finish, then usage, then DONE can enter this path.
					// Never expose any success-looking terminal before the future
					// ledger observation/settlement adapter authorizes completion.
					if len(terminal)+len(frame) > 3*(scopedChatSSELineLimit+2) {
						return nil, errScopedChatNativeSSE
					}
					terminal = append(terminal, frame...)
				} else if sink != nil && sink.pushScopedChatNativeFrame(ctx, bytes.Clone(frame)) != nil {
					return nil, errScopedChatNativeSSE
				}
			}
			data, frame = nil, frame[:0]
			continue
		}
		if state.done {
			return nil, errScopedChatNativeSSE
		}
		if line[0] == ':' {
			continue
		}
		if data != nil || !bytes.HasPrefix(line, []byte("data:")) {
			return nil, errScopedChatNativeSSE
		}
		data = bytes.Clone(line[5:])
		if len(data) > 0 && data[0] == ' ' {
			data = data[1:]
		}
		if len(data) == 0 {
			return nil, errScopedChatNativeSSE
		}
	}
}

func (s *scopedChatSSEState) accept(data []byte, expected scopedChatNativeWireExpectation) bool {
	if bytes.Equal(data, []byte("[DONE]")) {
		if !s.finished || !s.seenRole || !s.seenUsage {
			return false
		}
		s.done = true
		return true
	}
	if s.seenUsage {
		return false
	}
	value, ok := decodeScopedChatSSEJSON(data)
	body, object := value.(map[string]any)
	if !ok || !object || !scopedChatSSEFields(body, "id", "object", "created", "model", "choices", "usage", "system_fingerprint", "service_tier") || body["object"] != "chat.completion.chunk" {
		return false
	}
	id, idOK := body["id"].(string)
	model, modelOK := body["model"].(string)
	created, createdOK := scopedChatSSECount(body["created"])
	if !idOK || id == "" || len(id) > 256 || !modelOK || model != expected.model || !createdOK {
		return false
	}
	if s.id == "" {
		s.id, s.model, s.created = id, model, created
	} else if s.id != id || s.model != model || s.created != created {
		return false
	}
	if fingerprint := body["system_fingerprint"]; fingerprint != nil {
		text, ok := fingerprint.(string)
		if !ok || len(text) > 256 {
			return false
		}
	}
	if tier := body["service_tier"]; tier != nil && tier != "default" {
		return false // priority/flex/etc can alter price; not this narrow contract
	}
	choices, array := body["choices"].([]any)
	if !array {
		return false
	}
	if usage := body["usage"]; usage != nil {
		if len(choices) != 0 || !s.finished || !s.seenRole {
			return false
		}
		u, valid := scopedChatSSEUsage(usage)
		// Nonempty native text is incompatible with an explicit zero output
		// count in this narrow contract. Never estimate a replacement.
		if !valid || uint64(u.CompletionTokens) > expected.outputCap || (u.CompletionTokens == 0 && s.seenText) {
			return false
		}
		s.usage, s.seenUsage = u, true
		return true
	}
	if s.finished || len(choices) != 1 {
		return false
	}
	choice, object := choices[0].(map[string]any)
	if !object || !scopedChatSSEFields(choice, "index", "delta", "finish_reason", "logprobs") || choice["logprobs"] != nil {
		return false
	}
	index, validIndex := scopedChatSSECount(choice["index"])
	delta, validDelta := choice["delta"].(map[string]any)
	if !validIndex || index != 0 || !validDelta || !scopedChatSSEFields(delta, "role", "content") {
		return false
	}
	if role, present := delta["role"]; present {
		if role != "assistant" || s.seenRole {
			return false
		}
		s.seenRole = true
	}
	if !s.seenRole {
		return false
	}
	if content, present := delta["content"]; present {
		text, valid := content.(string)
		if !valid {
			return false
		}
		s.seenText = s.seenText || len(text) != 0
	}
	switch choice["finish_reason"] {
	case nil:
		return true
	case "stop", "length":
		s.finished = true
		return true
	default:
		return false
	}
}

func scopedChatSSEUsage(value any) (dto.Usage, bool) {
	var u dto.Usage
	fields, ok := value.(map[string]any)
	if !ok || !scopedChatSSEFields(fields, "prompt_tokens", "completion_tokens", "total_tokens", "prompt_tokens_details", "completion_tokens_details", "usage_semantic") {
		return u, false
	}
	for _, target := range []struct {
		key   string
		value *int
	}{
		{"prompt_tokens", &u.PromptTokens}, {"completion_tokens", &u.CompletionTokens}, {"total_tokens", &u.TotalTokens},
	} {
		count, valid := scopedChatSSECount(fields[target.key])
		if !valid {
			return u, false
		}
		*target.value = count
	}
	if semantic := fields["usage_semantic"]; semantic != nil {
		if semantic != "openai" {
			return u, false
		}
		u.UsageSemantic = "openai"
	}
	for _, group := range []struct {
		key       string
		permitted map[string]*int
	}{
		{"prompt_tokens_details", map[string]*int{"cached_tokens": &u.PromptTokensDetails.CachedTokens, "audio_tokens": &u.PromptTokensDetails.AudioTokens, "text_tokens": &u.PromptTokensDetails.TextTokens}},
		{"completion_tokens_details", map[string]*int{"reasoning_tokens": &u.CompletionTokenDetails.ReasoningTokens, "audio_tokens": &u.CompletionTokenDetails.AudioTokens, "text_tokens": &u.CompletionTokenDetails.TextTokens}},
	} {
		if fields[group.key] == nil {
			continue
		}
		details, object := fields[group.key].(map[string]any)
		if !object {
			return u, false
		}
		for key, raw := range details {
			dst, allowed := group.permitted[key]
			count, valid := scopedChatSSECount(raw)
			if !allowed || !valid {
				return u, false
			}
			*dst = count
		}
	}
	return u, u.PromptTokens <= common.MaxQuota && u.CompletionTokens <= common.MaxQuota && u.TotalTokens <= common.MaxQuota && relaycommon.IsPlainNativeBufferedChatUsage(&u)
}

func scopedChatSSEFields(fields map[string]any, allowed ...string) bool {
	for key := range fields {
		found := false
		for _, name := range allowed {
			if key == name {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func scopedChatSSECount(value any) (int, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	raw := string(number)
	if raw == "" || raw[0] == '-' || strings.ContainsAny(raw, ".eE+") {
		return 0, false
	}
	n, err := strconv.ParseUint(raw, 10, 63)
	if err != nil || uint64(int(n)) != n {
		return 0, false
	}
	return int(n), true
}

// A token walk sees duplicate decoded keys, including escaped spellings and
// duplicate nested usage. A map/DTO Unmarshal alone would erase that evidence.
func decodeScopedChatSSEJSON(data []byte) (any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	nodes := 0
	value, err := walkScopedChatSSEJSON(decoder, 0, &nodes)
	if err != nil {
		return nil, false
	}
	_, err = decoder.Token()
	return value, err == io.EOF
}

func walkScopedChatSSEJSON(decoder *json.Decoder, depth int, nodes *int) (any, error) {
	(*nodes)++
	if depth > 8 || *nodes > 256 {
		return nil, errScopedChatNativeSSE
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, errScopedChatNativeSSE
	}
	switch token := token.(type) {
	case json.Delim:
		switch token {
		case '{':
			fields := make(map[string]any)
			for decoder.More() {
				keyToken, err := decoder.Token()
				key, valid := keyToken.(string)
				if err != nil || !valid || strings.ContainsRune(key, utf8.RuneError) {
					return nil, errScopedChatNativeSSE
				}
				if _, duplicate := fields[key]; duplicate {
					return nil, errScopedChatNativeSSE
				}
				value, err := walkScopedChatSSEJSON(decoder, depth+1, nodes)
				if err != nil {
					return nil, err
				}
				fields[key] = value
			}
			if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
				return nil, errScopedChatNativeSSE
			}
			return fields, nil
		case '[':
			array := []any{}
			for decoder.More() {
				value, err := walkScopedChatSSEJSON(decoder, depth+1, nodes)
				if err != nil {
					return nil, err
				}
				array = append(array, value)
			}
			if end, err := decoder.Token(); err != nil || end != json.Delim(']') {
				return nil, errScopedChatNativeSSE
			}
			return array, nil
		}
	case string:
		if !strings.ContainsRune(token, utf8.RuneError) {
			return token, nil
		}
	case bool, json.Number, nil:
		return token, nil
	}
	return nil, errScopedChatNativeSSE
}
