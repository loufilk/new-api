package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fundedLaneHintResult struct {
	grants []model.FundedLaneV1GrantSnapshot
	err    error
}

func TestFundedLaneGrantHints(t *testing.T) {
	t.Run("concurrent_refresh_is_shared_and_expired_hints_are_not_returned", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &fundedLaneService{}
			first := []model.FundedLaneV1GrantSnapshot{{Grant: model.PaidLaneV1GrantRef{LaneID: "first"}, Committed: true}}
			second := []model.FundedLaneV1GrantSnapshot{{Grant: model.PaidLaneV1GrantRef{LaneID: "second"}, Committed: true}}
			release := make(chan struct{})
			var calls atomic.Int32
			load := func(context.Context, int, int, string) ([]model.FundedLaneV1GrantSnapshot, error) {
				call := calls.Add(1)
				<-release
				if call == 1 {
					return first, nil
				}
				return second, nil
			}
			results := make(chan fundedLaneHintResult, 3)
			for range 3 {
				go func() {
					grants, err := s.loadGrantHints(t.Context(), 1, 2, "original", load)
					results <- fundedLaneHintResult{grants, err}
				}()
			}
			synctest.Wait()
			assert.EqualValues(t, 1, calls.Load())
			assert.Empty(t, results)
			close(release)
			synctest.Wait()
			for range 3 {
				result := <-results
				require.NoError(t, result.err)
				assert.Equal(t, first, result.grants)
			}
			cached, err := s.loadGrantHints(t.Context(), 1, 2, "original", load)
			require.NoError(t, err)
			assert.Equal(t, first, cached)
			assert.EqualValues(t, 1, calls.Load())
			// The synctest clock advances without a wall-clock sleep.
			time.Sleep(time.Second)
			fresh, err := s.loadGrantHints(t.Context(), 1, 2, "original", load)
			require.NoError(t, err)
			assert.Equal(t, second, fresh)
			assert.EqualValues(t, 2, calls.Load())
		})
	})

	t.Run("cancelled_waiter_does_not_cancel_the_loader_or_other_waiters", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &fundedLaneService{}
			want := []model.FundedLaneV1GrantSnapshot{{Committed: true}}
			release := make(chan struct{})
			var calls atomic.Int32
			load := func(ctx context.Context, _, _ int, _ string) ([]model.FundedLaneV1GrantSnapshot, error) {
				calls.Add(1)
				select {
				case <-release:
					return want, nil
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			results := make(chan fundedLaneHintResult, 2)
			go func() {
				grants, err := s.loadGrantHints(t.Context(), 1, 2, "original", load)
				results <- fundedLaneHintResult{grants, err}
			}()
			synctest.Wait()
			waiter, cancel := context.WithCancel(t.Context())
			defer cancel()
			cancelled := make(chan error, 1)
			go func() {
				_, err := s.loadGrantHints(waiter, 1, 2, "original", load)
				cancelled <- err
			}()
			go func() {
				grants, err := s.loadGrantHints(t.Context(), 1, 2, "original", load)
				results <- fundedLaneHintResult{grants, err}
			}()
			synctest.Wait()
			cancel()
			synctest.Wait()
			require.ErrorIs(t, <-cancelled, context.Canceled)
			assert.Empty(t, results)
			assert.EqualValues(t, 1, calls.Load())
			close(release)
			synctest.Wait()
			for range 2 {
				result := <-results
				require.NoError(t, result.err)
				assert.Equal(t, want, result.grants)
			}
			_, err := s.loadGrantHints(waiter, 1, 2, "original", load)
			require.ErrorIs(t, err, context.Canceled)
			assert.EqualValues(t, 1, calls.Load())
		})
	})

	t.Run("failed_refresh_is_shared_without_retry_or_expired_fallback", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &fundedLaneService{}
			old := []model.FundedLaneV1GrantSnapshot{{Grant: model.PaidLaneV1GrantRef{LaneID: "old"}, Committed: true}}
			initial := func(context.Context, int, int, string) ([]model.FundedLaneV1GrantSnapshot, error) { return old, nil }
			_, err := s.loadGrantHints(t.Context(), 1, 2, "original", initial)
			require.NoError(t, err)
			time.Sleep(time.Second)
			failure := errors.New("grant read failed")
			release := make(chan struct{})
			var calls atomic.Int32
			load := func(context.Context, int, int, string) ([]model.FundedLaneV1GrantSnapshot, error) {
				calls.Add(1)
				<-release
				return old, failure
			}
			results := make(chan fundedLaneHintResult, 3)
			for range 3 {
				go func() {
					grants, err := s.loadGrantHints(t.Context(), 1, 2, "original", load)
					results <- fundedLaneHintResult{grants, err}
				}()
			}
			synctest.Wait()
			assert.EqualValues(t, 1, calls.Load())
			assert.Empty(t, results)
			close(release)
			synctest.Wait()
			for range 3 {
				result := <-results
				require.ErrorIs(t, result.err, failure)
				assert.Nil(t, result.grants)
			}
			fresh := []model.FundedLaneV1GrantSnapshot{{Grant: model.PaidLaneV1GrantRef{LaneID: "fresh"}, Committed: true}}
			retry := func(context.Context, int, int, string) ([]model.FundedLaneV1GrantSnapshot, error) {
				calls.Add(1)
				return fresh, nil
			}
			grants, err := s.loadGrantHints(t.Context(), 1, 2, "original", retry)
			require.NoError(t, err)
			assert.Equal(t, fresh, grants)
			assert.EqualValues(t, 2, calls.Load())
		})
	})

	t.Run("leader_cancellation_finishes_waiters_and_allows_a_later_fresh_read", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &fundedLaneService{}
			leader, cancel := context.WithCancel(t.Context())
			defer cancel()
			var calls atomic.Int32
			load := func(ctx context.Context, _, _ int, _ string) ([]model.FundedLaneV1GrantSnapshot, error) {
				calls.Add(1)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			results := make(chan fundedLaneHintResult, 2)
			go func() {
				grants, err := s.loadGrantHints(leader, 1, 2, "original", load)
				results <- fundedLaneHintResult{grants, err}
			}()
			synctest.Wait()
			go func() {
				grants, err := s.loadGrantHints(t.Context(), 1, 2, "original", load)
				results <- fundedLaneHintResult{grants, err}
			}()
			synctest.Wait()
			cancel()
			synctest.Wait()
			for range 2 {
				result := <-results
				require.ErrorIs(t, result.err, context.Canceled)
				assert.Nil(t, result.grants)
			}
			retry := func(context.Context, int, int, string) ([]model.FundedLaneV1GrantSnapshot, error) {
				calls.Add(1)
				return []model.FundedLaneV1GrantSnapshot{{Committed: true}}, nil
			}
			grants, err := s.loadGrantHints(t.Context(), 1, 2, "original", retry)
			require.NoError(t, err)
			require.Len(t, grants, 1)
			assert.True(t, grants[0].Committed)
			assert.EqualValues(t, 2, calls.Load())
		})
	})

	t.Run("different_users_tokens_and_fingerprints_refresh_independently", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &fundedLaneService{}
			release := make(chan struct{})
			var calls atomic.Int32
			load := func(_ context.Context, userID, tokenID int, fingerprint string) ([]model.FundedLaneV1GrantSnapshot, error) {
				calls.Add(1)
				if userID == 1 && tokenID == 2 && fingerprint == "original" {
					<-release
				}
				return []model.FundedLaneV1GrantSnapshot{{Grant: model.PaidLaneV1GrantRef{
					UserID: userID, TokenID: tokenID, TokenFingerprint: fingerprint}, Committed: true}}, nil
			}
			first := make(chan fundedLaneHintResult, 1)
			go func() {
				grants, err := s.loadGrantHints(t.Context(), 1, 2, "original", load)
				first <- fundedLaneHintResult{grants, err}
			}()
			synctest.Wait()
			for _, ref := range []model.PaidLaneV1GrantRef{
				{UserID: 3, TokenID: 2, TokenFingerprint: "original"},
				{UserID: 1, TokenID: 4, TokenFingerprint: "original"},
				{UserID: 1, TokenID: 2, TokenFingerprint: "replacement"},
			} {
				grants, err := s.loadGrantHints(t.Context(), ref.UserID, ref.TokenID, ref.TokenFingerprint, load)
				require.NoError(t, err)
				require.Len(t, grants, 1)
				assert.Equal(t, ref, grants[0].Grant)
			}
			assert.EqualValues(t, 4, calls.Load())
			assert.Empty(t, first)
			close(release)
			synctest.Wait()
			result := <-first
			require.NoError(t, result.err)
			require.Len(t, result.grants, 1)
			assert.Equal(t, "original", result.grants[0].Grant.TokenFingerprint)
		})
	})

	t.Run("leader_panic_does_not_leave_a_stuck_refresh", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &fundedLaneService{}
			release := make(chan struct{})
			panicValue := errors.New("grant loader panic")
			load := func(context.Context, int, int, string) ([]model.FundedLaneV1GrantSnapshot, error) {
				<-release
				panic(panicValue)
			}
			panicked := make(chan any, 1)
			go func() {
				defer func() { panicked <- recover() }()
				_, _ = s.loadGrantHints(t.Context(), 1, 2, "original", load)
			}()
			synctest.Wait()
			waiting := make(chan error, 1)
			go func() {
				_, err := s.loadGrantHints(t.Context(), 1, 2, "original", load)
				waiting <- err
			}()
			synctest.Wait()
			close(release)
			synctest.Wait()
			assert.Same(t, panicValue, <-panicked)
			require.ErrorIs(t, <-waiting, model.ErrFundedLaneV1Unavailable)
			retry := func(context.Context, int, int, string) ([]model.FundedLaneV1GrantSnapshot, error) {
				return []model.FundedLaneV1GrantSnapshot{{Committed: true}}, nil
			}
			grants, err := s.loadGrantHints(t.Context(), 1, 2, "original", retry)
			require.NoError(t, err)
			require.Len(t, grants, 1)
		})
	})
}
