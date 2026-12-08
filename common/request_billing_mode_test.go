package common

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestBillingModePinSurvivesDefaultChangeAndRejectsReplacement(t *testing.T) {
	previous := SpeedBillingConfigSnapshot()
	t.Cleanup(func() { require.NoError(t, SetSpeedBillingConfig(previous)) })
	for _, mode := range []string{BillingModeStrict, BillingModeSpeedFirst} {
		t.Run(mode, func(t *testing.T) {
			snapshot := RequestBillingModeSnapshot{Mode: mode, Generation: 7}
			ctx, err := PinRequestBillingMode(t.Context(), snapshot)
			require.NoError(t, err)
			cfg := DefaultSpeedBillingConfig()
			cfg.Enabled = mode == BillingModeStrict
			require.NoError(t, SetSpeedBillingConfig(cfg))
			assert.Equal(t, snapshot, RequestBillingMode(ctx))
			assert.Equal(t, mode == BillingModeSpeedFirst, RequestSpeedBillingEnabled(ctx))
			again, err := PinRequestBillingMode(ctx, snapshot)
			require.NoError(t, err)
			assert.Equal(t, snapshot, RequestBillingMode(again))
			snapshot.Generation++
			unchanged, err := PinRequestBillingMode(ctx, snapshot)
			require.Error(t, err)
			assert.EqualValues(t, 7, RequestBillingMode(unchanged).Generation)
			assert.Equal(t, mode, RequestBillingMode(unchanged).Mode)
		})
	}
	for _, snapshot := range []RequestBillingModeSnapshot{{Mode: "unknown"}, {Mode: BillingModeStrict, Generation: -1}} {
		_, err := PinRequestBillingMode(t.Context(), snapshot)
		require.Error(t, err)
	}
	_, err := PinRequestBillingMode(nil, RequestBillingModeSnapshot{Mode: BillingModeStrict})
	require.Error(t, err)
	_, pinned := LoadRequestBillingMode(context.Background())
	assert.False(t, pinned)
}

func TestRequestBillingUnknownMarkerKeepsOriginalOwnerAfterCancellation(t *testing.T) {
	markerErr := errors.New("synthetic marker persistence failure")
	var reason string
	ctx, cancel := context.WithCancel(t.Context())
	ctx = WithRequestBillingUnknownMarker(ctx, func(markCtx context.Context, code string) error {
		assert.NoError(t, markCtx.Err(), "a disconnected client cannot release unknown billing responsibility")
		_, bounded := markCtx.Deadline()
		assert.True(t, bounded)
		reason = code
		return markerErr
	})
	cancel()
	require.ErrorIs(t, MarkRequestBillingUnknown(ctx, "settlement_failed"), markerErr)
	assert.Equal(t, "settlement_failed", reason)
	require.NoError(t, MarkRequestBillingUnknown(context.Background(), "settlement_failed"))
}
