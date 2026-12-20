package common

import (
	"io"
	"sync/atomic"
	"time"
)

// KeyRequestWireBytes stores the byte counter for the encoded request body.
const KeyRequestWireBytes = "key_request_wire_bytes"

type requestBodyLowWaterMark struct {
	contentLength int64
	state         *pacedBodyLowWaterMarkState
	deadline      func() time.Time
	// A short marked read carries its unconsumed wire-byte difference into following reads,
	// skipping socket changes. If the estimate is wrong, those reads remain ordinary and cannot stall.
	carry int64
}

func (m *requestBodyLowWaterMark) markForRead(wireRead int64) int {
	if m.carry > 0 {
		return 0
	}
	remaining := m.contentLength - wireRead - pacedBodyLowWaterMarkTail
	if remaining < pacedBodyLowWaterMarkMin {
		return 0
	}
	return int(min(int64(pacedBodyLowWaterMarkMax), remaining))
}

// RequestBodyByteCounter counts bytes consumed from the client connection.
type RequestBodyByteCounter struct {
	io.ReadCloser
	read         atomic.Int64
	lowWaterMark *requestBodyLowWaterMark
}

// NewRequestBodyByteCounter wraps a request body before any decompression.
func NewRequestBodyByteCounter(body io.ReadCloser) *RequestBodyByteCounter {
	return &RequestBodyByteCounter{ReadCloser: body}
}

func (c *RequestBodyByteCounter) enableLowWaterMark(contentLength int64, socket receiveLowWaterMarkSocket, guard time.Duration, deadline func() time.Time) {
	c.lowWaterMark = &requestBodyLowWaterMark{
		contentLength: contentLength,
		state:         &pacedBodyLowWaterMarkState{socket: socket, guard: guard},
		deadline:      deadline,
	}
}

func (c *RequestBodyByteCounter) disableLowWaterMark() {
	if c.lowWaterMark != nil {
		c.lowWaterMark.state.restore()
		c.lowWaterMark = nil
	}
}

func (c *RequestBodyByteCounter) Read(p []byte) (int, error) {
	lwm := c.lowWaterMark
	carriedBefore := int64(0)
	raisedMark := 0
	if lwm != nil {
		carriedBefore = lwm.carry
		if carriedBefore == 0 {
			if mark := lwm.markForRead(c.read.Load()); mark > 0 && lwm.state.raise(mark, lwm.deadline()) {
				raisedMark = mark
				defer lwm.state.restore()
			}
		}
	}
	n, err := c.ReadCloser.Read(p)
	c.read.Add(int64(n))
	if lwm != nil && (carriedBefore > 0 || raisedMark > 0) {
		wireRead := max(int64(n), int64(0))
		if carriedBefore > 0 {
			lwm.carry = max(carriedBefore-wireRead, int64(0))
		} else {
			lwm.carry = max(int64(raisedMark)-wireRead, int64(0))
		}
	}
	return n, err
}

// BytesRead returns the number of encoded bytes consumed from the connection.
func (c *RequestBodyByteCounter) BytesRead() int64 {
	return c.read.Load()
}
