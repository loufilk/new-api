package model

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpeedBillingHotSwitchStartupRejectsMissingConsumerPermissions(t *testing.T) {
	for _, forbidden := range []string{"xgroup", "xreadgroup"} {
		t.Run(forbidden, func(t *testing.T) {
			f, gate := billingModeAccountFixture(t)
			admin := common.RDB
			username := fmt.Sprintf("billing-consumer-start-%d-%s", f.user.Id, forbidden)
			const password = "synthetic-consumer-startup-test"
			require.NoError(t, admin.Do(t.Context(), "ACL", "SETUSER", username, "on", ">"+password, "~*", "+@all", "-"+forbidden).Err())
			options := *admin.Options()
			options.Username, options.Password = username, password
			limited := redis.NewClient(&options)
			common.RDB, gate.redis = limited, limited
			t.Cleanup(func() {
				common.RDB, gate.redis = admin, admin
				require.NoError(t, limited.Close())
				require.NoError(t, admin.Do(context.Background(), "ACL", "DELUSER", username).Err())
			})
			// The actual restricted Redis user can execute the admission Lua,
			// including its live INFO check, while its consumer command is denied.
			lease, err := AcquireBillingModeRequest(t.Context(), f.user.Id, "consumer-permission-check")
			require.NoError(t, err)
			require.NoError(t, lease.Release(t.Context()))
			stop, err := StartSpeedBilling(context.Background(), true)
			require.ErrorContains(t, err, "Redis consumer is not ready")
			require.ErrorContains(t, err, "NOPERM")
			require.Nil(t, stop)
			assert.False(t, SpeedBillingStatus().ConsumerRunning)
			// The failed startup must leave no running half-initialized consumer;
			// restoring the real permissions permits an ordinary startup retry.
			require.NoError(t, admin.Do(t.Context(), "ACL", "SETUSER", username, "+xgroup", "+xreadgroup").Err())
			stop, err = StartSpeedBilling(context.Background(), true)
			require.NoError(t, err)
			require.NotNil(t, stop)
			assert.True(t, SpeedBillingStatus().ConsumerRunning)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			require.NoError(t, stop(ctx))
		})
	}
}

func TestSpeedBillingHotSwitchStartupRetainsFirstPendingRead(t *testing.T) {
	f, _ := billingModeAccountFixture(t)
	cfg := common.SpeedBillingConfigSnapshot()
	require.NoError(t, common.RDB.XGroupCreateMkStream(t.Context(), cfg.Stream, cfg.Group, "0").Err())
	event := f.event("consumer-startup-pending", 30)
	payload, err := common.Marshal(event)
	require.NoError(t, err)
	id, err := common.RDB.XAdd(t.Context(), &redis.XAddArgs{Stream: cfg.Stream, Values: map[string]any{"event": string(payload)}}).Result()
	require.NoError(t, err)
	before, err := common.RDB.XReadGroup(t.Context(), &redis.XReadGroupArgs{Group: cfg.Group, Consumer: cfg.Consumer,
		Streams: []string{cfg.Stream, ">"}, Count: 1, Block: -1}).Result()
	require.NoError(t, err)
	require.Len(t, before, 1)
	require.Len(t, before[0].Messages, 1)
	require.Equal(t, id, before[0].Messages[0].ID)
	stop, err := StartSpeedBilling(context.Background(), true)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, stop(ctx))
	})
	assert.True(t, SpeedBillingStatus().ConsumerRunning)
	require.Eventually(t, func() bool {
		var count int64
		return DB.Model(&SpeedBillingReceipt{}).Where("event_id = ?", event.EventID).Count(&count).Error == nil && count == 1 &&
			common.RDB.XLen(t.Context(), cfg.Stream).Val() == 0
	}, 5*time.Second, 10*time.Millisecond)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, 970, user.Quota, "the readiness read continues through normal settlement")
	assert.Equal(t, 1, user.RequestCount, "the first PEL delivery is charged once")
	assert.Zero(t, common.RDB.XPending(t.Context(), cfg.Stream, cfg.Group).Val().Count)
}

func TestSpeedBillingConsumerPublishedAfterPendingRead(t *testing.T) {
	billingModeAccountFixture(t)
	waiting, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	common.RDB.AddHook(tokenFenceCommandHook{before: func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "xreadgroup" {
			once.Do(func() {
				close(waiting)
				select {
				case <-release:
				case <-ctx.Done():
				}
			})
		}
		return nil
	}})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type result struct {
		stop func(context.Context) error
		err  error
	}
	ready := make(chan result, 1)
	go func() { stop, err := StartSpeedBilling(ctx, true); ready <- result{stop, err} }()
	select {
	case <-waiting:
	case <-ctx.Done():
		close(release)
		t.Fatal(ctx.Err())
	}
	runningBeforeRead := SpeedBillingStatus().ConsumerRunning
	close(release)
	startup := <-ready
	require.NoError(t, startup.err)
	defer func() { require.NoError(t, startup.stop(context.Background())) }()
	require.False(t, runningBeforeRead)
	require.True(t, SpeedBillingStatus().ConsumerRunning)
}
