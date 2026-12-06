package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/QuantumNous/new-api/internal/refunddrain"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFailedStartupWaitsForProducersAndAdmittedRefunds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newApplicationRuntime()
		app.pluginRefresh = lifecycle.NewGroup()
		owner := refunddrain.New()
		queued := make(chan func(), 2)
		drainStarted := make(chan struct{})
		app.refundDrain = runtimeRefundDrainFunc(func(ctx context.Context) error {
			close(drainStarted)
			return owner.Drain(ctx)
		})

		workersReady, pluginReady := make(chan struct{}), make(chan struct{})
		releaseWorkers, releasePlugin := make(chan struct{}), make(chan struct{})
		accepted := make(chan bool, 2)
		producer := func(ready, release chan struct{}) func(context.Context, context.Context) {
			return func(context.Context, context.Context) {
				close(ready)
				<-release
				accepted <- owner.Submit(func(fn func()) { queued <- fn }, func() {})
			}
		}
		require.True(t, app.workers.Go("synthetic-startup-worker", producer(workersReady, releaseWorkers)))
		require.True(t, app.pluginRefresh.Go("synthetic-startup-plugin", producer(pluginReady, releasePlugin)))
		<-workersReady
		<-pluginReady
		finished := make(chan bool, 1)
		go func() { finished <- app.drainStartupWorkers() }()
		synctest.Wait()
		select {
		case <-drainStarted:
			t.Error("refunds sealed before startup producers joined")
		default:
		}
		close(releaseWorkers)
		assert.True(t, <-accepted, "worker's final refund must be admitted")
		synctest.Wait()
		select {
		case <-drainStarted:
			t.Error("refunds sealed before the plugin producer joined")
		default:
		}
		close(releasePlugin)
		assert.True(t, <-accepted, "plugin's final refund must be admitted")
		synctest.Wait()
		select {
		case <-drainStarted:
		default:
			t.Error("failed startup skipped the installed refund drain")
		}
		select {
		case result := <-finished:
			t.Errorf("drain reported %t before accepted refunds completed", result)
			return
		default:
		}
		for range len(queued) {
			(<-queued)()
		}
		require.True(t, <-finished, "timely local joins must complete failed-start cleanup")
	})
}

func TestFailedStartupUnjoinedPluginDoesNotSealRefundOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newApplicationRuntime()
		app.pluginRefresh = lifecycle.NewGroup()
		drains := make(chan struct{}, 1)
		app.refundDrain = runtimeRefundDrainFunc(func(context.Context) error {
			drains <- struct{}{}
			return nil
		})
		entered, release := make(chan struct{}), make(chan struct{})
		require.True(t, app.pluginRefresh.Go("synthetic-unjoined-plugin", func(context.Context, context.Context) {
			close(entered)
			<-release
		}))
		<-entered
		result := app.drainStartupWorkers()
		close(release)
		require.NoError(t, app.pluginRefresh.Wait(context.Background()))
		require.False(t, result, "unjoined producer cannot authorize pool closure")
		require.Empty(t, drains, "unjoined producer must not lose refund admission")
	})
}

func TestFailedStartupTimedOutRefundDrainCannotAuthorizePoolClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newApplicationRuntime()
		started, release, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
		app.refundDrain = runtimeRefundDrainFunc(func(context.Context) error {
			close(started)
			<-release // a late success must not be interpreted as timely
			close(returned)
			return nil
		})
		finished := make(chan bool, 1)
		go func() { finished <- app.drainStartupWorkers() }()
		synctest.Wait()
		select {
		case <-started:
		default:
			t.Fatal("failed startup skipped the installed refund owner")
		}
		result := <-finished
		close(release)
		<-returned
		require.False(t, result, "expiry must refuse explicit pool closure")
	})
}

func TestFailedStartupRefundDrainErrorCannotAuthorizePoolClose(t *testing.T) {
	app := newApplicationRuntime()
	app.refundDrain = runtimeRefundDrainFunc(func(context.Context) error {
		return errors.New("synthetic uncertain refund")
	})
	require.False(t, app.drainStartupWorkers())
}
