package service

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// These fixtures use local lifecycle groups and in-memory plugin metadata only.
// No provider, PostgreSQL, Redis, or relay call is made.
func TestPluginRuntimeRejectsLateOrReplacementBinding(t *testing.T) {
	s, r := &pluginScheduler{}, &PluginCredentialRefresher{}
	scheduled, refresh := lifecycle.NewGroup(), lifecycle.NewGroup()
	require.Error(t, bindProviderPluginRuntime(s, r, scheduled, scheduled))
	require.Error(t, bindProviderPluginRuntime(s, r, nil, refresh))
	require.NoError(t, bindProviderPluginRuntime(s, r, scheduled, refresh))
	require.NoError(t, bindProviderPluginRuntime(s, r, scheduled, refresh))
	require.Error(t, bindProviderPluginRuntime(s, r, lifecycle.NewGroup(), refresh))
	require.Same(t, scheduled, s.owner)
	require.Same(t, refresh, r.owner)
	require.Error(t, bindProviderPluginRuntime(&pluginScheduler{started: true}, &PluginCredentialRefresher{}, scheduled, refresh))
	require.Error(t, bindProviderPluginRuntime(&pluginScheduler{}, &PluginCredentialRefresher{started: true}, scheduled, refresh))
}

func TestPluginSchedulerOwnedWorkSurvivesQuiesceAndJoins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, r := &pluginScheduler{}, &PluginCredentialRefresher{}
		scheduled, refresh := lifecycle.NewGroup(), lifecycle.NewGroup()
		require.NoError(t, bindProviderPluginRuntime(s, r, scheduled, refresh))
		entered, release := make(chan context.Context, 1), make(chan struct{})
		s.mu.Lock()
		admitted := s.submit(func(work context.Context) { entered <- work; <-release })
		s.mu.Unlock()
		require.True(t, admitted)
		work := <-entered
		scheduled.BeginDrain()
		require.NoError(t, work.Err())
		s.mu.Lock()
		refused := s.submit(func(context.Context) { t.Error("ran after drain") })
		s.mu.Unlock()
		require.False(t, refused)
		wait, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		require.ErrorIs(t, scheduled.Wait(wait), context.DeadlineExceeded)
		cancel()
		close(release)
		require.NoError(t, scheduled.Wait(context.Background()))
		s.workers.Wait()
	})
}

func TestPluginDisabledQueueForceCancelRestoresPendingAndSlot(t *testing.T) {
	plugin := registerScheduledPlugin(t, `export function scheduled() { throw new Error("must not call provider hook"); }`)
	channel := &model.Channel{Id: 1, Type: constant.ChannelTypeTaskPlugin, Key: "synthetic-key", Status: common.ChannelStatusAutoDisabled}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: plugin.Meta.Key})
	synctest.Test(t, func(t *testing.T) {
		s, r := &pluginScheduler{slots: make(chan struct{}, 4)}, &PluginCredentialRefresher{}
		scheduled, refresh := lifecycle.NewGroup(), lifecycle.NewGroup()
		require.NoError(t, bindProviderPluginRuntime(s, r, scheduled, refresh))
		for i := 0; i < 4; i++ {
			s.slots <- struct{}{}
		}
		s.disabled(channel, channel.Key, time.Now())
		synctest.Wait()
		require.True(t, s.entries[pluginScheduledKey{1, 0}].running)
		scheduled.BeginDrain()
		scheduled.ForceCancel()
		require.NoError(t, scheduled.Wait(context.Background()))
		s.workers.Wait()
		require.Len(t, s.slots, 4, "queued cancellation must not consume another worker's slot")
		entry := s.entries[pluginScheduledKey{1, 0}]
		require.False(t, entry.running)
		require.True(t, entry.disabledPending)
		require.True(t, entry.lastDisabled.IsZero())
		for i := 0; i < 4; i++ {
			<-s.slots
		}
		s.disabled(channel, channel.Key, time.Now().Add(time.Minute))
		require.False(t, entry.running)
		require.True(t, entry.disabledPending)
		require.True(t, entry.lastDisabled.IsZero())
		require.Empty(t, s.slots)
	})
}

