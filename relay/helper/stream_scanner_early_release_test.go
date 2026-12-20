package helper

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newEarlyReleaseTestContext(t *testing.T, bodySize int) (*gin.Context, common.BodyStorage) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	payload := `{"model":"gpt-4o","messages":[{"role":"user","content":"` + strings.Repeat("x", bodySize) + `"}]}`
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(payload))
	c.Request.Header.Set("Content-Type", "application/json")
	storage, err := common.GetBodyStorage(c)
	require.NoError(t, err)
	return c, storage
}

func newThreeEventSSEResponse(t *testing.T) *http.Response {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: event-1\n\ndata: event-2\n\ndata: event-3\n\n"))
	}))
	t.Cleanup(srv.Close)
	resp, err := srv.Client().Get(srv.URL)
	require.NoError(t, err)
	return resp
}

func TestStreamScannerHandlerReleasesClientBodyEarly(t *testing.T) {
	baselineMem := common.GetDiskCacheStats().CurrentMemoryUsageBytes
	c, storage := newEarlyReleaseTestContext(t, 1<<20)
	t.Cleanup(func() { common.CleanupBodyStorage(c) })

	info := &relaycommon.RelayInfo{
		IsStream:               true,
		DisablePing:            true,
		ReleaseRequestPayload:  true,
		RequestPayloadReleased: true,
		ClientBodyEarlyRelease: true,
		UpstreamBodyDone:       true,
		Request:                (&dto.GeneralOpenAIRequest{Model: "gpt-4o"}).WithoutPayload(),
		StreamStatus:           relaycommon.NewStreamStatus(),
	}

	resp := newThreeEventSSEResponse(t)
	defer resp.Body.Close()

	callCount := 0
	var firstErr, secondErr error
	StreamScannerHandler(c, resp, info, func(data string, _ *StreamResult) {
		callCount++
		_, err := storage.Bytes()
		if callCount == 1 {
			firstErr = err
		} else if callCount == 2 {
			secondErr = err
		}
		_, _ = c.Writer.Write([]byte("data: " + data + "\n\n"))
	})

	require.Equal(t, 3, callCount)
	assert.NoError(t, firstErr, "storage must still be readable during the first event")
	assert.ErrorIs(t, secondErr, common.ErrStorageClosed, "storage must be closed by the second event")
	assert.Equal(t, baselineMem, common.GetDiskCacheStats().CurrentMemoryUsageBytes)
	assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyClientBodyReleased))

	_, getErr := common.GetBodyStorage(c)
	assert.ErrorIs(t, getErr, common.ErrStorageClosed)
}

func TestStreamScannerHandlerEarlyReleaseGuards(t *testing.T) {
	cases := []struct {
		name            string
		configure       func(info *relaycommon.RelayInfo)
		skipFirstWrite  bool
		firstHeaderOnly bool
		expectCall2Err  error
		expectCall3Err  error
		expectReleased  bool
	}{
		{
			name: "not eligible",
			configure: func(info *relaycommon.RelayInfo) {
				info.ClientBodyEarlyRelease = false
			},
			expectReleased: false,
		},
		{
			name: "payload not released",
			configure: func(info *relaycommon.RelayInfo) {
				info.RequestPayloadReleased = false
			},
			expectReleased: false,
		},
		{
			name: "billing request input body non-empty",
			configure: func(info *relaycommon.RelayInfo) {
				info.BillingRequestInput = &billingexpr.RequestInput{Body: bytes.Repeat([]byte("b"), 16)}
			},
			expectReleased: false,
		},
		{
			name: "attempt that did not go through the shared HTTP path",
			configure: func(info *relaycommon.RelayInfo) {
				info.UpstreamBodyDone = false
			},
			expectReleased: false,
		},
		{
			name:           "first event writes nothing, second event writes",
			configure:      func(*relaycommon.RelayInfo) {},
			skipFirstWrite: true,
			expectCall2Err: nil,
			expectCall3Err: common.ErrStorageClosed,
			expectReleased: true,
		},
		{
			name:            "first event writes headers only, second event writes bytes",
			configure:       func(*relaycommon.RelayInfo) {},
			firstHeaderOnly: true,
			expectCall2Err:  nil,
			expectCall3Err:  common.ErrStorageClosed,
			expectReleased:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, storage := newEarlyReleaseTestContext(t, 1<<20)
			t.Cleanup(func() { common.CleanupBodyStorage(c) })

			info := &relaycommon.RelayInfo{
				IsStream:               true,
				DisablePing:            true,
				ReleaseRequestPayload:  true,
				RequestPayloadReleased: true,
				ClientBodyEarlyRelease: true,
				UpstreamBodyDone:       true,
				Request:                (&dto.GeneralOpenAIRequest{Model: "gpt-4o"}).WithoutPayload(),
				StreamStatus:           relaycommon.NewStreamStatus(),
			}
			tc.configure(info)

			resp := newThreeEventSSEResponse(t)
			defer resp.Body.Close()

			callCount := 0
			var errs [3]error
			StreamScannerHandler(c, resp, info, func(data string, _ *StreamResult) {
				callCount++
				_, err := storage.Bytes()
				if callCount <= len(errs) {
					errs[callCount-1] = err
				}
				if tc.skipFirstWrite && callCount == 1 {
					return
				}
				if tc.firstHeaderOnly && callCount == 1 {
					c.Writer.WriteHeaderNow()
					return
				}
				_, _ = c.Writer.Write([]byte("data: " + data + "\n\n"))
			})

			require.Equal(t, 3, callCount)
			assert.NoError(t, errs[0])
			if tc.expectCall2Err != nil {
				assert.ErrorIs(t, errs[1], tc.expectCall2Err)
			} else {
				assert.NoError(t, errs[1])
			}
			if tc.expectCall3Err != nil {
				assert.ErrorIs(t, errs[2], tc.expectCall3Err)
			} else {
				assert.NoError(t, errs[2])
			}
			assert.Equal(t, tc.expectReleased, common.GetContextKeyBool(c, constant.ContextKeyClientBodyReleased))
		})
	}
}
