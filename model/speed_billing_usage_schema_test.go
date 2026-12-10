package model

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Signal when a synthetic caller reaches its wait select, rather than relying
// on sleeps to make two callers overlap.
type speedUsageSchemaWaitContext struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (ctx *speedUsageSchemaWaitContext) Done() <-chan struct{} {
	ctx.once.Do(func() { close(ctx.waiting) })
	return ctx.Context.Done()
}

type speedUsageSchemaReadResult struct {
	available bool
	err       error
}

func awaitSpeedUsageSchemaTest[T any](t *testing.T, ctx context.Context, ready <-chan T) T {
	t.Helper()
	select {
	case result := <-ready:
		return result
	case <-ctx.Done():
		t.Fatalf("timed out waiting for synthetic schema reading: %v", ctx.Err())
		var zero T
		return zero
	}
}

func TestSpeedUsageSchemaCoalescesByMainDB(t *testing.T) {
	cache := newSpeedUsageSchemaCache()
	db, otherDB := new(gorm.DB), new(gorm.DB)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var calls atomic.Int64
	started, release := make(chan struct{}), make(chan struct{})
	read := func(ctx context.Context) (bool, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return true, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	results := make(chan speedUsageSchemaReadResult, 2)
	go func() {
		available, err := cache.available(ctx, db, read)
		results <- speedUsageSchemaReadResult{available, err}
	}()
	awaitSpeedUsageSchemaTest(t, ctx, started)
	waiter := &speedUsageSchemaWaitContext{Context: ctx, waiting: make(chan struct{})}
	go func() {
		available, err := cache.available(waiter, db, read)
		results <- speedUsageSchemaReadResult{available, err}
	}()
	awaitSpeedUsageSchemaTest(t, ctx, waiter.waiting)

	// A canceled waiter leaves the leader and other waiters running.
	cancelCtx, cancelWaiter := context.WithCancel(ctx)
	defer cancelWaiter()
	canceling := &speedUsageSchemaWaitContext{Context: cancelCtx, waiting: make(chan struct{})}
	waiterErr := make(chan error, 1)
	go func() {
		_, err := cache.available(canceling, db, read)
		waiterErr <- err
	}()
	awaitSpeedUsageSchemaTest(t, ctx, canceling.waiting)
	cancelWaiter()
	require.ErrorIs(t, awaitSpeedUsageSchemaTest(t, ctx, waiterErr), context.Canceled)

	// A blocked schema call must not serialize unrelated database handles.
	available, err := cache.available(ctx, otherDB, func(context.Context) (bool, error) { return false, nil })
	require.NoError(t, err)
	require.False(t, available)
	close(release)
	for range 2 {
		result := awaitSpeedUsageSchemaTest(t, ctx, results)
		require.NoError(t, result.err)
		require.True(t, result.available)
	}
	require.EqualValues(t, 1, calls.Load())
}

func TestSpeedUsageSchemaWaiterSurvivesLeaderCancellation(t *testing.T) {
	cache := newSpeedUsageSchemaCache()
	db := new(gorm.DB)
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	leader, cancelLeader := context.WithCancel(ctx)
	defer cancelLeader()
	started := make(chan struct{})
	leaderErr := make(chan error, 1)
	go func() {
		_, err := cache.available(leader, db, func(probeCtx context.Context) (bool, error) {
			close(started)
			<-probeCtx.Done()
			return false, probeCtx.Err()
		})
		leaderErr <- err
	}()
	awaitSpeedUsageSchemaTest(t, ctx, started)
	waiter := &speedUsageSchemaWaitContext{Context: ctx, waiting: make(chan struct{})}
	result := make(chan speedUsageSchemaReadResult, 1)
	go func() {
		available, err := cache.available(waiter, db, func(context.Context) (bool, error) { return true, nil })
		result <- speedUsageSchemaReadResult{available, err}
	}()
	awaitSpeedUsageSchemaTest(t, ctx, waiter.waiting)
	cancelLeader()
	require.ErrorIs(t, awaitSpeedUsageSchemaTest(t, ctx, leaderErr), context.Canceled)
	got := awaitSpeedUsageSchemaTest(t, ctx, result)
	require.NoError(t, got.err)
	require.True(t, got.available)
}

func TestSpeedUsageSchemaInvalidationDiscardsInFlightResult(t *testing.T) {
	cache := newSpeedUsageSchemaCache()
	db := new(gorm.DB)
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	var calls atomic.Int64
	started, release := make(chan struct{}), make(chan struct{})
	result := make(chan speedUsageSchemaReadResult, 1)
	go func() {
		available, err := cache.available(ctx, db, func(probeCtx context.Context) (bool, error) {
			if calls.Add(1) > 1 {
				return true, nil
			}
			close(started)
			select {
			case <-release:
				return false, nil
			case <-probeCtx.Done():
				return false, probeCtx.Err()
			}
		})
		result <- speedUsageSchemaReadResult{available, err}
	}()
	awaitSpeedUsageSchemaTest(t, ctx, started)
	cache.invalidate(db)
	close(release)
	got := awaitSpeedUsageSchemaTest(t, ctx, result)
	require.NoError(t, got.err)
	require.True(t, got.available)
	require.EqualValues(t, 2, calls.Load())
	require.True(t, cache.entries[db].available)
}

func TestSpeedUsageSchemaDoesNotCacheErrorsAndKeepsTTLs(t *testing.T) {
	cache := newSpeedUsageSchemaCache()
	db := new(gorm.DB)
	readErr := errors.New("synthetic schema read failure")
	_, err := cache.available(t.Context(), db, func(context.Context) (bool, error) { return false, readErr })
	require.ErrorIs(t, err, readErr)
	require.NotContains(t, cache.entries, db)

	before := time.Now()
	available, err := cache.available(t.Context(), db, func(context.Context) (bool, error) { return false, nil })
	require.NoError(t, err)
	require.False(t, available)
	entry := cache.entries[db]
	require.False(t, entry.expires.Before(before.Add(2*time.Second)))
	require.False(t, entry.expires.After(time.Now().Add(2*time.Second)))
	entry.expires = time.Time{} // Force expiry without waiting for a wall-clock timer.
	cache.entries[db] = entry

	before = time.Now()
	available, err = cache.available(t.Context(), db, func(context.Context) (bool, error) { return true, nil })
	require.NoError(t, err)
	require.True(t, available)
	require.False(t, cache.entries[db].expires.Before(before.Add(30*time.Second)))
	require.False(t, cache.entries[db].expires.After(time.Now().Add(30*time.Second)))
}
