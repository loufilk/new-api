package common

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"testing/iotest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPacedBodyMovesTheDeadlineWithTheBytesReceived(t *testing.T) {
	start := time.Date(2026, 12, 19, 6, 10, 0, 0, time.UTC)
	var deadlines []time.Time
	paced := &pacedBody{
		body:        bytes.NewReader(make([]byte, 96<<10)),
		setDeadline: func(deadline time.Time) error { deadlines = append(deadlines, deadline); return nil },
		start:       start,
		grace:       30 * time.Second,
		bytesPerSec: 32 << 10,
	}
	paced.deadline = paced.allowedUntil()
	require.Equal(t, start.Add(30*time.Second), paced.deadline)

	chunk := make([]byte, 16<<10)
	for range 6 {
		_, err := paced.Read(chunk)
		require.NoError(t, err)
	}
	// 16 KiB buy half a second: the deadline moves on every other read.
	assert.Equal(t, []time.Time{start.Add(31 * time.Second), start.Add(32 * time.Second), start.Add(33 * time.Second)}, deadlines)

	_, err := paced.Read(chunk)
	assert.ErrorIs(t, err, io.EOF)
}

func TestPacedBodyUsesWireBytesForCompressedRequests(t *testing.T) {
	start := time.Date(2026, 12, 19, 6, 10, 0, 0, time.UTC)
	paced := &pacedBody{
		body:        bytes.NewReader(make([]byte, 64<<10)),
		start:       start,
		grace:       time.Second,
		bytesPerSec: 32 << 10,
		wireBytes:   func() int64 { return 1 << 10 },
	}

	assert.Equal(t, start.Add(time.Second+time.Second/32), paced.allowedUntil())
}

type recordingReceiveLowWaterMarkSocket struct {
	marks []int
}

func (s *recordingReceiveLowWaterMarkSocket) set(mark int) error {
	s.marks = append(s.marks, mark)
	return nil
}

func TestPacedBodyCarriesShortMarkedReads(t *testing.T) {
	body := bytes.Repeat([]byte("body"), (1<<20)/len("body"))
	tests := []struct {
		name       string
		bufferSize int
		marks      []int
	}{
		{
			name:       "32 KiB",
			bufferSize: 32 << 10,
			marks:      []int{256 << 10, 1, 256 << 10, 1, 256 << 10, 1, 192 << 10, 1},
		},
		{
			name:       "512 KiB",
			bufferSize: 512 << 10,
			marks:      []int{256 << 10, 1, 256 << 10, 1},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			wire := NewRequestBodyByteCounter(io.NopCloser(bytes.NewReader(body)))
			socket := &recordingReceiveLowWaterMarkSocket{}
			paced := &pacedBody{
				body:        wire,
				setDeadline: func(time.Time) error { return nil },
				start:       start,
				grace:       time.Hour,
				bytesPerSec: 1 << 30,
				wireBytes:   wire.BytesRead,
				deadline:    start.Add(time.Hour),
			}
			wire.enableLowWaterMark(int64(len(body)), socket, time.Second, paced.currentDeadline)
			defer wire.disableLowWaterMark()

			buffer := make([]byte, tc.bufferSize)
			var got []byte
			for {
				n, err := paced.Read(buffer)
				got = append(got, buffer[:n]...)
				if err == io.EOF {
					break
				}
				require.NoError(t, err)
			}
			assert.Equal(t, body, got)
			assert.Equal(t, tc.marks, socket.marks)
		})
	}
}

type chunkedWireReader struct {
	data  []byte
	chunk int
}

func (r *chunkedWireReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := min(len(p), r.chunk, len(r.data))
	copy(p, r.data[:n])
	r.data = r.data[n:]
	return n, nil
}

func (r *chunkedWireReader) Close() error { return nil }

type recordedLowatEvent struct {
	mark          int
	wireRemaining int64
}

type checkingLowatSocket struct {
	wire          *RequestBodyByteCounter
	contentLength int64
	events        []recordedLowatEvent
}

func (s *checkingLowatSocket) set(mark int) error {
	s.events = append(s.events, recordedLowatEvent{
		mark:          mark,
		wireRemaining: s.contentLength - s.wire.BytesRead(),
	})
	return nil
}

