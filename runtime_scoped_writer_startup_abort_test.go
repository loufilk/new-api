package main

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/pkg/lifecycle"
	"github.com/stretchr/testify/require"
)

func TestScopedStartupAbortJoinsKnownProducersWithoutClosingOrSealing(t *testing.T) {
	app := newApplicationRuntime()
	app.pluginRefresh = lifecycle.NewGroup()

	var finalizationCalls atomic.Int32
	unexpected := func(context.Context) error {
		finalizationCalls.Add(1)
		return nil
	}
	observation := &runtimeWriterObservation{
		joinAdditional: unexpected, legacy: unexpected, immediate: unexpected,
		hydration: unexpected, metrics: unexpected, finalBatch: unexpected, stopProfiler: unexpected,
	}
	app.writerObservation = observation
	// Even a wrongly mixed-in ordinary hook cannot bypass the scoped refusal.
	app.refundDrain = runtimeRefundDrainFunc(unexpected)
	joined := make(chan struct{}, 2)
	producer := func(schedule, _ context.Context) {
		<-schedule.Done()
		joined <- struct{}{}
	}
	require.True(t, app.workers.Go("synthetic-scoped-worker", producer))
	require.True(t, app.pluginRefresh.Go("synthetic-scoped-plugin", producer))
	require.False(t, app.drainStartupWorkers(), "a failed scoped startup cannot authorize explicit pool closure")
	require.Len(t, joined, 2, "both known producer groups must join")
	require.Zero(t, finalizationCalls.Load(), "abort must not seal any owner, run extra callbacks or flush")
	require.True(t, observation.invalid)
	require.False(t, observation.localCompletion())
}

func TestScopedStartupAbortRetainsUnjoinedProducerWithinOriginalBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newApplicationRuntime()
		app.pluginRefresh = lifecycle.NewGroup()
		var ownerCalls atomic.Int32
		ownerDrain := func(context.Context) error { ownerCalls.Add(1); return nil }
		observation := &runtimeWriterObservation{legacy: ownerDrain, immediate: ownerDrain, hydration: ownerDrain}
		app.writerObservation = observation

		entered, release := make(chan struct{}), make(chan struct{})
		require.True(t, app.pluginRefresh.Go("synthetic-unjoined-scoped-plugin", func(context.Context, context.Context) {
			close(entered)
			<-release
		}))
		<-entered
		start := time.Now()
		result := app.drainStartupWorkers()
		elapsed := time.Since(start)
		close(release)
		require.NoError(t, app.pluginRefresh.Wait(context.Background()))

		require.False(t, result)
		require.Equal(t, 10*time.Second, elapsed, "abort still uses the original shared deadline")
		require.Zero(t, ownerCalls.Load(), "an unjoined producer must not trigger partial owner retirement")
		require.True(t, observation.invalid)
		require.False(t, observation.localCompletion())
	})
}
