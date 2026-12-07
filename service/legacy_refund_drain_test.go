package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLegacyRefundDrainKeepsChildFromAdmittedRoot(t *testing.T) {
	o := &LegacyRefundDrain{}
	_, err := o.drain(context.Background())
	require.ErrorIs(t, err, errLegacyRefundDrainUnbounded)
	var queued []func()
	var sequence []string
	o.submitRoot(func(work func()) { queued = append(queued, work) }, func(cache func(func() error), _ func()) {
		sequence = append(sequence, "refund")
		cache(func() error {
			sequence = append(sequence, "cache")
			return nil
		})
	})
	require.Len(t, queued, 1)
	assert.Empty(t, sequence)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	stopped, stop := context.WithCancel(ctx)
	stop()
	state, err := o.drain(stopped)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, LegacyRefundDrainObservation{Refund: LegacyRefundDrainActivity{Callbacks: 1}}, state)

	queued[0]()
	require.Len(t, queued, 2)
	assert.Equal(t, []string{"refund"}, sequence, "child is not run inline")
	state, err = o.drain(stopped)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, LegacyRefundDrainObservation{Cache: LegacyRefundDrainActivity{Callbacks: 1}}, state,
		"pre-seal root may submit its child after seal, and waiting does not drop it")

	queued[1]()
	state, err = o.drain(ctx)
	require.NoError(t, err)
	assert.Equal(t, LegacyRefundDrainObservation{}, state)
	assert.Equal(t, []string{"refund", "cache"}, sequence)
}

func TestLegacyRefundDrainTracksSchedulingReturnSeparately(t *testing.T) {
	o := &LegacyRefundDrain{}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	stopped, stop := context.WithCancel(ctx)
	stop()
	var invocation int
	o.submitRoot(func(fn func()) {
		invocation++
		leg := invocation
		fn()
		state, err := o.drain(stopped)
		require.ErrorIs(t, err, context.Canceled)
		if leg == 2 {
			assert.Equal(t, LegacyRefundDrainActivity{Scheduling: 1, Callbacks: 1}, state.Refund)
			assert.Equal(t, LegacyRefundDrainActivity{Scheduling: 1}, state.Cache)
		} else {
			assert.Equal(t, LegacyRefundDrainActivity{Scheduling: 1}, state.Refund)
			assert.Zero(t, state.Cache)
		}
	}, func(cache func(func() error), _ func()) {
		cache(func() error { return nil })
	})
	state, err := o.drain(ctx)
	require.NoError(t, err)
	assert.Equal(t, LegacyRefundDrainObservation{}, state)
	assert.Equal(t, 2, invocation)
}

func TestLegacyRefundDrainDoesNotDropOrReplayLateWork(t *testing.T) {
	o := &LegacyRefundDrain{}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var enqueue func(func() error)
	var queued []func()
	executor := func(fn func()) { queued = append(queued, fn) }
	o.submitRoot(executor, func(cache func(func() error), _ func()) { enqueue = cache })
	require.Len(t, queued, 1)
	queued[0]()
	_, err := o.drain(ctx)
	require.NoError(t, err)

	var rootCalls, cacheCalls int
	o.submitRoot(executor, func(func(func() error), func()) { rootCalls++ })
	enqueue(func() error { cacheCalls++; return nil })
	require.Len(t, queued, 3)
	assert.Zero(t, rootCalls)
	assert.Zero(t, cacheCalls)
	queued[1]()
	queued[2]()
	state, err := o.drain(ctx)
	require.ErrorIs(t, err, errLegacyRefundDrainUnclean)
	assert.Equal(t, LegacyRefundDrainObservation{Late: true}, state)
	assert.Equal(t, 1, rootCalls)
	assert.Equal(t, 1, cacheCalls)
}

func TestLegacyRefundDrainDoesNotTurnErrorsIntoSuccessfulEvidence(t *testing.T) {
	for _, cacheError := range []bool{false, true} {
		name := "refund"
		if cacheError {
			name = "cache"
		}
		t.Run(name, func(t *testing.T) {
			o := &LegacyRefundDrain{}
			var queued []func()
			o.submitRoot(func(fn func()) { queued = append(queued, fn) }, func(cache func(func() error), markUnknown func()) {
				if cacheError {
					cache(func() error { return errors.New("uncertain cache reply") })
				} else {
					markUnknown()
					cache(func() error { return nil })
				}
			})
			require.Len(t, queued, 1)
			queued[0]()
			require.Len(t, queued, 2, "existing work still proceeds after a funding error")
			queued[1]()
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			state, err := o.drain(ctx)
			require.ErrorIs(t, err, errLegacyRefundDrainUnclean)
			assert.Equal(t, LegacyRefundDrainObservation{Unknown: true}, state)
		})
	}
}

func TestLegacyRefundDrainAccountsForAmbiguousSchedulerAndCallbackPanics(t *testing.T) {
	o := &LegacyRefundDrain{}
	var queued func()
	require.PanicsWithValue(t, "scheduler panic", func() {
		o.submitRoot(func(fn func()) {
			queued = fn
			panic("scheduler panic")
		}, func(func(func() error), func()) { panic("original callback panic") })
	})
	require.NotNil(t, queued)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	stopped, stop := context.WithCancel(ctx)
	stop()
	state, err := o.drain(stopped)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, LegacyRefundDrainObservation{Refund: LegacyRefundDrainActivity{Callbacks: 1}, Unknown: true}, state)
	require.PanicsWithValue(t, "original callback panic", queued)
	state, err = o.drain(ctx)
	require.ErrorIs(t, err, errLegacyRefundDrainUnclean)
	assert.Equal(t, LegacyRefundDrainObservation{Unknown: true}, state)
}
