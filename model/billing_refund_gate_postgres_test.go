package model

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBillingRefundWalletGatePostgres(t *testing.T) {
	admin, runtime, role := selectedWalletGatePGFixture(t)
	hot, policy := initialWalletPGSeed(t, admin)
	ordinary, ordinaryPolicy := initialWalletPGSeed(t, admin)
	owners := make([]BillingFinalization, 8)
	for i := range owners {
		authorization := hot
		authorization.RequestID = fmt.Sprintf("refund-gate-%d-%d", hot.UserID, i)
		result, err := ReserveInitialWalletWithAccountAdmission(t.Context(), authorization, 37, policy, []string{"reward", "paid"}, false)
		require.NoError(t, err)
		require.True(t, result.Attempt.Applied)
		owners[i] = result.Receipt
	}
	for _, owner := range owners[4:7] {
		ready, err := RequestBillingRefund(t.Context(), owner)
		require.NoError(t, err)
		require.Equal(t, BillingRefundReady, ready.State)
	}
	before := initialWalletPGState(t, admin, hot)
	pool, err := runtime.DB()
	require.NoError(t, err)
	beforeWaits := pool.Stats().WaitCount
	blocker := admin.WithContext(t.Context()).Begin()
	require.NoError(t, blocker.Error)
	readCtx, cancelRead := context.WithCancel(t.Context())
	refundCtx, cancelRefund := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	t.Cleanup(func() {
		cancelRead()
		cancelRefund()
		_ = blocker.Rollback().Error
		workers.Wait()
	})
	require.NoError(t, blocker.Exec("SELECT id FROM public.users WHERE id=? FOR UPDATE", hot.UserID).Error)
	readResults := make(chan error, 4)
	for _, owner := range owners[:4] {
		workers.Add(1)
		go func() {
			defer workers.Done()
			_, err := ReadBillingReservation(readCtx, owner)
			readResults <- err
		}()
	}
	type backend struct {
		PID   int `gorm:"column:pid"`
		Query string
	}
	var blocked []backend
	observe := func() bool {
		blocked = nil
		return admin.Raw(`SELECT pid,query FROM pg_catalog.pg_stat_activity
 WHERE usename=? AND datname=current_database() AND wait_event_type='Lock'
 AND query LIKE '%users%' AND query LIKE '%FOR UPDATE%' ORDER BY pid`, role).Scan(&blocked).Error == nil && len(blocked) == 4
	}
	require.Eventually(t, observe, 5*time.Second, 5*time.Millisecond)
	seen := make(map[int]bool)
	for _, row := range blocked {
		require.Positive(t, row.PID)
		require.False(t, seen[row.PID])
		seen[row.PID] = true
	}
	type refundResult struct {
		applied bool
		err     error
	}
	refundResults := make(chan refundResult, 3)
	for _, owner := range owners[4:7] {
		workers.Add(1)
		go func() {
			defer workers.Done()
			applied, err := ApplyBillingRefund(refundCtx, owner.RequestID)
			refundResults <- refundResult{applied: applied, err: err}
		}()
	}
	require.Eventually(t, func() bool {
		_, refs, active := selectedWalletGateCounts(&selectedWalletTransactions, hot.UserID)
		return refs == 7 && active == 4 && pool.Stats().InUse == 4
	}, 5*time.Second, 5*time.Millisecond)
	require.True(t, observe(), "only the original four readbacks may wait for the hot user in PG")
	controlCtx, cancelControl := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancelControl()
	control, err := ReserveInitialWalletWithAccountAdmission(controlCtx, ordinary, 1, ordinaryPolicy, []string{"reward", "paid"}, false)
	require.NoError(t, err)
	require.True(t, control.Attempt.Applied)
	ready, err := RequestBillingRefund(controlCtx, owners[7])
	require.NoError(t, err, "a new hot-owner unused intent keeps a connection even with four financial waiters")
	require.Equal(t, BillingRefundReady, ready.State)
	require.Equal(t, beforeWaits, pool.Stats().WaitCount)
	require.Equal(t, 4, pool.Stats().InUse)
	t.Logf("refund_readback_gate positive_unique_backend_pids=%v in_use=%d wait_count_before=%d after=%d local_refund_waiters=3 hot_intent=committed control_hold=committed",
		blocked, pool.Stats().InUse, beforeWaits, pool.Stats().WaitCount)
	cancelRefund()
	for range 3 {
		result := <-refundResults
		require.ErrorIs(t, result.err, context.Canceled)
		require.False(t, result.applied)
	}
	for i := range before.Owners {
		if before.Owners[i].RequestID == owners[7].RequestID {
			before.Owners[i].State = BillingRefundReady
			before.Owners[i].UpdatedAt = ready.UpdatedAt
		}
	}
	require.Equal(t, before, initialWalletPGState(t, admin, hot), "canceled local Apply waiters do not alter any money or original receipts")
	cancelRead()
	for range 4 {
		require.Error(t, <-readResults)
	}
	workers.Wait()
	require.NoError(t, blocker.Rollback().Error)
	require.Eventually(t, func() bool { return pool.Stats().InUse == 0 }, time.Second, 5*time.Millisecond)
	users, _, _ := selectedWalletGateCounts(&selectedWalletTransactions, hot.UserID)
	require.Zero(t, users)
	// Durable Ready owners are recovered through the same public worker entry,
	// and cancellation never needed a new reserve or a guessed balance.
	for _, owner := range owners {
		ready, err := RequestBillingRefund(t.Context(), owner)
		require.NoError(t, err)
		require.Equal(t, BillingRefundReady, ready.State)
		applied, err := ApplyBillingRefund(t.Context(), owner.RequestID)
		require.NoError(t, err)
		require.True(t, applied)
		applied, err = ApplyBillingRefund(t.Context(), owner.RequestID)
		require.NoError(t, err)
		require.False(t, applied)
	}
	after := initialWalletPGState(t, admin, hot)
	require.Equal(t, 1000, after.User.Quota)
	require.Equal(t, 1000, after.Key.RemainQuota)
	require.Zero(t, after.Key.UsedQuota)
	require.Len(t, after.Ledger, 16)
	for _, owner := range after.Owners {
		require.Equal(t, BillingRefunded, owner.State)
	}
	users, _, _ = selectedWalletGateCounts(&selectedWalletTransactions, hot.UserID)
	require.Zero(t, users)
}

