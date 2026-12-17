package model

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestSpeedBillingWorkerReadLifetime(t *testing.T) {
	role := &BillingModeNodeAcknowledgment{ProcessRole: "worker", SettlementWorker: true}
	r := &speedBillingRuntime{consume: true}
	require.False(t, r.recentWorkerRead(role))
	r.setWorkerRead(role, time.Now().Add(-speedBillingReadFreshness))
	require.False(t, r.recentWorkerRead(role), "no completed reads within the socket budget")
	r.setWorkerRead(role, time.Now())
	require.True(t, r.recentWorkerRead(role))
	restarted := *role
	require.False(t, r.recentWorkerRead(&restarted), "a replaced role cannot inherit an old read")
	require.False(t, (&speedBillingRuntime{consume: true}).recentWorkerRead(role))
	r.stopping.Store(true)
	require.False(t, r.recentWorkerRead(role))
}

func TestSpeedBillingWorkerReadScope(t *testing.T) {
	require.Nil(t, activeSpeedBilling.Load())
	oldRole, oldConfig := billingModeRuntime.Load(), common.SpeedBillingConfigSnapshot()
	t.Cleanup(func() {
		billingModeRuntime.Store(oldRole)
		require.NoError(t, common.SetSpeedBillingConfig(oldConfig))
	})
	t.Setenv("CORE_IM21_MIGRATION_MODE", IM21Serve)
	cfg := common.DefaultSpeedBillingConfig()
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	for _, role := range []string{"combined", "gateway", "admin"} {
		SetBillingModeRuntimeCapabilities(role, role != "admin", role == "combined")
		require.True(t, SpeedBillingWorkerReady(), role)
	}
	SetBillingModeRuntimeCapabilities("worker", false, true)
	require.False(t, SpeedBillingWorkerReady(), "managed worker without runtime")
	cfg.Enabled = false
	for _, hot := range []bool{false, true} {
		cfg.HotSwitchEnabled = hot
		require.NoError(t, common.SetSpeedBillingConfig(cfg))
		require.True(t, SpeedBillingWorkerReady(), "strict recovery and hot-switch keep their own gates")
	}
}

// Fail only the selected consumer command. A healthy PING, and for XREADGROUP
// even the initial PEL read, still go to the isolated Redis fixture.
type speedWorkerReadFault struct {
	command  string
	blocked  atomic.Bool
	failures atomic.Int32
}

func (*speedWorkerReadFault) DialHook(next redis.DialHook) redis.DialHook { return next }
func (*speedWorkerReadFault) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *speedWorkerReadFault) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if h.blocked.Load() && cmd.Name() == h.command {
			args := cmd.Args()
			if h.command == "xgroup" || args[len(args)-1] == ">" {
				h.failures.Add(1)
				return context.DeadlineExceeded
			}
		}
		return next(ctx, cmd)
	}
}

func TestSpeedBillingManagedWorkerIdleRedisRead(t *testing.T) {
	for _, command := range []string{"xgroup", "xreadgroup"} {
		t.Run(command, func(t *testing.T) {
			f := newSpeedBillingPostgresFixture(t, 0, 0, 0)
			speedBillingNativeRedisFixture(t, f)
			t.Setenv("CORE_IM21_MIGRATION_MODE", IM21Serve)
			oldRole := billingModeRuntime.Load()
			t.Cleanup(func() { billingModeRuntime.Store(oldRole) })
			SetBillingModeRuntimeCapabilities("worker", false, true)
			fault := &speedWorkerReadFault{command: command}
			fault.blocked.Store(true)
			common.RDB.AddHook(fault)
			stop, err := StartSpeedBilling(context.Background(), true)
			require.NoError(t, err)
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				require.NoError(t, stop(ctx))
			})

			waitForFailure := func(previous int32) {
				require.Eventually(t, func() bool {
					return fault.failures.Load() > previous && !SpeedBillingWorkerReady()
				}, 5*time.Second, 10*time.Millisecond)
				require.NoError(t, common.RDB.Ping(t.Context()).Err())
				require.True(t, SpeedBillingStatus().ConsumerRunning)
				require.False(t, SpeedBillingWorkerReady())
			}
			recoverIdle := func() {
				start := time.Now()
				fault.blocked.Store(false)
				require.Eventually(t, SpeedBillingWorkerReady, 5*time.Second, 10*time.Millisecond)
				t.Logf("idle readiness recovered in %v", time.Since(start))
			}
			waitForFailure(0)
			recoverIdle()
			if command == "xreadgroup" {
				previous := fault.failures.Load()
				fault.blocked.Store(true)
				waitForFailure(previous)
				recoverIdle()
			}
			fixed := common.SpeedBillingConfigSnapshot()
			strict := fixed
			strict.Enabled = false
			require.NoError(t, common.SetSpeedBillingConfig(strict))
			require.False(t, SpeedBillingWorkerReady(), "old fixed runtime across a mode change")
			require.NoError(t, common.SetSpeedBillingConfig(fixed))
			SetBillingModeRuntimeCapabilities("worker", false, false)
			require.False(t, SpeedBillingWorkerReady(), "lost worker capability")
		})
	}
}
