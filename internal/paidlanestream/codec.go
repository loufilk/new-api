// Package paidlanestream is the strict wire codec for the sealed native Chat
// SSE experiment. It has no relay, database, configuration or price authority.
// Parsing bytes is not provenance; the model's private HTTP custody owns that.
package paidlanestream

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

const MaxBytes = 2 << 20
const maxLineBytes = 64 << 10

var ErrInvalid = errors.New("invalid sealed native Chat SSE evidence")

type Request struct {
	Model       string
	OutputLimit int
}

type Evidence struct {
	ResponseDigest                              [sha256.Size]byte
	PromptTokens, CompletionTokens, TotalTokens int
}

// object rejects duplicate exact keys before any typed decode. Direct JSON
// decoding is confined to this codec, including nested objects and numbers.
func object(raw []byte) (map[string]json.RawMessage, error) {
	if len(raw) == 0 || !utf8.Valid(raw) {
		return nil, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, ErrInvalid
	}
	fields := make(map[string]json.RawMessage)
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return nil, ErrInvalid
		}
		if _, duplicate := fields[key]; duplicate {
			return nil, ErrInvalid
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, ErrInvalid
		}
		fields[key] = value
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') {
		return nil, ErrInvalid
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, ErrInvalid
	}
	return fields, nil
}

// DecodeRequest binds this protocol kind to the exact committed outbound
// bytes. No tools, alias, extra pricing class or non-text message is accepted.
// A provider-specific input cost bound is a separate admission prerequisite.
func DecodeRequest(raw []byte) (Request, error) {
	var result Request
	if len(raw) == 0 || len(raw) > MaxBytes {
		return result, ErrInvalid
	}
	f, err := object(raw)
	if err != nil {
		return result, err
	}
	for name := range f {
		switch name {
		case "model", "messages", "max_tokens", "max_completion_tokens", "stream", "stream_options", "n", "temperature", "top_p":
		default:
			return result, ErrInvalid
		}
	}
	if json.Unmarshal(f["model"], &result.Model) != nil || result.Model == "" || strings.TrimSpace(result.Model) != result.Model ||
		strings.HasSuffix(result.Model, "search-preview") || string(f["stream"]) != "true" {
		return Request{}, ErrInvalid
	}
	options, err := object(f["stream_options"])
	if err != nil || len(options) != 1 || string(options["include_usage"]) != "true" {
		return Request{}, ErrInvalid
	}
	limit, modern := f["max_completion_tokens"]
	legacy, old := f["max_tokens"]
	if modern == old {
		return Request{}, ErrInvalid
	}
	if old {
		limit = legacy
	}
	n, err := strconv.ParseInt(string(limit), 10, 32)
	if err != nil || n <= 0 {
		return Request{}, ErrInvalid
	}
	result.OutputLimit = int(n)
	if n, ok := f["n"]; ok && string(n) != "1" {
		return Request{}, ErrInvalid
	}
	for _, name := range []string{"temperature", "top_p"} {
		if raw, ok := f[name]; ok {
			var value float64
			maximum := 1.0
			if name == "temperature" {
				maximum = 2
			}
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil || value < 0 || value > maximum {
				return Request{}, ErrInvalid
			}
		}
	}
	var messages []json.RawMessage
	if json.Unmarshal(f["messages"], &messages) != nil || len(messages) == 0 {
		return Request{}, ErrInvalid
	}
	for _, raw := range messages {
		message, err := object(raw)
		if err != nil || len(message) != 2 {
			return Request{}, ErrInvalid
		}
		var role string
		content := bytes.TrimSpace(message["content"])
		if json.Unmarshal(message["role"], &role) != nil || len(content) < 2 || content[0] != '"' {
			return Request{}, ErrInvalid
		}
		switch role {
		case "system", "developer", "user", "assistant":
		default:
			return Request{}, ErrInvalid
		}
	}
	return result, nil
}

type terminalState struct {
	model, id, fingerprint string
	created                int64
	identity, role         bool
	finished, measured     bool
	done                   bool
	evidence               Evidence
}

