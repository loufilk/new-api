package refunddrain

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQueuedRefundRemainsOwnedAfterProducerReturns(t *testing.T) {
	owner := New()
	var queued func()
	calls := 0
	require.True(t, owner.Submit(func(fn func()) { queued = fn }, func() { calls++ }))
	owner.Seal()
	owner.Seal()
	require.False(t, owner.Submit(func(fn func()) { t.Fatal("late work reached executor") }, func() {}))
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	cancel()
	require.ErrorIs(t, owner.Wait(ctx), context.Canceled)
	assert.Zero(t, calls)
	require.NotNil(t, queued)
	queued()
	assert.Equal(t, 1, calls)
	// A completed drain wins even when this caller's deadline is already done.
	require.NoError(t, owner.Wait(ctx))
	require.NoError(t, owner.Wait(ctx))
}

func TestRefundDrainWaitDoesNotCancelAcceptedWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := New()
		entered, release := make(chan struct{}), make(chan struct{})
		finished := make(chan struct{})
		require.True(t, owner.Submit(func(fn func()) { go fn() }, func() {
			close(entered)
			<-release
			close(finished)
		}))
		<-entered
		owner.Seal()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		require.ErrorIs(t, owner.Wait(ctx), context.DeadlineExceeded)
		select {
		case <-finished:
			t.Fatal("waiting timeout canceled the accepted refund")
		default:
		}
		close(release)
		synctest.Wait()
		next, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		require.NoError(t, owner.Wait(next))
	})
}

func TestRefundPanicPreservesPoolHandlerAndFailsDrain(t *testing.T) {
	owner := New()
	var queued func()
	require.True(t, owner.Submit(func(fn func()) { queued = fn }, func() { panic("synthetic") }))
	owner.Seal()
	assert.Panics(t, queued, "the original executor must still observe the panic")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.ErrorIs(t, owner.Wait(ctx), ErrUncleanWork)
	require.ErrorIs(t, owner.Wait(ctx), ErrUncleanWork)
}

func TestExecutorPanicNeverProvesUnsentOrCompletesEarly(t *testing.T) {
	for _, enqueue := range []bool{false, true} {
		t.Run(map[bool]string{false: "not-known-queued", true: "queued-before-panic"}[enqueue], func(t *testing.T) {
			owner := New()
			var queued func()
			calls := 0
			assert.Panics(t, func() {
				owner.Submit(func(fn func()) {
					if enqueue {
						queued = fn
					}
					panic("synthetic")
				}, func() { calls++ })
			})
			owner.Seal()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			cancel()
			require.ErrorIs(t, owner.Wait(ctx), context.Canceled)
			assert.Zero(t, calls)
			if queued != nil {
				queued()
				assert.Equal(t, 1, calls)
				require.ErrorIs(t, owner.Wait(ctx), ErrUncleanWork)
			}
		})
	}
}

func TestInlineCallbackCannotDrainBeforeExecutorReturns(t *testing.T) {
	owner := New()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	cancel()
	require.True(t, owner.Submit(func(fn func()) {
		fn()
		owner.Seal()
		require.ErrorIs(t, owner.Wait(ctx), context.Canceled)
	}, func() {}))
	require.NoError(t, owner.Wait(ctx))
}

func TestRefundDrainRejectsUnboundedOrInvalidWait(t *testing.T) {
	owner := New()
	owner.Seal()
	require.ErrorIs(t, owner.Wait(context.Background()), ErrUnboundedWait)
	require.ErrorIs(t, owner.Wait(nil), ErrUnboundedWait)
	var missing *Tracker
	require.False(t, missing.Submit(func(fn func()) { fn() }, func() {}))
	missing.Seal()
	require.ErrorIs(t, missing.Wait(context.Background()), ErrUninitialized)
	var zero Tracker
	require.False(t, zero.Submit(func(fn func()) { fn() }, func() {}))
	zero.Seal()
	require.ErrorIs(t, zero.Wait(context.Background()), ErrUninitialized)
}

func TestInvalidRefundDrainContextDoesNotSealAdmission(t *testing.T) {
	owner := New()
	for _, ctx := range []context.Context{nil, context.Background()} {
		require.ErrorIs(t, owner.Drain(ctx), ErrUnboundedWait)
		require.True(t, owner.Submit(func(work func()) { work() }, func() {}))
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, owner.Drain(ctx))
	require.False(t, owner.Submit(func(work func()) { work() }, func() {}))
}
