package helper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/pkg/privacy"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// streamKeepAliveWriter 在业务写入前保活，写入开始时等待心跳退出。
type streamKeepAliveWriter struct {
	gin.ResponseWriter
	mutex       sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
	pingContext *gin.Context
}

func (writer *streamKeepAliveWriter) stop() {
	writer.cancel()
	<-writer.done
}

func (writer *streamKeepAliveWriter) Unwrap() http.ResponseWriter {
	return writer.ResponseWriter
}

func (writer *streamKeepAliveWriter) Write(data []byte) (int, error) {
	writer.stop()
	return writer.ResponseWriter.Write(data)
}

func (writer *streamKeepAliveWriter) WriteString(data string) (int, error) {
	writer.stop()
	return writer.ResponseWriter.WriteString(data)
}

func (writer *streamKeepAliveWriter) WriteHeader(status int) {
	writer.stop()
	writer.ResponseWriter.WriteHeader(status)
}

func (writer *streamKeepAliveWriter) WriteHeaderNow() {
	writer.stop()
	writer.ResponseWriter.WriteHeaderNow()
}

func (writer *streamKeepAliveWriter) Flush() {
	writer.stop()
	writer.ResponseWriter.Flush()
}

func (writer *streamKeepAliveWriter) FlushError() error {
	writer.stop()
	// Use the existing flush path with the original writer, so wrapping Gin
	// for keepalive does not hide downstream delivery errors.
	return FlushWriter(writer.pingContext)
}

func (writer *streamKeepAliveWriter) Status() int {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	return writer.ResponseWriter.Status()
}

func (writer *streamKeepAliveWriter) Size() int {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	return writer.ResponseWriter.Size()
}

func (writer *streamKeepAliveWriter) Written() bool {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	return writer.ResponseWriter.Written()
}

func (writer *streamKeepAliveWriter) ping() error {
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	return PingData(writer.pingContext)
}

// StartStreamKeepAlive 按 interval 发送心跳，覆盖请求准备和重试；业务写入开始后交给流处理器。
// 内层请求复用外层的保活，内层清理不会提前结束它。
func StartStreamKeepAlive(c *gin.Context, interval time.Duration) func() {
	if previous := keepAliveWriter(c); previous != nil {
		select {
		case <-previous.done:
			if c.Writer == gin.ResponseWriter(previous) {
				c.Writer = previous.ResponseWriter
			}
		default:
			return func() {}
		}
	}
	if requestContextDone(c) {
		return func() {}
	}
	if interval <= 0 {
		interval = DefaultPingInterval
	}
	SetEventStreamHeaders(c)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 120*time.Minute)
	pingContext := c.Copy()
	// 心跳使用原 writer，业务写入才会触发交接。
	pingContext.Writer = c.Writer
	writer := &streamKeepAliveWriter{ResponseWriter: c.Writer, cancel: cancel, done: make(chan struct{}), pingContext: pingContext}
	c.Writer = writer
	go writer.keepAlive(ctx, interval)
	return writer.stop
}

// keepAliveWriter 返回 c.Writer 链上的请求保活，包括被其他 writer（如请求插件的回复检查）包裹的情况。
func keepAliveWriter(c *gin.Context) *streamKeepAliveWriter {
	var writer http.ResponseWriter = c.Writer
	for writer != nil {
		if keepAlive, ok := writer.(*streamKeepAliveWriter); ok {
			return keepAlive
		}
		unwrapper, ok := writer.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return nil
		}
		writer = unwrapper.Unwrap()
	}
	return nil
}

func (writer *streamKeepAliveWriter) keepAlive(ctx context.Context, interval time.Duration) {
	defer close(writer.done)
	defer writer.cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.LogDebug(writer.pingContext, "SSE ping goroutine panic recovered: %v", recovered)
		}
	}()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil || writer.ping() != nil {
				return
			}
		}
	}
}

func FlushWriter(c *gin.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("flush panic recovered: %v", r)
		}
	}()

	if c == nil || c.Writer == nil {
		return nil
	}

	if requestContextDone(c) {
		return fmt.Errorf("request context done: %w", c.Request.Context().Err())
	}
	// Preserve Gin's Flush header/commit bookkeeping while observing the
	// underlying FlushError. A header-only flush has started the response too.
	c.Writer.WriteHeaderNow()

	if flusher, ok := c.Writer.(interface{ FlushError() error }); ok {
		return flusher.FlushError()
	}
	// Gin's Flush discards FlushError from the underlying socket. Unwrap Gin
	// once so buffered delivery failures remain observable to stream owners.
	writer := http.ResponseWriter(c.Writer)
	if unwrapper, ok := c.Writer.(interface{ Unwrap() http.ResponseWriter }); ok {
		writer = unwrapper.Unwrap()
	}
	return http.NewResponseController(writer).Flush()
}

