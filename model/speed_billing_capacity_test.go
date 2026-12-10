package model

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Concurrent producers must preserve outstanding events and settle overflow
// directly. Restart the consumer to finish the events admitted to the stream.
func TestSpeedBillingPendingCapacityPreservesAcceptedEvents(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.StreamMaxLen = 3
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	stop, err := StartSpeedBilling(ctx, false)
	require.NoError(t, err)
	defer func() { require.NoError(t, stop(context.Background())) }()
	const total = 12
	allowed := map[string]bool{}
	errs := make(chan error, total)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := range total {
		event := f.event(fmt.Sprintf("capacity-%d", i), 2)
		allowed[event.EventID] = true
		workers.Go(func() { <-start; errs <- EnqueueSpeedBilling(ctx, event) })
	}
	close(start)
	workers.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	entries, err := common.RDB.XRange(ctx, cfg.Stream, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, entries, int(cfg.StreamMaxLen))
	queued := map[string]bool{}
	for _, m := range entries {
		var event SpeedBillingEvent
		require.NoError(t, common.UnmarshalJsonStr(m.Values["event"].(string), &event))
		require.True(t, allowed[event.EventID])
		queued[event.EventID] = true
	}
	var ids []string
	receipts := DB.Model(&SpeedBillingReceipt{}).Where("user_id = ?", f.user.Id)
	require.NoError(t, receipts.Pluck("event_id", &ids).Error)
	require.Len(t, ids, total-len(entries))
	for _, id := range ids {
		require.True(t, allowed[id])
		require.False(t, queued[id])
	}
	require.NoError(t, stop(ctx))
	stop, err = StartSpeedBilling(ctx, true)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return common.RDB.XLen(ctx, cfg.Stream).Val() == 0 }, 3*time.Second, 10*time.Millisecond)
	var count int64
	require.NoError(t, receipts.Count(&count).Error)
	require.EqualValues(t, total, count)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	require.Equal(t, 100-2*total, user.Quota)
	var token Token
	require.NoError(t, DB.First(&token, f.key.Id).Error)
	require.Equal(t, 10000-2*total, token.RemainQuota)
}

func TestSpeedBillingDeadLetterCapacityKeepsSourceUntilAccepted(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.StreamMaxLen = 1
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	ctx := t.Context()
	client := common.RDB
	require.NoError(t, client.XGroupCreateMkStream(ctx, cfg.Stream, cfg.Group, "0").Err())
	add := func(stream string, e SpeedBillingEvent) string {
		body, err := common.Marshal(e)
		require.NoError(t, err)
		id, err := client.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: map[string]any{"event": string(body)}}).Result()
		require.NoError(t, err)
		return id
	}
	active, failed := f.event("in-flight", 2), f.event("quarantined", 3)
	incoming := add(cfg.Stream, active)
	dead := add(cfg.Stream+":dead", failed)
	_, err := client.XReadGroup(ctx, &redis.XReadGroupArgs{Group: cfg.Group, Consumer: cfg.Consumer, Streams: []string{cfg.Stream, ">"}, Count: 1, Block: -1}).Result()
	require.NoError(t, err)
	runtime := speedBillingRuntime{config: cfg}
	ticket := speedBillingTicket{id: incoming, event: active}
	runtime.deadLetter(ticket, errors.New("test worker error"), cfg.MaxRetries)
	require.EqualValues(t, 1, client.XPending(ctx, cfg.Stream, cfg.Group).Val().Count)
	require.EqualValues(t, 1, client.XLen(ctx, cfg.Stream+":dead").Val())
	require.Error(t, ReplaySpeedBillingDeadLetter(ctx, dead))
	require.EqualValues(t, 1, client.XLen(ctx, cfg.Stream).Val())
	require.Len(t, client.XRange(ctx, cfg.Stream+":dead", dead, dead).Val(), 1)
	_, err = SettleSpeedBillingBatch(ctx, []SpeedBillingEvent{active})
	require.NoError(t, err)
	runtime.acknowledge([]speedBillingTicket{ticket})
	require.NoError(t, ReplaySpeedBillingDeadLetter(ctx, dead))
	rows := client.XRange(ctx, cfg.Stream, "-", "+").Val()
	require.Len(t, rows, 1)
	var replayed SpeedBillingEvent
	require.NoError(t, common.UnmarshalJsonStr(rows[0].Values["event"].(string), &replayed))
	require.Equal(t, failed.EventID, replayed.EventID)
	_, err = SettleSpeedBillingBatch(ctx, []SpeedBillingEvent{replayed})
	require.NoError(t, err)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	require.Equal(t, 95, user.Quota)
}
