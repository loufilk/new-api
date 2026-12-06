package service

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestManagedTaskHeartbeatCancelsRenewalAfterHandlerAndStillJoins(t *testing.T) {
	for _, force := range []bool{false, true} {
		name := "handler-finished"
		if force {
			name = "forced-work-cancellation"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				work, cancelWork := context.WithCancel(context.Background())
				defer cancelWork()
				ticks := make(chan time.Time, 1)
				renewEntered, renewCancelled, releaseRenewal := make(chan struct{}), make(chan struct{}), make(chan struct{})
				handlerEntered, finishHandler, handlerReturned := make(chan struct{}), make(chan struct{}), make(chan struct{})
				handlerFinished := make(chan error, 1)
				joined := make(chan struct{})
				go func() {
					defer close(joined)
					runManagedTaskLeaseHeartbeat(work, ticks, func(ctx context.Context) error {
						close(renewEntered)
						<-ctx.Done()
						close(renewCancelled)
						// Cancellation is not proof the UPDATE or its reply
						// completed. Do not let the owner report a join yet.
						<-releaseRenewal
						return ctx.Err()
					}, func(ctx context.Context) {
						defer close(handlerReturned)
						close(handlerEntered)
						if force {
							<-ctx.Done()
						} else {
							<-finishHandler
						}
						handlerFinished <- ctx.Err()
					})
				}()
				<-handlerEntered
				ticks <- time.Now()
				<-renewEntered
				if force {
					cancelWork()
				} else {
					close(finishHandler)
				}
				<-handlerReturned
				<-renewCancelled
				select {
				case <-joined:
					t.Error("cancelled renewal was treated as joined while its outcome was still pending")
				default:
				}
				close(releaseRenewal)
				<-joined
				if force {
					require.ErrorIs(t, <-handlerFinished, context.Canceled)
				} else {
					require.NoError(t, <-handlerFinished, "handler finalization must retain healthy work context")
				}
			})
		})
	}
}

func TestManagedTaskHeartbeatRenewalFailureCancelsWithoutRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ticks := make(chan time.Time, 2)
		ticks <- time.Now()
		ticks <- time.Now()
		renewals := 0
		runManagedTaskLeaseHeartbeat(context.Background(), ticks, func(context.Context) error {
			renewals++
			return errors.New("synthetic unknown lease update outcome")
		}, func(ctx context.Context) {
			<-ctx.Done()
		})
		require.Equal(t, 1, renewals)
	})
}

func TestManagedTaskHeartbeatDoesNotRenewAfterWorkCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ticks := make(chan time.Time, 1)
	ticks <- time.Now()
	calls := 0
	runManagedTaskLeaseHeartbeat(ctx, ticks, func(context.Context) error {
		calls++
		return nil
	}, func(work context.Context) {
		require.ErrorIs(t, work.Err(), context.Canceled)
	})
	require.Zero(t, calls)
}
