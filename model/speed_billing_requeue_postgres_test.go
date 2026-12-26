package model

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type speedEnqueueFault struct {
	loseReply bool
	offline   bool
	calls     int
}

func (*speedEnqueueFault) DialHook(next redis.DialHook) redis.DialHook { return next }
func (*speedEnqueueFault) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *speedEnqueueFault) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "evalsha" && cmd.Args()[1] == speedBillingAppend.Hash() {
			h.calls++
			if h.offline || h.calls == 1 {
				if h.loseReply {
					if err := next(ctx, cmd); err != nil {
						return err
					}
				}
				return context.DeadlineExceeded
			}
		}
		return next(ctx, cmd)
	}
}

func TestSpeedBillingRequeueAfterWalletTimeout(t *testing.T) {
	for _, tc := range []struct {
		name      string
		loseReply bool
		offline   bool
		wantRows  int
	}{
		{"missing_write", false, false, 1},
		{"lost_reply", true, false, 2},
		{"still_offline", false, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
			speedBillingNativeRedisFixture(t, f)
			cfg := common.SpeedBillingConfigSnapshot()
			cfg.DBTimeout = 150 * time.Millisecond
			require.NoError(t, common.SetSpeedBillingConfig(cfg))
			stop, err := StartSpeedBilling(t.Context(), false)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, stop(context.Background())) })
			// Preload so each attempted write has exactly one Redis command,
			// including the write whose reply the fault injector discards.
			require.NoError(t, speedBillingAppend.Load(t.Context(), common.RDB).Err())
			hook := &speedEnqueueFault{loseReply: tc.loseReply, offline: tc.offline}
			common.RDB.AddHook(hook)
			event := f.event(tc.name, 25)
			block := DB.Begin()
			require.NoError(t, block.Error)
			defer block.Rollback()
			var user User
			require.NoError(t, lockForUpdate(block).First(&user, f.user.Id).Error)
			before := SpeedBillingStatus()
			err = EnqueueSpeedBilling(t.Context(), event)
			require.NoError(t, block.Rollback().Error)
			require.Equal(t, 2, hook.calls)
			messages, readErr := common.RDB.XRange(t.Context(), cfg.Stream, "-", "+").Result()
			require.NoError(t, readErr)
			require.Len(t, messages, tc.wantRows)
			if tc.offline {
				require.Error(t, err)
				require.Equal(t, before.Lost+1, SpeedBillingStatus().Lost)
				require.NoError(t, DB.First(&user, f.user.Id).Error)
				require.Equal(t, 100, user.Quota)
				return
			}
			require.NoError(t, err)
			require.Equal(t, before.Lost, SpeedBillingStatus().Lost)
			require.Equal(t, before.Enqueued+1, SpeedBillingStatus().Enqueued)
			for i, message := range messages {
				require.Equal(t, messages[0].Values["event"], message.Values["event"])
				var queued SpeedBillingEvent
				require.NoError(t, common.UnmarshalJsonStr(message.Values["event"].(string), &queued))
				require.Equal(t, event.EventID, queued.EventID)
				result, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{queued})
				require.NoError(t, err)
				require.Equal(t, 1-i, result.Applied)
				require.Equal(t, i, result.Duplicates)
			}
			require.NoError(t, DB.First(&user, f.user.Id).Error)
			require.Equal(t, 75, user.Quota)
			require.Equal(t, 1, user.RequestCount)
		})
	}
}