func pseudoRandomPayload(size int) []byte {
	rng := rand.New(rand.NewPCG(1, 2))
	buf := make([]byte, size)
	for i := 0; i < len(buf); i += 8 {
		v := rng.Uint64()
		for j := 0; j < 8 && i+j < len(buf); j++ {
			buf[i+j] = byte(v >> (8 * j))
		}
	}
	return buf
}

func TestPacedBodyLowatZstdDoesNotExceedRemainingWireBytes(t *testing.T) {
	plain := pseudoRandomPayload(320 << 10)
	var compressed bytes.Buffer
	enc, err := zstd.NewWriter(&compressed)
	require.NoError(t, err)
	_, err = enc.Write(plain)
	require.NoError(t, err)
	require.NoError(t, enc.Close())
	wireData := compressed.Bytes()
	require.Greater(t, len(wireData), pacedBodyLowWaterMarkTail+pacedBodyLowWaterMarkMin)

	wire := NewRequestBodyByteCounter(&chunkedWireReader{data: wireData, chunk: 16 << 10})
	dec, err := zstd.NewReader(wire,
		zstd.WithDecoderMaxWindow(8<<20),
		zstd.WithDecoderMaxMemory(32<<20),
		zstd.WithDecoderConcurrency(1),
	)
	require.NoError(t, err)
	defer dec.Close()

	body := http.MaxBytesReader(nil, io.NopCloser(dec), 32<<20)
	start := time.Now()
	paced := &pacedBody{
		body:        body,
		setDeadline: func(time.Time) error { return nil },
		start:       start,
		grace:       30 * time.Second,
		bytesPerSec: 32 << 10,
		wireBytes:   wire.BytesRead,
		deadline:    start.Add(30 * time.Second),
	}
	socket := &checkingLowatSocket{wire: wire, contentLength: int64(len(wireData))}
	wire.enableLowWaterMark(int64(len(wireData)), socket, pacedBodyLowWaterMarkGuard, paced.currentDeadline)
	defer wire.disableLowWaterMark()

	got, err := io.ReadAll(paced)
	require.NoError(t, err)
	assert.Equal(t, plain, got)
	require.NotEmpty(t, socket.events)

	raised := 0
	for _, ev := range socket.events {
		if ev.mark > 1 {
			raised++
			assert.LessOrEqual(t, int64(ev.mark), ev.wireRemaining)
		}
	}
	assert.Greater(t, raised, 0)
	assert.Equal(t, 1, socket.events[len(socket.events)-1].mark)
}

func TestPacedBodyLowatGzipDoesNotExceedRemainingWireBytes(t *testing.T) {
	plain := pseudoRandomPayload(320 << 10)
	var compressed bytes.Buffer
	enc := gzip.NewWriter(&compressed)
	_, err := enc.Write(plain)
	require.NoError(t, err)
	require.NoError(t, enc.Close())
	wireData := compressed.Bytes()
	require.Greater(t, len(wireData), pacedBodyLowWaterMarkTail+pacedBodyLowWaterMarkMin)

	wire := NewRequestBodyByteCounter(&chunkedWireReader{data: wireData, chunk: 16 << 10})
	dec, err := gzip.NewReader(wire)
	require.NoError(t, err)
	defer func() { _ = dec.Close() }()

	body := http.MaxBytesReader(nil, io.NopCloser(dec), 32<<20)
	start := time.Now()
	paced := &pacedBody{
		body:        body,
		setDeadline: func(time.Time) error { return nil },
		start:       start,
		grace:       30 * time.Second,
		bytesPerSec: 32 << 10,
		wireBytes:   wire.BytesRead,
		deadline:    start.Add(30 * time.Second),
	}
	socket := &checkingLowatSocket{wire: wire, contentLength: int64(len(wireData))}
	wire.enableLowWaterMark(int64(len(wireData)), socket, pacedBodyLowWaterMarkGuard, paced.currentDeadline)
	defer wire.disableLowWaterMark()

	got, err := io.ReadAll(paced)
	require.NoError(t, err)
	assert.Equal(t, plain, got)
	require.NotEmpty(t, socket.events)

	raised := 0
	for _, ev := range socket.events {
		if ev.mark > 1 {
			raised++
			assert.LessOrEqual(t, int64(ev.mark), ev.wireRemaining)
		}
	}
	assert.Greater(t, raised, 0)
	assert.Equal(t, 1, socket.events[len(socket.events)-1].mark)
}

