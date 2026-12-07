package service

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"hash"
	"io"
	"mime"
	"net/http"
	"strconv"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
)

const fundedLaneMaxStreamEvidenceBytes = 16 << 20

// This reader is installed immediately on the same owned HTTP attempt's
// response. It observes bytes before the normal decoder/converter/fallback and
// retains only a digest and aggregate terminal usage. It never receives a
// caller-supplied usage object. Partial streams cannot produce a valid proof.
type fundedLaneCapture struct {
	body         io.ReadCloser
	mu           sync.Mutex
	quote        paidlanequote.Quote
	stream       bool
	valid        bool
	eof          bool
	done         bool
	closed       bool
	finish       bool
	usageSeen    bool
	identity     string
	hash         hash.Hash
	bytesRead    int
	pending      []byte
	event        []byte
	prompt       int
	completion   int
	total        int
	responseHash [sha256.Size]byte
}

func newFundedLaneCapture(response *http.Response, quote paidlanequote.Quote, stream bool) *fundedLaneCapture {
	c := &fundedLaneCapture{body: response.Body, quote: quote, stream: stream, hash: sha256.New()}
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	c.valid = err == nil && response.StatusCode == http.StatusOK &&
		((stream && mediaType == "text/event-stream") || (!stream && mediaType == "application/json"))
	return c
}

func (c *fundedLaneCapture) Read(p []byte) (int, error) {
	n, err := c.body.Read(p)
	c.mu.Lock()
	defer c.mu.Unlock()
	if n > 0 && c.valid {
		limit := maxPaidLaneTerminalResponseBytes
		if c.stream {
			limit = fundedLaneMaxStreamEvidenceBytes
		}
		if n > limit-c.bytesRead {
			c.invalidate()
		} else {
			c.bytesRead += n
			if !c.stream {
				_, _ = c.hash.Write(p[:n])
			}
			c.pending = append(c.pending, p[:n]...)
			if c.stream {
				c.consumeLines()
			}
		}
	}
	if err == io.EOF {
		c.eof = true
		if c.valid && !c.stream {
			c.prompt, c.completion, c.total, err = parsePaidLaneNativeTerminal(c.pending, c.quote.Model)
			if err != nil {
				c.invalidate()
			} else {
				c.done, c.usageSeen = true, true
				copy(c.responseHash[:], c.hash.Sum(nil))
				clear(c.pending)
				c.pending = nil
			}
			err = io.EOF // Parsing evidence never changes the consumer's wire error.
		} else if c.valid && (!c.done || len(bytes.TrimSpace(c.pending)) != 0 || len(c.event) != 0) {
			c.invalidate()
		}
	} else if err != nil && !c.done {
		c.invalidate()
	}
	return n, err
}

func (c *fundedLaneCapture) Close() error {
	err := c.body.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if !c.done || (!c.stream && !c.eof) || len(bytes.TrimSpace(c.pending)) != 0 || len(c.event) != 0 {
		c.invalidate()
	}
	return err
}

func (c *fundedLaneCapture) invalidate() {
	c.valid = false
	clear(c.pending)
	clear(c.event)
	c.pending, c.event = nil, nil
}

func (c *fundedLaneCapture) consumeLines() {
	for c.valid {
		at := bytes.IndexByte(c.pending, '\n')
		if at < 0 {
			if len(c.pending) > maxPaidLaneTerminalResponseBytes {
				c.invalidate()
			}
			return
		}
		line := bytes.TrimSuffix(c.pending[:at], []byte{'\r'})
		if !c.done {
			_, _ = c.hash.Write(c.pending[:at+1])
		}
		if len(line) == 0 {
			if len(c.event) > 0 {
				c.consumeEvent(c.event)
				clear(c.event)
				c.event = nil
			}
		} else if line[0] != ':' {
			if c.done || !bytes.HasPrefix(line, []byte("data:")) || len(c.event) != 0 {
				c.invalidate()
				return
			}
			data := bytes.TrimPrefix(line[5:], []byte{' '})
			c.event = bytes.Clone(data)
		}
		if !c.valid {
			return
		}
		c.pending = c.pending[at+1:]
	}
}