func TestPluginScanAdmissionRefusalRestoresDisabledState(t *testing.T) {
	plugin := registerScheduledPlugin(t, `export function scheduled() { throw new Error("must not call provider hook"); }`)
	channel := &model.Channel{Id: 2, Type: constant.ChannelTypeTaskPlugin, Key: "synthetic-key", Status: common.ChannelStatusAutoDisabled}
	channel.SetSetting(dto.ChannelSettings{TaskPluginKey: plugin.Meta.Key})
	s, r := &pluginScheduler{}, &PluginCredentialRefresher{}
	scheduled, refresh := lifecycle.NewGroup(), lifecycle.NewGroup()
	require.NoError(t, bindProviderPluginRuntime(s, r, scheduled, refresh))
	key := pluginScheduledKey{2, 0}
	entry := &pluginScheduledEntry{identity: scheduledKeyIdentity(plugin, channel.Key), disabledPending: true, lastStatus: common.ChannelStatusAutoDisabled}
	s.entries = map[pluginScheduledKey]*pluginScheduledEntry{key: entry}
	scheduled.BeginDrain()
	s.scan([]*model.Channel{channel}, time.Now())
	require.False(t, entry.running)
	require.True(t, entry.disabledPending)
	require.True(t, entry.lastDisabled.IsZero())
	require.Empty(t, s.slots)
	s.workers.Wait()
}

func TestNestedPluginRefreshRemainsAdmissibleUntilProducerJoins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, r := &pluginScheduler{}, &PluginCredentialRefresher{}
		scheduled, refresh := lifecycle.NewGroup(), lifecycle.NewGroup()
		require.NoError(t, bindProviderPluginRuntime(s, r, scheduled, refresh))
		start := make(chan struct{})
		result := make(chan error, 1)
		s.mu.Lock()
		accepted := s.submit(func(work context.Context) {
			<-start
			value, err := r.runOwnedRefresh(func(refreshWork context.Context) (string, error) { return "same-owner", refreshWork.Err() })
			if value != "same-owner" {
				result <- errors.New("refresh lost original owner")
				return
			}
			result <- err
		})
		s.mu.Unlock()
		require.True(t, accepted)
		scheduled.BeginDrain()
		close(start)
		require.NoError(t, scheduled.Wait(context.Background()))
		require.NoError(t, <-result)
		refresh.BeginDrain()
		require.NoError(t, refresh.Wait(context.Background()))
		called := false
		_, err := r.runOwnedRefresh(func(context.Context) (string, error) { called = true; return "", nil })
		require.ErrorIs(t, err, ErrPluginRuntimeDraining)
		require.False(t, called)
	})
}

func TestPluginRefreshCancelledWaiterDoesNotProveLeaderStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, r := &pluginScheduler{}, &PluginCredentialRefresher{}
		scheduled, refresh := lifecycle.NewGroup(), lifecycle.NewGroup()
		require.NoError(t, bindProviderPluginRuntime(s, r, scheduled, refresh))
		entered, release := make(chan struct{}), make(chan struct{})
		calls := 0
		callback := func() (any, error) {
			return r.runOwnedRefresh(func(context.Context) (string, error) { calls++; close(entered); <-release; return "same", nil })
		}
		first := r.group.DoChan("one", callback)
		<-entered
		second := r.group.DoChan("one", callback)
		caller, cancelCaller := context.WithCancel(context.Background())
		cancelCaller()
		select {
		case <-caller.Done():
		case <-first:
			t.Fatal("leader returned before release")
		}
		refresh.BeginDrain()
		refresh.ForceCancel()
		wait, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		require.ErrorIs(t, refresh.Wait(wait), context.DeadlineExceeded)
		cancel()
		close(release)
		require.NoError(t, refresh.Wait(context.Background()))
		require.Equal(t, "same", (<-first).Val)
		require.Equal(t, "same", (<-second).Val)
		require.Equal(t, 1, calls)
	})
}

func TestPluginRefreshPanicIsFailureNotSuccessfulEmptyCredential(t *testing.T) {
	r := &PluginCredentialRefresher{owner: lifecycle.NewGroup()}
	value, err := r.runOwnedRefresh(func(context.Context) (string, error) { panic("synthetic private marker") })
	require.Empty(t, value)
	require.Error(t, err)
	select {
	case failure := <-r.owner.Failures():
		require.NotContains(t, failure.Error(), "synthetic private marker")
	default:
		t.Fatal("panic not sent to runtime supervision")
	}
	r.owner.BeginDrain()
	require.Error(t, r.owner.Wait(context.Background()))
}
