package model

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func selectedWalletGateCounts(g *selectedWalletTransactionGate, userID int) (users, references, active int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	users = len(g.users)
	if queue := g.users[userID]; queue != nil {
		references, active = queue.refs, len(queue.slots)
	}
	return
}

func TestSelectedWalletTransactionGateCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var gate selectedWalletTransactionGate
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var releases []func()
		defer func() {
			for _, release := range releases {
				release()
			}
		}()
		for range selectedWalletTransactionLimit {
			release, err := gate.acquire(ctx, 7)
			require.NoError(t, err)
			releases = append(releases, release)
		}
		entered := make(chan func(), 2)
		for range 2 {
			go func() {
				release, err := gate.acquire(ctx, 7)
				if err == nil {
					entered <- release
				}
			}()
		}
		synctest.Wait()
		users, refs, active := selectedWalletGateCounts(&gate, 7)
		require.Equal(t, 1, users)
		require.Equal(t, 6, refs)
		require.Equal(t, 4, active)
		require.Empty(t, entered)

		// Exact user IDs are independent even when their low bits coincide.
		other, err := gate.acquire(ctx, 7+(1<<20))
		require.NoError(t, err)
		other()
		releases[0]()
		synctest.Wait()
		require.Len(t, entered, 1, "one released slot admits only one waiter")
		releases = append(releases, <-entered)
		releases[1]()
		synctest.Wait()
		require.Len(t, entered, 1)
		releases = append(releases, <-entered)
		for _, release := range releases {
			release()
		}
		users, refs, active = selectedWalletGateCounts(&gate, 7)
		assert.Zero(t, users)
		assert.Zero(t, refs)
		assert.Zero(t, active)
	})
}

func TestSelectedWalletTransactionGateCancellation(t *testing.T) {
	for _, expired := range []bool{false, true} {
		name := "cancel"
		if expired {
			name = "original_deadline"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var gate selectedWalletTransactionGate
				var held []func()
				defer func() {
					for _, release := range held {
						release()
					}
				}()
				for range selectedWalletTransactionLimit {
					release, err := gate.acquire(t.Context(), 7)
					require.NoError(t, err)
					held = append(held, release)
				}
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				finished := make(chan error, 1)
				go func() {
					release, err := gate.acquire(ctx, 7)
					if release != nil {
						release()
					}
					finished <- err
				}()
				synctest.Wait()
				_, refs, _ := selectedWalletGateCounts(&gate, 7)
				require.Equal(t, 5, refs)
				want := context.Canceled
				if expired {
					want = context.DeadlineExceeded
					time.Sleep(time.Second)
				} else {
					cancel()
				}
				synctest.Wait()
				require.ErrorIs(t, <-finished, want)
				_, refs, active := selectedWalletGateCounts(&gate, 7)
				assert.Equal(t, 4, refs)
				assert.Equal(t, 4, active)
				for _, release := range held {
					release()
				}
				users, _, _ := selectedWalletGateCounts(&gate, 7)
				assert.Zero(t, users)
			})
		})
	}
	t.Run("already_canceled_even_with_free_slot", func(t *testing.T) {
		var gate selectedWalletTransactionGate
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		release, err := gate.acquire(ctx, 7)
		require.ErrorIs(t, err, context.Canceled)
		require.Nil(t, release)
		users, _, _ := selectedWalletGateCounts(&gate, 7)
		assert.Zero(t, users)
	})
}

// Cancel precisely on the post-acquire check: the initial check and Done
// selection see a live context, then cancellation races with the acquired slot.
type selectedWalletCancelAfterAcquireContext struct {
	context.Context
	cancel context.CancelFunc
	checks int
}

func (c *selectedWalletCancelAfterAcquireContext) Err() error {
	c.checks++
	if c.checks == 2 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestSelectedWalletTransactionGateChecksAcquiredContext(t *testing.T) {
	var gate selectedWalletTransactionGate
	base, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &selectedWalletCancelAfterAcquireContext{Context: base, cancel: cancel}
	release, err := gate.acquire(ctx, 7)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, release)
	require.Equal(t, 2, ctx.checks)
	users, _, _ := selectedWalletGateCounts(&gate, 7)
	assert.Zero(t, users, "the canceled acquisition must release both slot and reference")
}

func TestSelectedWalletTransactionGateDuplicateRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var gate selectedWalletTransactionGate
		oldRelease, err := gate.acquire(t.Context(), 7)
		require.NoError(t, err)
		oldRelease()
		var held []func()
		defer func() {
			for _, release := range held {
				release()
			}
		}()
		for range selectedWalletTransactionLimit {
			release, err := gate.acquire(t.Context(), 7)
			require.NoError(t, err)
			held = append(held, release)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		finished := make(chan error, 1)
		go func() {
			release, err := gate.acquire(ctx, 7)
			if release != nil {
				release()
			}
			finished <- err
		}()
		synctest.Wait()
		oldRelease()
		oldRelease()
		synctest.Wait()
		require.Empty(t, finished, "an old release cannot take a newly created queue's slot")
		_, refs, active := selectedWalletGateCounts(&gate, 7)
		require.Equal(t, 5, refs)
		require.Equal(t, 4, active)
		cancel()
		synctest.Wait()
		require.ErrorIs(t, <-finished, context.Canceled)
		for _, release := range held {
			release()
		}
		users, _, _ := selectedWalletGateCounts(&gate, 7)
		assert.Zero(t, users)
	})
}