func (c *fundedLaneCapture) consumeEvent(event []byte) {
	if bytes.Equal(event, []byte("[DONE]")) {
		if c.done || !c.finish || !c.usageSeen {
			c.invalidate()
			return
		}
		c.done = true
		copy(c.responseHash[:], c.hash.Sum(nil))
		return
	}
	if c.done || c.usageSeen {
		c.invalidate()
		return
	}
	fields, err := paidLaneJSONFields(event)
	if err != nil {
		c.invalidate()
		return
	}
	for name := range fields {
		switch name {
		case "id", "object", "created", "model", "system_fingerprint", "choices", "usage":
		default:
			c.invalidate()
			return
		}
	}
	var id, object, modelName string
	if common.Unmarshal(fields["id"], &id) != nil || id == "" || len(id) > 256 ||
		common.Unmarshal(fields["object"], &object) != nil || object != "chat.completion.chunk" ||
		common.Unmarshal(fields["model"], &modelName) != nil || modelName != c.quote.Model ||
		(c.identity != "" && id != c.identity) {
		c.invalidate()
		return
	}
	c.identity = id
	var choices []common.RawMessage
	choiceWire := bytes.TrimSpace(fields["choices"])
	if len(choiceWire) == 0 || choiceWire[0] != '[' || common.Unmarshal(choiceWire, &choices) != nil {
		c.invalidate()
		return
	}
	usage := bytes.TrimSpace(fields["usage"])
	if len(usage) != 0 && !bytes.Equal(usage, []byte("null")) {
		if !c.finish || len(choices) != 0 {
			c.invalidate()
			return
		}
		c.prompt, c.completion, c.total, err = parseFundedLaneNativeCounts(usage)
		if err != nil {
			c.invalidate()
			return
		}
		c.usageSeen = true
		return
	}
	if c.finish || len(choices) != 1 {
		c.invalidate()
		return
	}
	choice, err := paidLaneJSONFields(choices[0])
	if err != nil || len(choice) != 3 || string(choice["index"]) != "0" {
		c.invalidate()
		return
	}
	delta, err := paidLaneJSONFields(choice["delta"])
	if err != nil {
		c.invalidate()
		return
	}
	for key, value := range delta {
		var text string
		if (key != "role" && key != "content") || common.Unmarshal(value, &text) != nil ||
			(key == "role" && text != "assistant") {
			c.invalidate()
			return
		}
	}
	if reason := bytes.TrimSpace(choice["finish_reason"]); len(reason) == 0 {
		c.invalidate()
	} else if !bytes.Equal(reason, []byte("null")) {
		var finish string
		if common.Unmarshal(reason, &finish) != nil || (finish != "stop" && finish != "length") {
			c.invalidate()
			return
		}
		c.finish = true
	}
}

func parseFundedLaneNativeCounts(raw []byte) (int, int, int, error) {
	fields, err := paidLaneJSONFields(raw)
	if err != nil || len(fields) != 3 {
		return 0, 0, 0, errPaidLaneAdapter
	}
	var counts [3]int64
	for i, key := range [...]string{"prompt_tokens", "completion_tokens", "total_tokens"} {
		value, err := strconv.ParseInt(string(fields[key]), 10, 32)
		if err != nil || value < 0 {
			return 0, 0, 0, errPaidLaneAdapter
		}
		counts[i] = value
	}
	if counts[0] < 1 || counts[0]+counts[1] != counts[2] {
		return 0, 0, 0, errPaidLaneAdapter
	}
	return int(counts[0]), int(counts[1]), int(counts[2]), nil
}

func (c *fundedLaneCapture) proof() (model.PaidLaneV1TerminalUsageProof, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.valid || !c.done || !c.usageSeen || (!c.stream && !c.eof) ||
		len(bytes.TrimSpace(c.pending)) != 0 || len(c.event) != 0 || c.responseHash == [sha256.Size]byte{} {
		return model.PaidLaneV1TerminalUsageProof{}, errors.New("funded lane native terminal usage is incomplete")
	}
	return model.PaidLaneV1TerminalUsageProof{OutboundDigest: c.quote.OutboundDigest,
		TerminalResponseDigest: c.responseHash, PromptTokens: c.prompt, CompletionTokens: c.completion,
		TotalTokens: c.total, NativeStream: c.stream}, nil
}

// Avoid retaining arbitrary native content in errors or traces.
func (c *fundedLaneCapture) String() string { return "funded lane native response observer" }

var _ io.ReadCloser = (*fundedLaneCapture)(nil)
