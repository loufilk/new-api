//go:build newapi_scoped_chat_transport_qa

package channel

import (
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestScopedChatNativeLoopbackBufferedFixtureTransportAndInspector(t *testing.T) {
	var sends atomic.Int32
	attempt, _, _ := scopedChatNativeLoopbackAttempt(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sends.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != scopedChatNativeFixtureBody || r.Header.Get("Accept") != "application/json" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, scopedChatNativeQualifiedBufferedFixture)
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The transport's isolated synthetic permit seam may test real bounded
	// receipt+shape, but cannot construct a permit-bound observation envelope.
	result, err := attempt.send(ctx, func(context.Context, scopedChatNativeDispatchBinding) error { return nil })
	require.NoError(t, err)
	require.True(t, result.Completed)
	require.Equal(t, http.StatusOK, result.Status)
	usage, ok := inspectScopedChatNativeBufferedUsage(result.response.body, attempt.state.expected)
	require.True(t, ok)
	require.Equal(t, sha256.Sum256([]byte(scopedChatNativeQualifiedBufferedFixture)), usage.responseDigest)
	require.Equal(t, result.response.digest, usage.responseDigest)
	require.Equal(t, int32(1), sends.Load())
	observation, err := attempt.receiveBufferedWithPermit(ctx, nil)
	require.ErrorIs(t, err, errScopedChatNativeAttempt)
	require.Nil(t, observation.terminal)
	require.Equal(t, int32(1), sends.Load(), "a completed synthetic send cannot replay or mint an owned terminal")
}