func TestBillingRefundQueuedAuthorizationPostgres(t *testing.T) {
	admin, _, _ := selectedWalletGatePGFixture(t)
	for _, mode := range []string{"held_becomes_ready_and_key_is_revoked", "original_fingerprint_changes", "measured_intent_wins"} {
		t.Run(mode, func(t *testing.T) {
			held, _ := refundIntentPGHeld(t, admin)
			var slots []func()
			ctx, cancel := context.WithCancel(t.Context())
			var workers sync.WaitGroup
			t.Cleanup(func() {
				cancel()
				for _, release := range slots {
					release()
				}
				workers.Wait()
			})
			for range selectedWalletTransactionLimit {
				release, err := selectedWalletTransactions.acquire(t.Context(), held.UserID)
				require.NoError(t, err)
				slots = append(slots, release)
			}
			type result struct {
				applied bool
				err     error
			}
			done := make(chan result, 1)
			workers.Add(1)
			go func() {
				defer workers.Done()
				applied, err := ApplyBillingRefund(ctx, held.RequestID)
				done <- result{applied: applied, err: err}
			}()
			require.Eventually(t, func() bool {
				_, refs, active := selectedWalletGateCounts(&selectedWalletTransactions, held.UserID)
				return refs == 5 && active == 4
			}, 5*time.Second, 5*time.Millisecond)
			if mode == "measured_intent_wins" {
				require.NoError(t, RequestRecoverableBillingSettlement(t.Context(), held, 25,
					BillingSettlementRecovery{Version: 1, AccountOrder: []string{string(AccountPaid)}}))
			} else {
				ready, err := RequestBillingRefund(t.Context(), held)
				require.NoError(t, err)
				require.Equal(t, BillingRefundReady, ready.State)
				if mode == "original_fingerprint_changes" {
					require.NoError(t, admin.Model(&BillingFinalization{}).Where("request_id=?", held.RequestID).
						Update("token_fingerprint", strings.Repeat("a", 64)).Error)
				} else {
					require.NoError(t, admin.Model(&Token{}).Where("id=?", held.TokenID).Update("status", common.TokenStatusDisabled).Error)
				}
			}
			before := initialWalletPGState(t, admin, held)
			slots[0]()
			actual := <-done
			if mode == "held_becomes_ready_and_key_is_revoked" {
				require.NoError(t, actual.err)
				require.True(t, actual.applied, "state advancement is reread, never compared to a stale held snapshot")
				after := initialWalletPGState(t, admin, held)
				require.Equal(t, 1000, after.User.Quota)
				require.Equal(t, 1000, after.Key.RemainQuota)
				require.Equal(t, common.TokenStatusDisabled, after.Key.Status)
				require.Equal(t, BillingRefunded, after.Owners[0].State)
			} else {
				require.False(t, actual.applied)
				if mode == "original_fingerprint_changes" {
					requireRefundIssue(t, actual.err, "identity_mismatch")
				} else {
					require.ErrorIs(t, actual.err, ErrBillingFinalized)
				}
				require.Equal(t, before, initialWalletPGState(t, admin, held))
			}
			for _, release := range slots {
				release()
			}
			workers.Wait()
			users, _, _ := selectedWalletGateCounts(&selectedWalletTransactions, held.UserID)
			assert.Zero(t, users)
		})
	}
}
