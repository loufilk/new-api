package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSealedSessionFinalDispatchFenceOwnsTransport(t *testing.T) {
	t.Run("missing_fence_prevents_admission", func(t *testing.T) {
		session, counts := paidLaneSessionFixture(t)
		session.state.fence = nil
		result, err := session.run(t.Context())
		require.Error(t, err)
		require.Equal(t, "bound_rejected", result.Stage)
		require.Equal(t, [4]int{}, *counts)
	})
	t.Run("stopped_after_mark_has_no_http_attempt", func(t *testing.T) {
		session, counts := paidLaneSessionFixture(t)
		session.state.fence = func(context.Context, []byte, func(context.Context, []byte) error) error {
			return errors.New("fixture original generation stopped")
		}
		result, err := session.run(t.Context())
		require.Error(t, err)
		require.Equal(t, "dispatch_fence_pending", result.Stage)
		require.Equal(t, "lane_dispatched_v1", result.Acknowledged.State)
		require.True(t, result.RequiresReconciliation)
		require.Equal(t, [4]int{1, 1, 0, 0}, *counts)
	})
	t.Run("lost_fence_ack_does_not_accept_complete_usage", func(t *testing.T) {
		session, counts := paidLaneSessionFixture(t)
		session.state.fence = func(ctx context.Context, body []byte, send func(context.Context, []byte) error) error {
			require.NoError(t, send(ctx, body))
			return errors.New("fixture database connection lost after HTTP read")
		}
		result, err := session.run(t.Context())
		require.Error(t, err)
		require.Equal(t, "transport_unknown", result.Stage)
		require.Equal(t, "lane_dispatched_v1", result.Acknowledged.State)
		require.False(t, result.AccountingCommitted)
		require.Equal(t, [4]int{1, 1, 1, 0}, *counts)
	})
	t.Run("duplicate_callback_cannot_send_again", func(t *testing.T) {
		session, counts := paidLaneSessionFixture(t)
		session.state.fence = func(ctx context.Context, body []byte, send func(context.Context, []byte) error) error {
			require.NoError(t, send(ctx, body))
			require.Error(t, send(ctx, body))
			return nil
		}
		result, err := session.run(t.Context())
		require.NoError(t, err)
		require.Equal(t, "observed_pending_settlement", result.Stage)
		require.Equal(t, [4]int{1, 1, 1, 1}, *counts)
	})
	t.Run("cancelled_inside_fence_prevents_transport", func(t *testing.T) {
		session, counts := paidLaneSessionFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		session.state.fence = func(_ context.Context, body []byte, send func(context.Context, []byte) error) error {
			cancel()
			return send(context.Background(), body)
		}
		result, err := session.run(ctx)
		require.Error(t, err)
		require.Equal(t, "dispatch_fence_pending", result.Stage)
		require.Equal(t, [4]int{1, 1, 0, 0}, *counts)
	})
}
