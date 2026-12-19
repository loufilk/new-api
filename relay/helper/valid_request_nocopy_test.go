package helper

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unsafe"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A /v1/messages request decodes itself (ClaudeRequest.UnmarshalJSON), which
// used to copy every string of a body the relay already holds.
func TestClaudeRequestBorrowsFromTheRequestBody(t *testing.T) {
	previous := common.GetDiskCacheConfig()
	t.Cleanup(func() { common.SetDiskCacheConfig(previous) })
	common.SetDiskCacheConfig(common.DiskCacheConfig{MemoryBudgetMB: -1})

	image := strings.Repeat("aGVsbG8gd29ybGQh", 4096)
	body := []byte(`{"model":"claude-sonnet","max_tokens":64,"messages":[{"role":"user","content":[` +
		`{"type":"text","text":"what is this?"},` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + image + `"}}]}]}`)
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(c) })

	request, err := GetAndValidateClaudeRequest(c)
	require.NoError(t, err)
	parts, ok := request.Messages[0].Content.([]any)
	require.True(t, ok)
	data := parts[1].(map[string]any)["source"].(map[string]any)["data"].(string)
	require.Equal(t, image, data)

	storage, err := common.GetBodyStorage(c)
	require.NoError(t, err)
	held, err := storage.Bytes()
	require.NoError(t, err)
	start, at := uintptr(unsafe.Pointer(unsafe.SliceData(held))), uintptr(unsafe.Pointer(unsafe.StringData(data)))
	assert.True(t, at >= start && at < start+uintptr(len(held)), "the image is the one in the stored body, not a copy")
}