func requestContextDone(c *gin.Context) bool {
	return c != nil && c.Request != nil && c.Request.Context().Err() != nil
}

func SetEventStreamHeaders(c *gin.Context) {
	// 检查是否已经设置过头部
	if _, exists := c.Get("event_stream_headers_set"); exists {
		return
	}

	// 设置标志，表示头部已经设置过
	c.Set("event_stream_headers_set", true)

	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("Transfer-Encoding", "chunked")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer = &streamResponseWriter{ResponseWriter: c.Writer}
}

func ClaudeData(c *gin.Context, resp dto.ClaudeResponse) error {
	jsonData, err := common.Marshal(resp)
	if err != nil {
		return fmt.Errorf("error marshalling stream response: %w", err)
	}
	jsonData = privacy.SanitizeClientPayload(c, jsonData)
	return writeEventStreamFrame(c, fmt.Sprintf("event: %s\ndata: %s\n\n", resp.Type, jsonData))
}

func ClaudeChunkData(c *gin.Context, resp dto.ClaudeResponse, data string) error {
	data = string(privacy.SanitizeClientPayload(c, []byte(data)))
	return writeEventStreamFrame(c, fmt.Sprintf("event: %s\ndata: %s\n\n", resp.Type, data))
}

func ResponseChunkData(c *gin.Context, resp dto.ResponsesStreamResponse, data string) error {
	data = string(privacy.SanitizeClientPayload(c, []byte(data)))
	return writeEventStreamFrame(c, fmt.Sprintf("event: %s\ndata: %s\n\n", resp.Type, data))
}

// writeEventStreamFrame preserves the actual write and flush result. Stream
// owners use it to stop upstream generation and avoid a false normal terminal.
type streamWriteError struct{ cause error }

func (e *streamWriteError) Error() string { return e.cause.Error() }
func (e *streamWriteError) Unwrap() error { return e.cause }

// IsStreamWriteError separates downstream delivery failures from JSON or
// protocol conversion errors returned by the same stream formatting helpers.
func IsStreamWriteError(err error) bool {
	var writeErr *streamWriteError
	return errors.As(err, &writeErr)
}

func writeEventStreamFrame(c *gin.Context, frame string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("stream write panic: %v", r)
		}
		if err != nil {
			err = &streamWriteError{cause: err}
		}
	}()
	if c == nil || c.Writer == nil {
		return errors.New("context or writer is nil")
	}
	if requestContextDone(c) {
		return fmt.Errorf("request context done: %w", c.Request.Context().Err())
	}
	SetEventStreamHeaders(c)
	n, err := c.Writer.WriteString(frame)
	if err != nil {
		return err
	}
	if n != len(frame) {
		return io.ErrShortWrite
	}
	return FlushWriter(c)
}

func StringData(c *gin.Context, str string) error {
	str = string(privacy.SanitizeClientPayload(c, []byte(str)))
	return writeEventStreamFrame(c, "data: "+str+"\n\n")
}

func PingData(c *gin.Context) error {
	if c == nil || c.Writer == nil {
		return errors.New("context or writer is nil")
	}

	if requestContextDone(c) {
		return fmt.Errorf("request context done: %w", c.Request.Context().Err())
	}

	const ping = ": PING\n\n"
	n, err := c.Writer.Write([]byte(ping))
	if err != nil {
		return fmt.Errorf("write ping data failed: %w", err)
	}
	if n != len(ping) {
		return io.ErrShortWrite
	}
	return FlushWriter(c)
}

func ObjectData(c *gin.Context, object any) error {
	if object == nil {
		return errors.New("object is nil")
	}
	jsonData, err := common.Marshal(object)
	if err != nil {
		return fmt.Errorf("error marshalling object: %w", err)
	}
	return StringData(c, string(jsonData))
}

