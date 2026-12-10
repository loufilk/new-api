package model

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Keep one transaction open, then submit a valid, a rejected and an expired
// event behind it. Their individual callers must observe their own result.
func TestSpeedBillingDirectOverlapIsolatesOutcomes(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	other := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	r := speedBillingRuntime{config: common.SpeedBillingConfigSnapshot()}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	first, good, bad, stale := f.event("first", 1), f.event("good", 3), f.event("rejected", 7), f.event("stale", 11)
	entered, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	unlock := func() { unblock.Do(func() { close(release) }) }
	rejection := errors.New("fixture rejected a settlement receipt")
	hook := DB.Callback().Create()
	const hookID = "test:direct-settlement-receipts"
	require.NoError(t, hook.Before("gorm:create").Register(hookID, func(tx *gorm.DB) {
		rows, ok := tx.Statement.Dest.(*[]SpeedBillingReceipt)
		if !ok {
			return
		}
		for _, row := range *rows {
			switch row.EventID {
			case first.EventID:
				close(entered)
				select {
				case <-release:
				case <-tx.Statement.Context.Done():
					tx.AddError(tx.Statement.Context.Err())
				}
			case bad.EventID:
				tx.AddError(rejection)
			}
		}
	}))
	t.Cleanup(func() { require.NoError(t, hook.Remove(hookID)) })
	var workers sync.WaitGroup
	defer func() { unlock(); workers.Wait() }()
	submit := func(ctx context.Context, event SpeedBillingEvent) <-chan error {
		out := make(chan error, 1)
		workers.Go(func() { out <- r.settleDirect(ctx, event) })
		return out
	}
	head := submit(ctx, first)
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.NoError(t, r.settleDirect(ctx, other.event("independent", 4)))
	next := submit(ctx, good)
	waitFor := func(n int) {
		t.Helper()
		require.Eventually(t, func() bool {
			r.directMu.Lock()
			defer r.directMu.Unlock()
			tail := r.directTail[f.user.Id]
			return tail != nil && !tail.sealed && len(tail.events) == n
		}, time.Second, time.Millisecond)
	}
	waitFor(1)
	declined := submit(ctx, bad)
	staleCtx, discard := context.WithCancel(ctx)
	defer discard()
	expired := submit(staleCtx, stale)
	waitFor(3)
	discard()
	require.ErrorIs(t, <-expired, context.Canceled)
	unlock()
	require.NoError(t, <-head)
	require.NoError(t, <-next)
	require.ErrorIs(t, <-declined, rejection)
	var receipts []SpeedBillingReceipt
	require.NoError(t, DB.Where("user_id = ?", f.user.Id).Order("quota").Find(&receipts).Error)
	require.Len(t, receipts, 2)
	require.Equal(t, first.EventID, receipts[0].EventID)
	require.Equal(t, good.EventID, receipts[1].EventID)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	require.Equal(t, 96, user.Quota)
	var token Token
	require.NoError(t, DB.First(&token, f.key.Id).Error)
	require.Equal(t, 9996, token.RemainQuota)
}

// A different caller owns the deadline of a queued batch. Its expiration
// before the preceding commit must leave a live follower its own SQL budget.
func TestSpeedBillingDirectFollowerWithLaterDeadline(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	prior := &speedBillingDirectBatch{sealed: true, done: make(chan struct{})}
	defer close(prior.done)
	r := speedBillingRuntime{config: common.SpeedBillingConfigSnapshot(), directTail: map[int]*speedBillingDirectBatch{f.user.Id: prior}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	firstCtx, endFirst := context.WithTimeout(ctx, 500*time.Millisecond)
	defer endFirst()
	leaderResult := make(chan error, 1)
	go func() { leaderResult <- r.settleDirect(firstCtx, f.event("early", 1)) }()
	require.Eventually(t, func() bool {
		r.directMu.Lock()
		defer r.directMu.Unlock()
		tail := r.directTail[f.user.Id]
		return tail != nil && tail != prior && !tail.sealed
	}, 300*time.Millisecond, time.Millisecond)
	require.NoError(t, r.settleDirect(ctx, f.event("later", 4)))
	require.ErrorIs(t, <-leaderResult, context.DeadlineExceeded)
	var receipts []SpeedBillingReceipt
	require.NoError(t, DB.Where("user_id = ?", f.user.Id).Find(&receipts).Error)
	require.Len(t, receipts, 1)
	require.Equal(t, f.event("later", 4).EventID, receipts[0].EventID)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	require.Equal(t, 96, user.Quota)
}

func TestSpeedBillingNoRedisWaitsForReceipt(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.DBTimeout = 250 * time.Millisecond
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	stop, err := StartSpeedBilling(t.Context(), true)
	require.NoError(t, err)
	defer func() { require.NoError(t, stop(context.Background())) }()
	require.False(t, SpeedBillingStatus().ConsumerRunning, "no stream reader is running without Redis")
	event := f.event("no-redis", 7)

	// No durable queue is available. Holding the only SQL connection prevents
	// a receipt from being committed even if a worker has received the event.
	pool, err := DB.DB()
	require.NoError(t, err)
	previousLimit := pool.Stats().MaxOpenConnections
	pool.SetMaxOpenConns(1)
	defer pool.SetMaxOpenConns(previousLimit)
	conn, err := pool.Conn(t.Context())
	require.NoError(t, err)
	rejected := EnqueueSpeedBilling(t.Context(), event)
	require.NoError(t, conn.Close())
	require.ErrorIs(t, rejected, context.DeadlineExceeded)
	var receipts int64
	count := func() int64 {
		require.NoError(t, DB.Model(&SpeedBillingReceipt{}).Where("event_id = ?", event.EventID).Count(&receipts).Error)
		return receipts
	}
	require.Zero(t, count())
	require.NoError(t, EnqueueSpeedBilling(t.Context(), event))
	require.EqualValues(t, 1, count())
	require.NoError(t, EnqueueSpeedBilling(t.Context(), event))
	require.EqualValues(t, 1, count())
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	require.Equal(t, 93, user.Quota)
	var token Token
	require.NoError(t, DB.First(&token, f.key.Id).Error)
	require.Equal(t, 9993, token.RemainQuota)
}
