package main

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/QuantumNous/new-api/pkg/lifecycle"
	"github.com/stretchr/testify/require"
)

func TestFailedStartupJoinsPluginRefreshBeforeResourceCloser(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newApplicationRuntime()
		app.pluginRefresh = lifecycle.NewGroup()
		entered := make(chan struct{})
		app.pluginRefresh.Go("synthetic-refresh", func(_, work context.Context) { close(entered); <-work.Done() })
		<-entered
		require.True(t, app.drainStartupWorkers())
		require.False(t, app.pluginRefresh.Go("late", func(context.Context, context.Context) { t.Error("late refresh admitted") }))
	})
}

func TestFailedStartupKeepsPoolsWhenPluginRefreshIgnoresCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app := newApplicationRuntime()
		app.pluginRefresh = lifecycle.NewGroup()
		entered, release := make(chan struct{}), make(chan struct{})
		app.pluginRefresh.Go("synthetic-uncancellable", func(context.Context, context.Context) { close(entered); <-release })
		<-entered
		require.False(t, app.drainStartupWorkers(), "a timeout cannot authorize explicit shared-pool closure")
		close(release)
		require.NoError(t, app.pluginRefresh.Wait(context.Background()))
	})
}
