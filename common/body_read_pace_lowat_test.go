//go:build linux

package common

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type pacedBodyLoopbackResult struct {
	data       []byte
	marks      []int
	setMarks   []int
	finalMark  int
	firstBytes int
	firstErr   error
	initial    time.Time
	moved      time.Time
	secondErr  error
	err        error
}

type observingReceiveLowWaterMarkSocket struct {
	inner    receiveLowWaterMarkSocket
	onRaise  func(int)
	mu       sync.Mutex
	setMarks []int
}

func (s *observingReceiveLowWaterMarkSocket) set(mark int) error {
	err := s.inner.set(mark)
	s.mu.Lock()
	s.setMarks = append(s.setMarks, mark)
	s.mu.Unlock()
	if err == nil && mark > 1 && s.onRaise != nil {
		s.onRaise(mark)
	}
	return err
}

func (s *observingReceiveLowWaterMarkSocket) snapshot() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int(nil), s.setMarks...)
}

func newPacedBodyLoopbackServer(t *testing.T, handler gin.HandlerFunc) *httptest.Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/upload", handler)
	server := httptest.NewUnstartedServer(engine)
	server.Config.ConnContext = ConnContext
	server.Start()
	t.Cleanup(server.Close)
	return server
}

func openPacedBodyRequest(t *testing.T, server *httptest.Server, length int64) *net.TCPConn {
	t.Helper()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	require.NoError(t, err)
	tcpConn, ok := conn.(*net.TCPConn)
	require.True(t, ok)
	t.Cleanup(func() { _ = tcpConn.Close() })
	_, err = fmt.Fprintf(tcpConn, "POST /upload HTTP/1.1\r\nHost: gateway\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", length)
	require.NoError(t, err)
	return tcpConn
}

func readPacedBodyResponse(t *testing.T, conn *net.TCPConn) {
	t.Helper()
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	defer response.Body.Close()
	assert.Equal(t, http.StatusOK, response.StatusCode)
	_, err = io.Copy(io.Discard, response.Body)
	require.NoError(t, err)
}

func receiveLowWaterMark(conn net.Conn) (int, error) {
	tcpConn, ok := conn.(*net.TCPConn)
	if !ok {
		return 0, fmt.Errorf("connection is %T, want *net.TCPConn", conn)
	}
	raw, err := tcpConn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var mark int
	err = raw.Control(func(fd uintptr) {
		mark, err = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVLOWAT)
	})
	return mark, err
}

func installPacedBody(c *gin.Context) (*pacedBody, *RequestBodyByteCounter, func(), error) {
	wire := NewRequestBodyByteCounter(c.Request.Body)
	c.Request.Body = wire
	c.Set(KeyRequestWireBytes, wire)
	reader, readOver := paceRequestBody(c)
	paced, ok := reader.(*pacedBody)
	if !ok {
		readOver()
		return nil, wire, nil, fmt.Errorf("paceRequestBody returned %T", reader)
	}
	return paced, wire, readOver, nil
}

func writePacedBody(t *testing.T, conn *net.TCPConn, body []byte, chunk int) {
	t.Helper()
	for len(body) > 0 {
		n := min(chunk, len(body))
		written, err := conn.Write(body[:n])
		require.NoError(t, err)
		require.Equal(t, n, written)
		body = body[n:]
	}
}

func TestPacedBodyRaisesLowWaterMarkOnlyDuringReads(t *testing.T) {
	previous := GetRelayAdmissionConfig()
	t.Cleanup(func() { SetRelayAdmissionConfig(previous) })
	config := previous
	config.BodyReadGrace = 10 * time.Second
	config.BodyReadMinBytesPerSec = 1 << 30
	SetRelayAdmissionConfig(config)

	body := bytes.Repeat([]byte("body"), 128<<10)
	results := make(chan pacedBodyLoopbackResult, 1)
	server := newPacedBodyLoopbackServer(t, func(c *gin.Context) {
		paced, wireBody, readOver, err := installPacedBody(c)
		if err != nil {
			results <- pacedBodyLoopbackResult{err: err}
			c.Status(http.StatusInternalServerError)
			return
		}
		defer func() { _ = wireBody.Close() }()
		observer := &observingReceiveLowWaterMarkSocket{inner: wireBody.lowWaterMark.state.socket}
		wireBody.lowWaterMark.state.socket = observer

		result := pacedBodyLoopbackResult{}
		buffer := make([]byte, 256<<10)
		for {
			n, readErr := paced.Read(buffer)
			result.data = append(result.data, buffer[:n]...)
			mark, markErr := receiveLowWaterMark(requestConnMust(c))
			if markErr != nil {
				result.err = markErr
				break
			}
			result.marks = append(result.marks, mark)
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				result.err = readErr
				break
			}
		}
		readOver()
		result.setMarks = observer.snapshot()
		result.finalMark, err = receiveLowWaterMark(requestConnMust(c))
		if result.err == nil {
			result.err = err
		}
		results <- result
		c.Status(http.StatusOK)
	})

	conn := openPacedBodyRequest(t, server, int64(len(body)))
	writePacedBody(t, conn, body, 32<<10)
	readPacedBodyResponse(t, conn)
	result := <-results
	require.NoError(t, result.err)
	assert.Equal(t, body, result.data)
	require.NotEmpty(t, result.setMarks)
	assert.Greater(t, result.setMarks[0], 1)
	assert.Equal(t, 1, result.setMarks[len(result.setMarks)-1])
	assert.NotEmpty(t, result.marks)
	for _, mark := range result.marks {
		assert.Equal(t, 1, mark)
	}
	assert.Equal(t, 1, result.finalMark)
}