// Read requires a complete, single-choice native SSE response: one stable
// upstream identity, a stop/length finish, one exact terminal usage frame and
// [DONE], followed by EOF. It hashes the original bytes including framing;
// neither a caller-supplied digest nor a reconstructed final JSON is accepted.
// Interrupted/ambiguous streams return no counts or partial evidence.
func Read(r io.Reader, model string) (Evidence, error) {
	if r == nil || model == "" {
		return Evidence{}, ErrInvalid
	}
	h := sha256.New()
	limited := &io.LimitedReader{R: r, N: MaxBytes + 1}
	scanner := bufio.NewScanner(io.TeeReader(limited, h))
	scanner.Buffer(make([]byte, 4096), maxLineBytes)
	state := terminalState{model: model}
	var data []byte
	for scanner.Scan() {
		line := scanner.Bytes()
		if !utf8.Valid(line) {
			return Evidence{}, ErrInvalid
		}
		if len(line) == 0 {
			if len(data) != 0 {
				if err := state.frame(data); err != nil {
					return Evidence{}, err
				}
				data = data[:0]
			}
			continue
		}
		if state.done {
			return Evidence{}, ErrInvalid
		}
		if line[0] == ':' {
			continue // heartbeat only; it cannot extend the caller's deadline
		}
		value, ok := bytes.CutPrefix(line, []byte("data:"))
		if !ok {
			return Evidence{}, ErrInvalid // no retry/id/event/resumption semantics
		}
		value = bytes.TrimPrefix(value, []byte(" "))
		if len(data)+len(value)+1 > maxLineBytes {
			return Evidence{}, ErrInvalid
		}
		if len(data) != 0 {
			data = append(data, '\n')
		}
		data = append(data, value...)
	}
	if scanner.Err() != nil || limited.N <= 0 || len(data) != 0 || !state.done {
		return Evidence{}, ErrInvalid
	}
	copy(state.evidence.ResponseDigest[:], h.Sum(nil))
	return state.evidence, nil
}

func (s *terminalState) frame(raw []byte) error {
	if s.done {
		return ErrInvalid
	}
	if bytes.Equal(raw, []byte("[DONE]")) {
		if !s.finished || !s.measured {
			return ErrInvalid
		}
		s.done = true
		return nil
	}
	f, err := object(raw)
	if err != nil {
		return err
	}
	for name := range f {
		switch name {
		case "id", "created", "system_fingerprint", "object", "model", "choices", "usage":
		default:
			return ErrInvalid
		}
	}
	var id, objectName, model, fingerprint string
	created, err := strconv.ParseInt(string(f["created"]), 10, 64)
	if err != nil || created < 0 || json.Unmarshal(f["id"], &id) != nil || id == "" || len(id) > 256 || strings.TrimSpace(id) != id ||
		json.Unmarshal(f["object"], &objectName) != nil || objectName != "chat.completion.chunk" ||
		json.Unmarshal(f["model"], &model) != nil || model != s.model {
		return ErrInvalid
	}
	if value, ok := f["system_fingerprint"]; ok && !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		if json.Unmarshal(value, &fingerprint) != nil {
			return ErrInvalid
		}
	}
	if s.identity && (s.id != id || s.created != created || s.fingerprint != fingerprint) {
		return ErrInvalid
	}
	s.identity, s.id, s.created, s.fingerprint = true, id, created, fingerprint
	var choices []json.RawMessage
	if json.Unmarshal(f["choices"], &choices) != nil || bytes.Equal(bytes.TrimSpace(f["choices"]), []byte("null")) {
		return ErrInvalid
	}
	if len(choices) == 0 {
		if !s.finished || !s.role || s.measured {
			return ErrInvalid
		}
		usage, err := object(f["usage"])
		if err != nil || len(usage) != 3 {
			return ErrInvalid
		}
		var values [3]int64
		for i, name := range [...]string{"prompt_tokens", "completion_tokens", "total_tokens"} {
			v, err := strconv.ParseInt(string(usage[name]), 10, 32)
			if err != nil || v < 0 || v > math.MaxInt32 {
				return ErrInvalid
			}
			values[i] = v
		}
		if values[0] == 0 || values[0]+values[1] != values[2] {
			return ErrInvalid
		}
		s.evidence.PromptTokens, s.evidence.CompletionTokens, s.evidence.TotalTokens = int(values[0]), int(values[1]), int(values[2])
		s.measured = true
		return nil
	}
	if len(choices) != 1 || s.finished || s.measured {
		return ErrInvalid
	}
	if usage, ok := f["usage"]; ok && !bytes.Equal(bytes.TrimSpace(usage), []byte("null")) {
		return ErrInvalid
	}
	choice, err := object(choices[0])
	if err != nil || len(choice) != 3 || string(choice["index"]) != "0" {
		return ErrInvalid
	}
	delta, err := object(choice["delta"])
	if err != nil {
		return ErrInvalid
	}
	for name, value := range delta {
		switch name {
		case "role":
			var role string
			if s.role || json.Unmarshal(value, &role) != nil || role != "assistant" {
				return ErrInvalid
			}
			s.role = true
		case "content":
			value = bytes.TrimSpace(value)
			if len(value) < 2 || value[0] != '"' {
				return ErrInvalid
			}
		default:
			return ErrInvalid
		}
	}
	if !s.role {
		return ErrInvalid
	}
	if !bytes.Equal(bytes.TrimSpace(choice["finish_reason"]), []byte("null")) {
		var finish string
		if json.Unmarshal(choice["finish_reason"], &finish) != nil || finish != "stop" && finish != "length" {
			return ErrInvalid
		}
		s.finished = true
	}
	return nil
}
