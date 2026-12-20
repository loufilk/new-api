package common

import (
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// ErrRequestBodyTooSlow ends the read of a request body that arrives slower
// than the configured rate.
var ErrRequestBodyTooSlow = errors.New("request body upload is too slow")

const (
	pacedBodyLowWaterMarkMax   = 256 << 10       // Maximum receive mark used for one body read.
	pacedBodyLowWaterMarkTail  = 64 << 10        // Keep the net/http buffered tail below the mark.
	pacedBodyLowWaterMarkMin   = 64 << 10        // Skip marks below this size.
	pacedBodyLowWaterMarkGuard = 2 * time.Second // Release the mark before the read deadline.
)

type receiveLowWaterMarkSocket interface {
	set(int) error
}

// pacedBodyLowWaterMarkState keeps a temporary receive mark for one body.
// The mark is on the socket only inside a Read. The timer restores it one
// guard interval before the armed deadline, so every arrived byte is seen
// before that deadline can fire and the 408 rule is unchanged. Restoring is
// always safe, and expiresAt keeps a late callback from undoing a newer raise.
type pacedBodyLowWaterMarkState struct {
	mu        sync.Mutex
	socket    receiveLowWaterMarkSocket
	timer     *time.Timer
	guard     time.Duration
	raised    bool
	failed    bool
	expiresAt time.Time
}

func (s *pacedBodyLowWaterMarkState) raise(mark int, deadline time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed || s.raised || deadline.Sub(time.Now()) <= s.guard {
		return false
	}
	if err := s.socket.set(mark); err != nil {
		s.failed = true
		return false
	}
	s.raised = true
	releaseAt := deadline.Add(-s.guard)
	delay := time.Until(releaseAt)
	s.expiresAt = releaseAt
	if s.timer == nil {
		s.timer = time.AfterFunc(delay, s.releaseFromTimer)
	} else {
		s.timer.Reset(delay)
	}
	return true
}

func (s *pacedBodyLowWaterMarkState) releaseFromTimer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.raised || time.Now().Before(s.expiresAt) {
		return
	}
	_ = s.socket.set(1)
	s.raised = false
	s.expiresAt = time.Time{}
}

func (s *pacedBodyLowWaterMarkState) restore() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
	if !s.raised {
		return
	}
	_ = s.socket.set(1)
	s.raised = false
	s.expiresAt = time.Time{}
}

// pacedBody reads a request body under a read deadline that moves with the
// bytes received: the body may take the grace period plus the time its bytes
// need at the minimum rate. A client that stalls or trickles is cut off, and
// what was read of its body is freed, instead of holding it for minutes.
type pacedBody struct {
	body          io.Reader
	setDeadline   func(time.Time) error
	start         time.Time
	grace         time.Duration
	bytesPerSec   int64
	wireBytes     func() int64
	received      int64
	deadline      time.Time
	contentLength int64
	lowWaterMark  *pacedBodyLowWaterMarkState
	// A short marked read carries its unconsumed wire-byte difference into following reads,
	// skipping socket changes. If the estimate is wrong, those reads remain ordinary and cannot stall.
	lowWaterMarkCarry int64
}

func (b *pacedBody) Read(p []byte) (int, error) {
	carriedBefore := int64(0)
	raisedMark := 0
	wireBefore := int64(0)
	if b.lowWaterMark != nil {
		carriedBefore = b.lowWaterMarkCarry
		if carriedBefore > 0 {
			wireBefore = b.wireBytes()
		} else if mark := b.lowWaterMarkForRead(); mark > 0 && b.lowWaterMark.raise(mark, b.deadline) {
			raisedMark = mark
			wireBefore = b.wireBytes()
			defer b.lowWaterMark.restore()
		}
	}
	n, err := b.body.Read(p)
	b.received += int64(n)
	if carriedBefore > 0 || raisedMark > 0 {
		wireRead := b.wireBytes() - wireBefore
		if wireRead < 0 {
			wireRead = 0
		}
		if carriedBefore > 0 {
			b.lowWaterMarkCarry = max(carriedBefore-wireRead, int64(0))
		} else {
			b.lowWaterMarkCarry = max(int64(raisedMark)-wireRead, int64(0))
		}
	}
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

func (b *pacedBody) lowWaterMarkForRead() int {
	if b.lowWaterMarkCarry > 0 {
		return 0
	}
	remaining := b.contentLength - b.wireBytes() - pacedBodyLowWaterMarkTail
	if remaining < pacedBodyLowWaterMarkMin {
		return 0
	}
	return int(min(int64(pacedBodyLowWaterMarkMax), remaining))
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
	if paced.wireBytes != nil && c.Request.ProtoMajor == 1 && c.Request.ContentLength >= pacedBodyLowWaterMarkTail+pacedBodyLowWaterMarkMin {
		if conn, ok := requestConn(c.Request.Context()); ok {
			if socket, ok := newReceiveLowWaterMarkSocket(conn); ok {
				paced.contentLength = c.Request.ContentLength
				paced.lowWaterMark = &pacedBodyLowWaterMarkState{socket: socket, guard: pacedBodyLowWaterMarkGuard}
			}
		}
	}
	return paced, func() { _ = control.SetReadDeadline(time.Time{}) }
}
