package common

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"unsafe"
	"weak"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDetachWithoutPayloadCollectsNoCopyBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	largeText := strings.Repeat("a", 1<<20)

	cases := []struct {
		name   string
		body   []byte
		decode func(c *gin.Context) (dto.PayloadFreeRequest, error)
	}{
		{
			name: "GeneralOpenAIRequest",
			body: []byte(`{"model":"gpt-4o","user":"u-123","stream":true,"metadata":{"trace":"abc"},"response_format":{"type":"json_object"},"extra_body":{"k":"v"},"messages":[{"role":"user","content":"` + largeText + `"}]}`),
			decode: func(c *gin.Context) (dto.PayloadFreeRequest, error) {
				req := &dto.GeneralOpenAIRequest{}
				return req, common.UnmarshalBodyReusableNoCopy(c, req)
			},
		},
		{
			name: "ClaudeRequest",
			body: []byte(`{"model":"claude-sonnet-4-5","stream":true,"metadata":{"user_id":"u-456"},"thinking":{"type":"enabled","budget_tokens":1024},"tool_choice":{"type":"auto"},"messages":[{"role":"user","content":"` + largeText + `"}]}`),
			decode: func(c *gin.Context) (dto.PayloadFreeRequest, error) {
				req := &dto.ClaudeRequest{}
				return req, common.UnmarshalBodyReusableNoCopy(c, req)
			},
		},
		{
			name: "OpenAIResponsesRequest",
			body: []byte(`{"model":"gpt-5","user":"u-789","stream":true,"metadata":{"env":"prod"},"reasoning":{"effort":"high"},"text":{"format":{"type":"text"}},"input":"` + largeText + `"}`),
			decode: func(c *gin.Context) (dto.PayloadFreeRequest, error) {
				req := &dto.OpenAIResponsesRequest{}
				return req, common.UnmarshalBodyReusableNoCopy(c, req)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var wp weak.Pointer[byte]
			var detached dto.Request

			func() {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/test", bytes.NewReader(tc.body))
				c.Request.Header.Set("Content-Type", "application/json")

				storage, err := common.GetBodyStorage(c)
				require.NoError(t, err)
				bodyBytes, err := storage.Bytes()
				require.NoError(t, err)
				require.NotEmpty(t, bodyBytes)

				decoded, err := tc.decode(c)
				require.NoError(t, err)

				wp = weak.Make(unsafe.SliceData(bodyBytes))
				runtime.KeepAlive(bodyBytes)

				withoutPayload := decoded.WithoutPayload()
				detached = kitutil.DetachStringsAndBytes[dto.Request](withoutPayload)
				assert.Equal(t, withoutPayload, detached)

				require.NoError(t, storage.Close())
				common.CleanupBodyStorage(c)
			}()

			runtime.GC()
			runtime.GC()
			assert.Nil(t, wp.Value(), "backing array of no-copy body should be collected after detaching")
			runtime.KeepAlive(detached)
		})
	}
}
