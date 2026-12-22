package common

import (
	"io"
	"sync/atomic"
)

// KeyRequestWireBytes stores the byte counter for the encoded request body.
const KeyRequestWireBytes = "key_request_wire_bytes"

// RequestBodyByteCounter counts bytes consumed from the client connection.
type RequestBodyByteCounter struct {
	io.ReadCloser
	read atomic.Int64
}

// NewRequestBodyByteCounter wraps a request body before any decompression.
func NewRequestBodyByteCounter(body io.ReadCloser) *RequestBodyByteCounter {
	return &RequestBodyByteCounter{ReadCloser: body}
}

func (c *RequestBodyByteCounter) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	c.read.Add(int64(n))
	return n, err
}

// BytesRead returns the number of encoded bytes consumed from the connection.
func (c *RequestBodyByteCounter) BytesRead() int64 {
	return c.read.Load()
}
