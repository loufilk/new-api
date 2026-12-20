package channel

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoPreparedChannelHTTPRequestTracksSharedClientBodyEnded(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("ended shared reader reports not pending and drops cursor", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()

		storage, err := common.CreateBodyStorage([]byte("client-body-payload"))
		require.NoError(t, err)
		defer storage.Close()

		body := common.NewReplayableBodyReader(storage)
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/chat/completions", body)
		require.NoError(t, err)

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", io.NopCloser(storage))
		info := &relaycommon.RelayInfo{}

		origin, err := channelEgressOrigin(req.URL, false)
		require.NoError(t, err)
		resp, err := doPreparedChannelHTTPRequest(c, req, info, origin, srv.Client())
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.True(t, info.UpstreamBodyDone)
		pending, ok := body.(interface{ ClientBodyPending() bool })
		require.True(t, ok)
		assert.False(t, pending.ClientBodyPending())
	})

	t.Run("not-ended shared reader reports pending and keeps cursor", func(t *testing.T) {
		storage, err := common.CreateBodyStorage(bytes.Repeat([]byte("a"), 64))
		require.NoError(t, err)
		defer storage.Close()

		body := common.NewReplayableBodyReader(storage)
		// Read only 4 bytes so the cursor is open and not at EOF.
		buf := make([]byte, 4)
		n, err := body.Read(buf)
		require.NoError(t, err)
		require.Equal(t, 4, n)

		req, err := http.NewRequest(http.MethodPost, "http://example.invalid/v1/chat/completions", body)
		require.NoError(t, err)

		client := &http.Client{
			Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(bytes.NewReader([]byte(`{"ok":true}`))),
				}, nil
			}),
		}

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", io.NopCloser(storage))
		info := &relaycommon.RelayInfo{UpstreamBodyDone: true}

		origin, err := channelEgressOrigin(req.URL, false)
		require.NoError(t, err)
		resp, err := doPreparedChannelHTTPRequest(c, req, info, origin, client)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.False(t, info.UpstreamBodyDone)
		pending, ok := body.(interface{ ClientBodyPending() bool })
		require.True(t, ok)
		assert.True(t, pending.ClientBodyPending())

		// Cursor is still open and readable for the remaining 60 bytes.
		rest, err := io.ReadAll(body)
		require.NoError(t, err)
		assert.Len(t, rest, 60)
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
