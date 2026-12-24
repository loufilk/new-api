package common

import (
	"bytes"
	"reflect"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
)

const chatEnvelopeLimit = 4 << 10

type chatReplayKey struct{}

type chatReplay struct {
	owner    *gin.Context
	storage  BodyStorage
	envelope []byte
	message  int
	// From the leaf back to Content, each step is a map key or slice index.
	path    []any
	literal string
}

// Return the surviving replay so a cache hit needs only one destination check.
func invalidateChatReplayIfNonZero(c *gin.Context, v any) *chatReplay {
	cached, ok := c.Get(chatReplayKey{})
	if !ok {
		return nil
	}
	dst := reflect.ValueOf(v)
	if dst.Kind() == reflect.Pointer && !dst.IsNil() && !dst.Elem().IsZero() {
		c.Delete(chatReplayKey{})
		return nil
	}
	return cached.(*chatReplay)
}

func decodeNativeBody(c *gin.Context, storage BodyStorage, data []byte, v any, replay *chatReplay) error {
	req, ok := v.(*dto.GeneralOpenAIRequest)
	if !ok || req == nil || len(data) < 128<<10 || len(data) > 16<<20 {
		return decodeSingleJSONBytes(data, v)
	}
	if replay != nil && replay.owner == c && replay.storage == storage {
		if err := decodeSingleJSONBytes(replay.envelope, req); err != nil {
			return err
		}
		msg := &req.Messages[replay.message]
		msg.Content = replay.restore(msg.Content, len(replay.path))
		return nil
	}
	if !reflect.ValueOf(req).Elem().IsZero() {
		return decodeSingleJSONBytes(data, v)
	}
	if err := decodeSingleJSONBytes(data, req); err != nil {
		return err
	}
	for i := range req.Messages {
		literal, path := dominantContent(req.Messages[i].Content)
		if literal == "" {
			continue
		}
		if envelope := chatEnvelope(data); envelope != nil {
			c.Set(chatReplayKey{}, &chatReplay{owner: c, storage: storage, envelope: envelope, message: i, path: path, literal: literal})
		}
		break
	}
	return nil
}

func dominantContent(value any) (string, []any) {
	switch v := value.(type) {
	case string:
		// Invalid UTF-8 can expand to three bytes per input byte.
		if len(v) >= 3*chatEnvelopeLimit {
			return v, nil
		}
	case []any:
		for i, child := range v {
			if s, path := dominantContent(child); s != "" {
				return s, append(path, i)
			}
		}
	case map[string]any:
		for k, child := range v {
			if s, path := dominantContent(child); s != "" {
				return s, append(path, k)
			}
		}
	}
	return "", nil
}

func (r *chatReplay) restore(value any, depth int) any {
	if depth == 0 {
		return r.literal
	}
	switch step := r.path[depth-1].(type) {
	case string:
		m := value.(map[string]any)
		m[step] = r.restore(m[step], depth-1)
	case int:
		a := value.([]any)
		a[step] = r.restore(a[step], depth-1)
	}
	return value
}

// On valid JSON, if all but one string fits in the envelope, the large
// decoded Content string can only come from that literal. Keep both quotes
// so decoding the envelope reconstructs the same container types and keys.
func chatEnvelope(data []byte) []byte {
	for pos := 0; pos < chatEnvelopeLimit; {
		quote := bytes.IndexByte(data[pos:chatEnvelopeLimit], '"')
		if quote < 0 {
			break
		}
		start := pos + quote + 1
		pos = start
		for {
			next := bytes.IndexByte(data[pos:], '"')
			if next < 0 {
				return nil
			}
			end := pos + next
			pos = end + 1
			slash := end
			for slash > start && data[slash-1] == '\\' {
				slash--
			}
			if (end-slash)%2 != 0 {
				continue
			}
			size := start + len(data) - end
			if size < chatEnvelopeLimit {
				envelope := make([]byte, size)
				copy(envelope, data[:start])
				copy(envelope[start:], data[end:])
				return envelope
			}
			break
		}
	}
	return nil
}
