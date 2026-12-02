//go:build enterprise_lane_lab

package model

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A concurrent reader represents a dispatch that has validated the lane but
// has not committed its request grant yet. Dispatches may coexist; money and
// lifecycle writers must still wait. This test fails with the old UPDATE lock.
func TestEnterpriseLaneDispatchSharedFencePostgres(t *testing.T) {
	id := enterpriseLaneFixture(t)
	_, err := CreateEnterpriseLane(t.Context(), DB, id, 100, 100)
	require.NoError(t, err)
	requestID := id.LaneID + "-dispatch"
	_, err = ReserveEnterpriseLane(t.Context(), DB, id, requestID, 10)
	require.NoError(t, err)
	reader := DB.Begin()
	require.NoError(t, reader.Error)
	t.Cleanup(func() { _ = reader.Rollback().Error })
	var lane EnterpriseLane
	require.NoError(t, reader.Clauses(clause.Locking{Strength: "SHARE"}).Where("lane_key = ?", id.laneKey()).Take(&lane).Error)
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	request, err := MarkEnterpriseLaneDispatched(ctx, DB, id, requestID)
	require.NoError(t, err, "independent read-only dispatch must not wait for another SHARE holder")
	require.Equal(t, EnterpriseLaneDispatch, request.State)
	for _, operation := range []struct {
		name string
		run  func(context.Context) error
	}{
		{"stop", func(ctx context.Context) error {
			_, err := StopEnterpriseLane(ctx, DB, id)
			return err
		}},
		{"reserve", func(ctx context.Context) error {
			_, err := ReserveEnterpriseLane(ctx, DB, id, id.LaneID+"-blocked", 10)
			return err
		}},
	} {
		t.Run(operation.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			require.Error(t, operation.run(ctx), "SHARE must fence lane mutations until commit")
		})
	}
	require.NoError(t, reader.Commit().Error)
	_, err = StopEnterpriseLane(t.Context(), DB, id)
	require.NoError(t, err)
	_, err = MarkEnterpriseLaneDispatched(t.Context(), DB, id, requestID)
	require.ErrorIs(t, err, ErrEnterpriseLaneState, "a committed grant cannot be replayed")
	lane = readLabLane(t, id)
	assert.Equal(t, 10, lane.Held)
	assert.Equal(t, 1, lane.OpenRequests)
	assert.Zero(t, lane.Spent)
}

