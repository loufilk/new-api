package service

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/require"
)

func setTextReservationSnapshotPair(t *testing.T, mode, multiplier string) {
	t.Helper()
	found, err := config.GlobalConfig.Update("quota_setting", map[string]string{
		"output_reserve_mode": mode, "pre_consume_multiplier": multiplier,
	})
	require.NoError(t, err)
	require.True(t, found)
}

// This tests preparation only: no transport, hold, SQL, or paid upstream.
func TestTextReservationSnapshotCapturesOneModeMultiplierPair(t *testing.T) {
	scopedReservationConfigFixture(t, "")
	outputReservationTestMode(t, "observe")
	setTextReservationSnapshotPair(t, "observe", "2")
	stop, done := make(chan struct{}), make(chan struct{})
	errors := make(chan error, 1)
	go func() {
		defer close(done)
		for {
			for _, pair := range []map[string]string{
				{"output_reserve_mode": "observe", "pre_consume_multiplier": "2"},
				{"output_reserve_mode": "enforce", "pre_consume_multiplier": "3"},
			} {
				select {
				case <-stop:
					return
				default:
				}
				_, err := config.GlobalConfig.Update("quota_setting", pair)
				if err != nil {
					errors <- err
					return
				}
			}
		}
	}()
	defer func() {
		close(stop)
		<-done // Join before outputReservationTestMode restores raw test globals.
		select {
		case err := <-errors:
			require.NoError(t, err)
		default:
		}
	}()
	for i := 0; i < 1000; i++ {
		c, info := outputReservationFixture(t, "c")
		require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
		state := info.OutputReservation
		require.NotNil(t, state)
		require.True(t, state.Mode == "observe" && state.InputMultiplier == 2 ||
			state.Mode == "enforce" && state.InputMultiplier == 3)
	}
}

func TestTextReservationSnapshotKeepsCapturedRetryState(t *testing.T) {
	scopedReservationConfigFixture(t, "")
	outputReservationTestMode(t, "enforce")
	setTextReservationSnapshotPair(t, "enforce", "3")
	c, info := outputReservationFixture(t, "c")
	require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
	state := info.OutputReservation
	require.Equal(t, 3.0, state.InputMultiplier)
	setTextReservationSnapshotPair(t, "observe", "2")
	require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
	require.Same(t, state, info.OutputReservation)
	require.Equal(t, "enforce", state.Mode)
	require.Equal(t, 3.0, state.InputMultiplier)
}

func TestTextReservationSnapshotKeepsOffAndInvalidMultiplierOrder(t *testing.T) {
	for _, mode := range []string{"off", "observe", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			scopedReservationConfigFixture(t, "")
			outputReservationTestMode(t, mode)
			setTextReservationSnapshotPair(t, mode, "0")
			c, info := outputReservationFixture(t, "c")
			apiErr := PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20})
			if mode == "off" {
				require.Nil(t, apiErr)
				require.Nil(t, info.OutputReservation)
				return
			}
			require.Equal(t, "invalid_multiplier", info.OutputReservation.Status)
			if mode == "observe" {
				require.Nil(t, apiErr)
				return
			}
			require.NotNil(t, apiErr)
			require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
			require.Equal(t, "output_reservation_unsupported", string(apiErr.GetErrorCode()))
			require.True(t, types.IsSkipRetryError(apiErr))
		})
	}
}

func TestTextReservationSnapshotKeepsMinimumInputMultiplier(t *testing.T) {
	scopedReservationConfigFixture(t, "")
	outputReservationTestMode(t, "enforce")
	setTextReservationSnapshotPair(t, "enforce", "0.25")
	c, info := outputReservationFixture(t, "c")
	require.Nil(t, PrepareTextOutputReservation(c, info, &types.TokenCountMeta{MaxTokens: 20}))
	require.Equal(t, 1.0, info.OutputReservation.InputMultiplier)
}