// RelayErrorData writes a projected, gateway-generated error without applying
// the raw upstream-frame sanitizer a second time.
func RelayErrorData(c *gin.Context, format types.RelayFormat, apiErr *types.NewAPIError) error {
	var data any
	prefix := "data: "
	switch format {
	case types.RelayFormatOpenAI:
		data = gin.H{"error": privacy.ClientOpenAIError(c, apiErr)}
	case types.RelayFormatClaude:
		prefix = "event: error\ndata: "
		if privacy.ClaudeNativeEnabled(c) {
			_, data = privacy.ClaudeErrorEnvelope(c, apiErr)
		} else {
			data = dto.ClaudeResponse{Type: "error", Error: privacy.ClientClaudeError(c, apiErr)}
		}
	case types.RelayFormatGemini:
		data = privacy.ClientGeminiError(c, apiErr)
	case types.RelayFormatOpenAIResponses:
		// Before any Responses event was sent there is no response object
		// that a synthetic response.failed event could correctly reference.
		prefix = "event: error\ndata: "
		safe := privacy.ClientOpenAIError(c, apiErr)
		data = gin.H{"type": "error", "code": safe.Code, "message": safe.Message, "param": safe.Param, "sequence_number": 0}
	default:
		return fmt.Errorf("unsupported stream failure format %s", format)
	}
	encoded, err := common.Marshal(data)
	if err != nil {
		return fmt.Errorf("error marshalling stream error: %w", err)
	}
	// Typed provider errors above have already been projected. Running the raw
	// frame sanitizer again would replace their masked diagnostic.
	if apiErr.ProviderMessage() == "" && !privacy.IsNativeGatewayClientError(apiErr) && format != types.RelayFormatGemini && format != types.RelayFormatOpenAIResponses {
		encoded = privacy.SanitizeClientPayload(c, encoded)
	}
	return writeEventStreamFrame(c, prefix+string(encoded)+"\n\n")
}

func Done(c *gin.Context) {
	_ = StringData(c, "[DONE]")
}

func WssString(c *gin.Context, ws *websocket.Conn, str string) error {
	if ws == nil {
		logger.LogError(c, common.LogText("websocket connection is nil"))
		return errors.New("websocket connection is nil")
	}
	//common.LogInfo(c, fmt.Sprintf("sending message: %s", str))
	return ws.WriteMessage(1, []byte(str))
}

func WssObject(c *gin.Context, ws *websocket.Conn, object any) error {
	jsonData, err := common.Marshal(object)
	if err != nil {
		return fmt.Errorf("error marshalling object: %w", err)
	}
	jsonData = privacy.SanitizeClientPayload(c, jsonData)
	if ws == nil {
		logger.LogError(c, common.LogText("websocket connection is nil"))
		return errors.New("websocket connection is nil")
	}
	//common.LogInfo(c, fmt.Sprintf("sending message: %s", jsonData))
	return ws.WriteMessage(1, jsonData)
}

func WssError(c *gin.Context, ws *websocket.Conn, apiErr *types.NewAPIError) {
	if ws == nil || apiErr == nil {
		return
	}
	openaiError := privacy.ClientOpenAIError(c, apiErr)
	errorObj := &dto.RealtimeEvent{
		Type:    "error",
		EventId: GetLocalRealtimeID(c),
		Error:   &openaiError,
	}
	// Only a recognized, typed gateway error skips the legacy raw-frame pass.
	if !privacy.IsNativeGatewayClientError(apiErr) {
		_ = WssObject(c, ws, errorObj)
		return
	}
	if encoded, err := common.Marshal(errorObj); err == nil {
		_ = ws.WriteMessage(websocket.TextMessage, encoded)
	}
}

func GetResponseID(c *gin.Context) string {
	logID := c.GetString(common.RequestIdKey)
	return fmt.Sprintf("chatcmpl-%s", logID)
}

func GetLocalRealtimeID(c *gin.Context) string {
	logID := c.GetString(common.RequestIdKey)
	return fmt.Sprintf("evt_%s", logID)
}

func GenerateStartEmptyResponse(id string, createAt int64, model string, systemFingerprint *string) *dto.ChatCompletionsStreamResponse {
	return &dto.ChatCompletionsStreamResponse{
		Id:                id,
		Object:            "chat.completion.chunk",
		Created:           createAt,
		Model:             model,
		SystemFingerprint: systemFingerprint,
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
					Role:    "assistant",
					Content: common.GetPointer(""),
				},
			},
		},
	}
}

func GenerateStopResponse(id string, createAt int64, model string, finishReason string) *dto.ChatCompletionsStreamResponse {
	return &dto.ChatCompletionsStreamResponse{
		Id:                id,
		Object:            "chat.completion.chunk",
		Created:           createAt,
		Model:             model,
		SystemFingerprint: nil,
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				FinishReason: &finishReason,
			},
		},
	}
}

func GenerateFinalUsageResponse(id string, createAt int64, model string, usage dto.Usage) *dto.ChatCompletionsStreamResponse {
	return &dto.ChatCompletionsStreamResponse{
		Id:                id,
		Object:            "chat.completion.chunk",
		Created:           createAt,
		Model:             model,
		SystemFingerprint: nil,
		Choices:           make([]dto.ChatCompletionsStreamResponseChoice, 0),
		Usage:             &usage,
	}
}