func TestEnterpriseLaneDispatchStopCancellationAndSingleClaimPostgres(t *testing.T) {
	id := enterpriseLaneFixture(t)
	_, err := CreateEnterpriseLane(t.Context(), DB, id, 100, 100)
	require.NoError(t, err)
	stoppedID, racedID := id.LaneID+"-stopped", id.LaneID+"-raced"
	for _, requestID := range []string{stoppedID, racedID} {
		_, err = ReserveEnterpriseLane(t.Context(), DB, id, requestID, 10)
		require.NoError(t, err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = MarkEnterpriseLaneDispatched(cancelled, DB, id, racedID)
	require.Error(t, err)
	const callers = 12
	results := make(chan error, callers)
	start := make(chan struct{})
	for range callers {
		go func() {
			<-start
			_, err := MarkEnterpriseLaneDispatched(t.Context(), DB, id, racedID)
			results <- err
		}()
	}
	close(start)
	winners := 0
	for range callers {
		err := <-results
		if err == nil {
			winners++
		} else {
			assert.ErrorIs(t, err, ErrEnterpriseLaneState)
		}
	}
	require.Equal(t, 1, winners)
	_, err = MarkEnterpriseLaneDeliveryUnknown(t.Context(), DB, id, racedID)
	require.NoError(t, err)
	_, err = RefundEnterpriseLane(t.Context(), DB, id, racedID)
	require.ErrorIs(t, err, ErrEnterpriseLaneState)
	_, err = MarkEnterpriseLaneDispatched(t.Context(), DB, id, racedID)
	require.ErrorIs(t, err, ErrEnterpriseLaneState, "unknown dispatch never grants a retry")
	writer := DB.Begin()
	require.NoError(t, writer.Error)
	t.Cleanup(func() { _ = writer.Rollback().Error })
	lane, err := lockEnterpriseLane(writer, id)
	require.NoError(t, err)
	lane.State = EnterpriseLaneStopped
	require.NoError(t, saveEnterpriseLane(writer, lane))
	ctx, stopWaiting := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stopWaiting()
	_, err = MarkEnterpriseLaneDispatched(ctx, DB, id, stoppedID)
	require.Error(t, err, "uncommitted stop must fence a dispatch")
	require.NoError(t, writer.Commit().Error)
	_, err = MarkEnterpriseLaneDispatched(t.Context(), DB, id, stoppedID)
	require.ErrorIs(t, err, ErrEnterpriseLaneState)
	_, err = RefundEnterpriseLane(t.Context(), DB, id, stoppedID)
	require.NoError(t, err, "cancelled/never-dispatched request remains refundable")
	lane = readLabLane(t, id)
	assert.Equal(t, 10, lane.Held, "only the unknown request remains held")
	assert.Equal(t, 1, lane.OpenRequests)
	assert.Zero(t, lane.Spent)
}

func TestEnterpriseLaneDispatchCommitFenceAndLostAckPostgres(t *testing.T) {
	id := enterpriseLaneFixture(t)
	_, err := CreateEnterpriseLane(t.Context(), DB, id, 100, 100)
	require.NoError(t, err)
	rid := id.LaneID + "-commit"
	_, err = ReserveEnterpriseLane(t.Context(), DB, id, rid, 10)
	require.NoError(t, err)
	updated, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	const hook = "enterprise_dispatch_commit_fence"
	type pauseDispatchKey struct{}
	require.NoError(t, DB.Callback().Update().After("gorm:update").Register(hook, func(tx *gorm.DB) {
		if tx.Error == nil && tx.Statement.Table == "enterprise_lane_requests" && tx.Statement.Context.Value(pauseDispatchKey{}) == true {
			close(updated)
			<-release
		}
	}))
	t.Cleanup(func() { require.NoError(t, DB.Callback().Update().Remove(hook)) })
	result := make(chan error, 1)
	go func() {
		_, err := MarkEnterpriseLaneDispatched(context.WithValue(t.Context(), pauseDispatchKey{}, true), DB, id, rid)
		result <- err
	}()
	select {
	case <-updated:
	case err := <-result:
		t.Fatalf("dispatch did not reach commit barrier: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("dispatch commit barrier timed out")
	}
	stopCtx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err = StopEnterpriseLane(stopCtx, DB, id)
	require.Error(t, err, "stop must wait for the actual dispatch transaction, not just its read")
	unblock()
	require.NoError(t, <-result)
	stopCtx, cancel = context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_, err = StopEnterpriseLane(stopCtx, DB, id)
	require.NoError(t, err, "stop must make progress after the dispatch commits")

	id.Epoch++
	_, err = CreateEnterpriseLane(t.Context(), DB, id, 100, 100)
	require.NoError(t, err)
	rid = id.LaneID + "-ack"
	_, err = ReserveEnterpriseLane(t.Context(), DB, id, rid, 10)
	require.NoError(t, err)
	sqlDB, err := DB.DB()
	require.NoError(t, err)
	lost := DB.Session(&gorm.Session{NewDB: true, Context: t.Context()})
	lost.Statement.ConnPool = loseQuotaCommitAck{sqlDB}
	request, err := MarkEnterpriseLaneDispatched(t.Context(), lost, id, rid)
	require.ErrorContains(t, err, "synthetic lost acknowledgment")
	require.Zero(t, request, "unknown commit acknowledgement is not a dispatch grant")
	_, err = MarkEnterpriseLaneDispatched(t.Context(), DB, id, rid)
	require.ErrorIs(t, err, ErrEnterpriseLaneState, "lost ACK cannot grant another upstream request")
	_, err = RefundEnterpriseLane(t.Context(), DB, id, rid)
	require.ErrorIs(t, err, ErrEnterpriseLaneState, "lost ACK cannot release an in-flight hold")
	assert.Equal(t, 10, readLabLane(t, id).Held)
}

// Diagnostic microcomparison, not a relay throughput or whole-system latency
// claim. Both variants run the actual transaction and identical SQL except
// for the read-only lane lock. Separate request IDs avoid replaying grants.
func TestEnterpriseLaneDispatchLockComparisonPostgres(t *testing.T) {
	const samples, concurrency = 384, 8
	// AB/BA order reduces warm-cache/order bias; retain every result rather
	// than selecting the fastest run. Shared CI hosts can still be noisy.
	for order, shared := range []bool{false, true, true, false} {
		t.Run(fmt.Sprintf("order=%d/shared=%v", order, shared), func(t *testing.T) {
			id := enterpriseLaneFixture(t)
			_, err := CreateEnterpriseLane(t.Context(), DB, id, samples, samples)
			require.NoError(t, err)
			for i := range samples {
				_, err = ReserveEnterpriseLane(t.Context(), DB, id, fmt.Sprintf("%s-%d", id.LaneID, i), 1)
				require.NoError(t, err)
			}
			dispatch := MarkEnterpriseLaneDispatched
			if !shared {
				dispatch = func(ctx context.Context, db *gorm.DB, id EnterpriseLaneIdentity, requestID string) (EnterpriseLaneRequest, error) {
					return updateEnterpriseLaneRequest(ctx, db, id, requestID, enterpriseLaneTimingDispatch, func(tx *gorm.DB, request *EnterpriseLaneRequest) error {
						if request.State != EnterpriseLaneHeld {
							return ErrEnterpriseLaneState
						}
						lane, err := lockEnterpriseLane(tx, id)
						if err != nil {
							return err
						}
						if lane.State != EnterpriseLaneOpen {
							return ErrEnterpriseLaneState
						}
						request.State = EnterpriseLaneDispatch
						return saveEnterpriseLaneRequest(tx, *request)
					})
				}
			}
			var wg sync.WaitGroup
			durations := make([]time.Duration, samples)
			errorsByID := make([]error, samples)
			started := time.Now()
			for worker := range concurrency {
				wg.Go(func() {
					for i := worker; i < samples; i += concurrency {
						start := time.Now()
						_, err := dispatch(t.Context(), DB, id, fmt.Sprintf("%s-%d", id.LaneID, i))
						durations[i], errorsByID[i] = time.Since(start), err
					}
				})
			}
			wg.Wait()
			elapsed := time.Since(started)
			require.NoError(t, errors.Join(errorsByID...))
			sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
			t.Logf("dispatch_lock shared=%v requests=%d concurrency=%d elapsed=%s throughput=%.1f/s p95=%s p99=%s", shared, samples, concurrency, elapsed, float64(samples)/elapsed.Seconds(), durations[(samples*95-1)/100], durations[(samples*99-1)/100])
			lane := readLabLane(t, id)
			assert.Equal(t, samples, lane.Held)
			assert.Equal(t, samples, lane.OpenRequests)
			assert.Zero(t, lane.Spent)
		})
	}
}
