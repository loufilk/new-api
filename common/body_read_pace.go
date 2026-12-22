package common

import (
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
)

// ErrRequestBodyTooSlow ends the read of a request body that arrives slower
// than the configured rate.
var ErrRequestBodyTooSlow = errors.New("request body upload is too slow")

// pacedBody reads a request body under a read deadline that moves with the
// bytes received: the body may take the grace period plus the time its bytes
// need at the minimum rate. A client that stalls or trickles is cut off, and
// what was read of its body is freed, instead of holding it for minutes.
type pacedBody struct {
	body        io.Reader
	setDeadline func(time.Time) error
	start       time.Time
	grace       time.Duration
	bytesPerSec int64
	wireBytes   func() int64
	received    int64
	deadline    time.Time
}

func (b *pacedBody) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	b.received += int64(n)
	if err != nil {
		if errors.Is(err, os.ErrDeadlineExceeded) {
			err = ErrRequestBodyTooSlow
		}
		return n, err
	}
	// Moving the deadline costs a call into the poller; a second is close
	// enough.
	if next := b.allowedUntil(); next.Sub(b.deadline) >= time.Second {
		if b.setDeadline(next) == nil {
			b.deadline = next
		}
	}
	return n, nil
}

func (b *pacedBody) allowedUntil() time.Time {
	received := b.received
	if b.wireBytes != nil {
		received = b.wireBytes()
	}
	return b.start.Add(b.grace + time.Duration(received)*time.Second/time.Duration(b.bytesPerSec))
}

// paceRequestBody returns the body of the request to read from, and a
// function to call once the read is over, whatever its outcome: the deadline
// is on the connection and would otherwise end the request while its answer
// is still on the way. Without a minimum rate, or on a connection that takes
// no read deadline, the body is returned as it is.
func paceRequestBody(c *gin.Context) (io.Reader, func()) {
	config := GetRelayAdmissionConfig()
	if config.BodyReadMinBytesPerSec <= 0 {
		return c.Request.Body, func() {}
	}
	control := http.NewResponseController(c.Writer)
	paced := &pacedBody{
		body:        c.Request.Body,
		setDeadline: control.SetReadDeadline,
		start:       time.Now(),
		grace:       config.BodyReadGrace,
		bytesPerSec: config.BodyReadMinBytesPerSec,
	}
	if counter, ok := c.Get(KeyRequestWireBytes); ok {
		if byteCounter, ok := counter.(interface{ BytesRead() int64 }); ok {
			paced.wireBytes = byteCounter.BytesRead
		}
	}
	paced.deadline = paced.allowedUntil()
	if control.SetReadDeadline(paced.deadline) != nil {
		return c.Request.Body, func() {}
	}
	return paced, func() { _ = control.SetReadDeadline(time.Time{}) }
}