func requestConnMust(c *gin.Context) net.Conn {
	conn, ok := requestConn(c.Request.Context())
	if !ok {
		panic("request connection missing")
	}
	return conn
}

func TestPacedBodyLowWaterMarkGuardRefreshesDeadlineThenCutsOff(t *testing.T) {
	previous := GetRelayAdmissionConfig()
	t.Cleanup(func() { SetRelayAdmissionConfig(previous) })
	config := previous
	config.BodyReadGrace = 400 * time.Millisecond
	config.BodyReadMinBytesPerSec = 32 << 10
	SetRelayAdmissionConfig(config)

	payload := bytes.Repeat([]byte("x"), 32<<10)
	raised := make(chan int, 1)
	results := make(chan pacedBodyLoopbackResult, 1)
	server := newPacedBodyLoopbackServer(t, func(c *gin.Context) {
		paced, wireBody, readOver, err := installPacedBody(c)
		if err != nil {
			results <- pacedBodyLoopbackResult{err: err}
			c.Status(http.StatusInternalServerError)
			return
		}
		defer func() { _ = wireBody.Close() }()
		wireBody.lowWaterMark.state.guard = 200 * time.Millisecond
		observer := &observingReceiveLowWaterMarkSocket{
			inner: wireBody.lowWaterMark.state.socket,
			onRaise: func(mark int) {
				select {
				case raised <- mark:
				default:
				}
			},
		}
		wireBody.lowWaterMark.state.socket = observer
		initialDeadline := paced.deadline

		buffer := make([]byte, 64<<10)
		firstBytes, firstErr := paced.Read(buffer)
		firstData := append([]byte(nil), buffer[:firstBytes]...)
		moved := paced.deadline
		_, secondErr := paced.Read(buffer)
		readOver()
		results <- pacedBodyLoopbackResult{
			data:       firstData,
			setMarks:   observer.snapshot(),
			firstBytes: firstBytes,
			firstErr:   firstErr,
			initial:    initialDeadline,
			moved:      moved,
			secondErr:  secondErr,
		}
		c.Status(http.StatusOK)
	})

	conn := openPacedBodyRequest(t, server, 128<<10)
	raisedMark := <-raised
	assert.Equal(t, pacedBodyLowWaterMarkMin, raisedMark)
	_, err := conn.Write(payload)
	require.NoError(t, err)
	readPacedBodyResponse(t, conn)
	result := <-results
	require.NoError(t, result.firstErr)
	assert.Equal(t, len(payload), result.firstBytes)
	assert.Equal(t, payload, result.data)
	assert.Equal(t, []int{pacedBodyLowWaterMarkMin, 1}, result.setMarks)
	assert.Equal(t, time.Second, result.moved.Sub(result.initial))
	assert.ErrorIs(t, result.secondErr, ErrRequestBodyTooSlow)
}

func TestPacedBodyLeavesTailBelowMarkToReadAndFinish(t *testing.T) {
	previous := GetRelayAdmissionConfig()
	t.Cleanup(func() { SetRelayAdmissionConfig(previous) })
	config := previous
	config.BodyReadGrace = 10 * time.Second
	config.BodyReadMinBytesPerSec = 1 << 30
	SetRelayAdmissionConfig(config)

	firstRead := make(chan struct{}, 1)
	results := make(chan pacedBodyLoopbackResult, 1)
	first := bytes.Repeat([]byte("a"), 256<<10)
	tail := bytes.Repeat([]byte("z"), 64<<10+1)
	body := append(append([]byte(nil), first...), tail...)
	server := newPacedBodyLoopbackServer(t, func(c *gin.Context) {
		paced, wireBody, readOver, err := installPacedBody(c)
		if err != nil {
			results <- pacedBodyLoopbackResult{err: err}
			c.Status(http.StatusInternalServerError)
			return
		}
		defer func() { _ = wireBody.Close() }()
		observer := &observingReceiveLowWaterMarkSocket{inner: wireBody.lowWaterMark.state.socket}
		wireBody.lowWaterMark.state.socket = observer

		result := pacedBodyLoopbackResult{}
		buffer := make([]byte, 256<<10)
		n, readErr := paced.Read(buffer)
		result.data = append(result.data, buffer[:n]...)
		firstRead <- struct{}{}
		if readErr == nil {
			for {
				n, tailErr := paced.Read(buffer)
				result.data = append(result.data, buffer[:n]...)
				mark, markErr := receiveLowWaterMark(requestConnMust(c))
				if markErr != nil {
					result.err = markErr
					break
				}
				result.marks = append(result.marks, mark)
				if tailErr == io.EOF {
					break
				}
				if tailErr != nil {
					result.err = tailErr
					break
				}
			}
		} else if readErr != io.EOF {
			result.err = readErr
		}
		readOver()
		result.setMarks = observer.snapshot()
		result.finalMark, _ = receiveLowWaterMark(requestConnMust(c))
		results <- result
		c.Status(http.StatusOK)
	})

	conn := openPacedBodyRequest(t, server, int64(len(body)))
	writePacedBody(t, conn, first, 32<<10)
	<-firstRead
	_, err := conn.Write(tail)
	require.NoError(t, err)
	readPacedBodyResponse(t, conn)
	result := <-results
	require.NoError(t, result.err)
	assert.Equal(t, body, result.data)
	require.NotEmpty(t, result.setMarks)
	assert.Equal(t, 1, result.setMarks[len(result.setMarks)-1])
	for _, mark := range result.marks {
		assert.Equal(t, 1, mark)
	}
	assert.Equal(t, 1, result.finalMark)
}