func TestPacedBodyLowatIdentityRaisesMark(t *testing.T) {
	plain := bytes.Repeat([]byte("body"), 128<<10)
	wire := NewRequestBodyByteCounter(&chunkedWireReader{data: plain, chunk: 32 << 10})
	body := http.MaxBytesReader(nil, wire, 32<<20)
	start := time.Now()
	paced := &pacedBody{
		body:        body,
		setDeadline: func(time.Time) error { return nil },
		start:       start,
		grace:       30 * time.Second,
		bytesPerSec: 32 << 10,
		wireBytes:   wire.BytesRead,
		deadline:    start.Add(30 * time.Second),
	}
	socket := &checkingLowatSocket{wire: wire, contentLength: int64(len(plain))}
	wire.enableLowWaterMark(int64(len(plain)), socket, pacedBodyLowWaterMarkGuard, paced.currentDeadline)
	defer wire.disableLowWaterMark()

	got, err := io.ReadAll(paced)
	require.NoError(t, err)
	assert.Equal(t, plain, got)
	require.NotEmpty(t, socket.events)

	raised := 0
	for _, ev := range socket.events {
		if ev.mark > 1 {
			raised++
			assert.LessOrEqual(t, int64(ev.mark), ev.wireRemaining)
		}
	}
	assert.Greater(t, raised, 0)
	assert.Equal(t, 1, socket.events[len(socket.events)-1].mark)
}

func TestPacedBodyReportsAnExpiredDeadlineAsTooSlow(t *testing.T) {
	expired := &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}
	paced := &pacedBody{body: iotest.ErrReader(expired), setDeadline: func(time.Time) error { return nil }, bytesPerSec: 1}
	_, err := paced.Read(make([]byte, 8))
	require.ErrorIs(t, err, ErrRequestBodyTooSlow)
	assert.Equal(t, http.StatusRequestTimeout, RequestBodyErrorStatus(err))

	reset := &net.OpError{Op: "read", Net: "tcp", Err: io.ErrUnexpectedEOF}
	paced = &pacedBody{body: iotest.ErrReader(reset), setDeadline: func(time.Time) error { return nil }, bytesPerSec: 1}
	_, err = paced.Read(make([]byte, 8))
	assert.NotErrorIs(t, err, ErrRequestBodyTooSlow)
}

// A client that sends part of its body and stalls is answered 408 once the
// grace period is over; a complete body leaves no deadline on the connection.
func TestStalledUploadIsCutOff(t *testing.T) {
	previous := GetRelayAdmissionConfig()
	t.Cleanup(func() { SetRelayAdmissionConfig(previous) })
	config := previous
	config.BodyReadGrace, config.BodyReadMinBytesPerSec = 50*time.Millisecond, 1<<20
	SetRelayAdmissionConfig(config)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/upload", func(c *gin.Context) {
		storage, err := GetBodyStorage(c)
		if err != nil {
			c.String(RequestBodyErrorStatus(err), err.Error())
			return
		}
		// Past the grace period: a deadline left on the connection would
		// have ended the request by now.
		time.Sleep(4 * config.BodyReadGrace)
		if c.Request.Context().Err() != nil {
			c.String(http.StatusInternalServerError, "request ended after its body was read")
			return
		}
		c.String(http.StatusOK, "%d", storage.Size())
	})
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)

	send := func(t *testing.T, declared int, body string) *http.Response {
		t.Helper()
		conn, err := net.Dial("tcp", server.Listener.Addr().String())
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })
		_, err = fmt.Fprintf(conn, "POST /upload HTTP/1.1\r\nHost: gateway\r\nContent-Length: %d\r\n\r\n%s", declared, body)
		require.NoError(t, err)
		response, err := http.ReadResponse(bufio.NewReader(conn), nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = response.Body.Close() })
		return response
	}

	t.Run("stalled", func(t *testing.T) {
		response := send(t, 1000, "only the beginning")
		assert.Equal(t, http.StatusRequestTimeout, response.StatusCode)
		message, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		assert.Equal(t, ErrRequestBodyTooSlow.Error(), string(message))
	})

	t.Run("complete", func(t *testing.T) {
		response := send(t, 4, "body")
		assert.Equal(t, http.StatusOK, response.StatusCode)
		size, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		assert.Equal(t, "4", string(size))
	})
}
