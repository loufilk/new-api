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
	"gorm.io/gorm"
)

func TestUnsentReservationRefundPostgres(t *testing.T) {
	admin, _, _ := selectedWalletGatePGFixture(t)
	t.Run("invalid_acknowledged_input_preserves_the_current_owner", func(t *testing.T) {
		held, _ := refundIntentPGHeld(t, admin)
		before := initialWalletPGState(t, admin, held)
		for _, mode := range []string{"zero_hold", "nonwallet", "missing_key", "source_amount", "token_amount", "nonheld", "measured", "recovery"} {
			t.Run(mode, func(t *testing.T) {
				invalid := held
				switch mode {
				case "zero_hold":
					invalid.PreConsumed, invalid.SourceHeld, invalid.TokenHeld, invalid.Paid = 0, 0, 0, 0
				case "nonwallet":
					invalid.Source, invalid.SubscriptionID, invalid.SubscriptionPeriod, invalid.Paid = "subscription", 1, 1, 0
				case "missing_key":
					invalid.TokenID, invalid.TokenHeld, invalid.TokenFingerprint = 0, 0, ""
				case "source_amount":
					invalid.Paid++
					invalid.SourceHeld++
				case "token_amount":
					invalid.TokenHeld++
				case "nonheld":
					invalid.State = BillingDeliveryUnknown
				case "measured":
					invalid.ActualQuota = 1
				case "recovery":
					invalid.SettlementRecovery = "measured-zero-evidence"
				}
				owner, err := RequestUnsentReservationRefund(t.Context(), invalid)
				require.Nil(t, owner)
				requireRefundIssue(t, err, "receipt_invalid")
				require.Equal(t, before, initialWalletPGState(t, admin, held))
			})
		}
	})
	t.Run("intent_bypasses_full_local_gate_and_locked_user", func(t *testing.T) {
		held, _ := refundIntentPGHeld(t, admin)
		before := initialWalletPGState(t, admin, held)
		var slots []func()
		for range selectedWalletTransactionLimit {
			release, err := selectedWalletTransactions.acquire(t.Context(), held.UserID)
			require.NoError(t, err)
			slots = append(slots, release)
		}
		blocker := admin.WithContext(t.Context()).Begin()
		require.NoError(t, blocker.Error)
		t.Cleanup(func() {
			_ = blocker.Rollback().Error
			for _, release := range slots {
				release()
			}
		})
		require.NoError(t, blocker.Exec("SELECT id FROM public.users WHERE id=? FOR UPDATE", held.UserID).Error)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		ready, err := RequestUnsentReservationRefund(ctx, held)
		require.NoError(t, err, "persist the unused intent before either financial queue or user lock")
		require.Equal(t, BillingRefundReady, ready.State)
		before.Owners[0].State, before.Owners[0].UpdatedAt = ready.State, ready.UpdatedAt
		require.Equal(t, before, initialWalletPGState(t, admin, held), "no financial mutation precedes the intent ACK")
		_, refs, active := selectedWalletGateCounts(&selectedWalletTransactions, held.UserID)
		require.Equal(t, selectedWalletTransactionLimit, refs)
		require.Equal(t, selectedWalletTransactionLimit, active)
		replay, err := RequestUnsentReservationRefund(ctx, held)
		require.NoError(t, err)
		require.Equal(t, *ready, *replay)
		require.NoError(t, blocker.Rollback().Error)
		for _, release := range slots {
			release()
		}
		applied, err := ApplyBillingRefund(t.Context(), held.RequestID)
		require.NoError(t, err)
		require.True(t, applied)
		after := initialWalletPGState(t, admin, held)
		require.Equal(t, 1000, after.User.Quota)
		require.Equal(t, 1000, after.Key.RemainQuota)
		require.Zero(t, after.Key.UsedQuota)
		require.Equal(t, BillingRefunded, after.Owners[0].State)
		require.Len(t, after.Ledger, 2)
		applied, err = ApplyBillingRefund(t.Context(), held.RequestID)
		require.NoError(t, err)
		require.False(t, applied)
		require.Equal(t, after, initialWalletPGState(t, admin, held))
	})
	t.Run("current_atomic_reserve_amount_wins_over_last_acknowledged_amount", func(t *testing.T) {
		held, policy := refundIntentPGHeld(t, admin)
		const target = 81
		grown, attempt, err := ReserveBillingFinalizationWithAccountAdmission(t.Context(), held, &held, target, policy,
			func(tx *gorm.DB, owner *BillingFinalization) error {
				delta := target - held.PreConsumed
				ledger, err := DebitQuotaTx(tx, LedgerEntry{UserId: owner.UserID, Delta: delta,
					Reason: LedgerReasonBillingReserve, ReferenceType: "relay", ReferenceId: owner.RequestID,
					RequestId: owner.RequestID, IdempotencyKey: fmt.Sprintf("billing:reserve:%s:%d", owner.RequestID, target)},
					AccountReward, AccountPaid)
				if err != nil {
					return err
				}
				for _, row := range ledger.Rows {
					owner.Paid -= row.Delta
				}
				if err := ReserveBillingTokenTx(tx, owner, delta, false); err != nil {
					return err
				}
				owner.SourceHeld, owner.TokenHeld = target, target
				return nil
			})
		require.NoError(t, err)
		require.True(t, attempt.Applied)
		require.False(t, attempt.FreshInitialPrepared)
		before := initialWalletPGState(t, admin, held)
		ready, err := RequestUnsentReservationRefund(t.Context(), held)
		require.NoError(t, err)
		require.Equal(t, BillingRefundReady, ready.State)
		require.Equal(t, grown.PreConsumed, ready.PreConsumed)
		require.Equal(t, grown.SourceHeld, ready.SourceHeld)
		require.Equal(t, grown.TokenHeld, ready.TokenHeld)
		before.Owners[0].State, before.Owners[0].UpdatedAt = ready.State, ready.UpdatedAt
		require.Equal(t, before, initialWalletPGState(t, admin, held))
		applied, err := ApplyBillingRefund(t.Context(), held.RequestID)
		require.NoError(t, err)
		require.True(t, applied)
		after := initialWalletPGState(t, admin, held)
		require.Equal(t, 1000, after.User.Quota)
		require.Equal(t, 1000, after.Key.RemainQuota)
		require.Zero(t, after.Key.UsedQuota)
		require.Len(t, after.Ledger, 3, "two original debits and exactly one current-amount refund")
	})
	for _, field := range []string{"user_id", "source", "token_id", "token_fingerprint"} {
		t.Run("original_"+field+"_drift_refuses", func(t *testing.T) {
			held, _ := refundIntentPGHeld(t, admin)
			var value any = held.UserID + 10000
			switch field {
			case "source":
				value = "unknown"
			case "token_id":
				value = held.TokenID + 10000
			case "token_fingerprint":
				value = strings.Repeat("a", 64)
			}
			require.NoError(t, admin.Model(&BillingFinalization{}).Where("request_id=?", held.RequestID).Update(field, value).Error)
			var before BillingFinalization
			require.NoError(t, admin.First(&before, "request_id=?", held.RequestID).Error)
			owner, err := RequestUnsentReservationRefund(t.Context(), held)
			require.Nil(t, owner)
			requireRefundIssue(t, err, "identity_mismatch")
			var after BillingFinalization
			require.NoError(t, admin.First(&after, "request_id=?", held.RequestID).Error)
			require.Equal(t, before, after)
		})
	}
	for _, field := range []string{"actual_quota", "settlement_recovery", "task_id", "task_public_id"} {
		t.Run("held_"+field+"_never_becomes_unused", func(t *testing.T) {
			held, _ := refundIntentPGHeld(t, admin)
			var value any = 1
			if field == "settlement_recovery" || field == "task_public_id" {
				value = "measured-or-task-evidence"
			}
			require.NoError(t, admin.Model(&BillingFinalization{}).Where("request_id=?", held.RequestID).Update(field, value).Error)
			before := initialWalletPGState(t, admin, held)
			owner, err := RequestUnsentReservationRefund(t.Context(), held)
			require.Nil(t, owner)
			requireRefundIssue(t, err, "terminal_conflict")
			require.Equal(t, before, initialWalletPGState(t, admin, held))
		})
	}
	for _, state := range []string{BillingDeliveryUnknown, BillingSettlementReview, BillingRefundPending, "unrecognized"} {
		t.Run(state+"_does_not_admit_refund", func(t *testing.T) {
			held, _ := refundIntentPGHeld(t, admin)
			require.NoError(t, admin.Model(&BillingFinalization{}).Where("request_id=?", held.RequestID).Update("state", state).Error)
			before := initialWalletPGState(t, admin, held)
			owner, err := RequestUnsentReservationRefund(t.Context(), held)
			require.Nil(t, owner)
			require.ErrorIs(t, err, ErrBillingFinalized)
			require.Equal(t, before, initialWalletPGState(t, admin, held))
		})
	}
	t.Run("missing_owner_cannot_be_created_from_acknowledged_snapshot", func(t *testing.T) {
		held, _ := refundIntentPGHeld(t, admin)
		before := initialWalletPGState(t, admin, held)
		held.RequestID += "-missing"
		owner, err := RequestUnsentReservationRefund(t.Context(), held)
		require.Nil(t, owner)
		requireRefundIssue(t, err, "owner_missing")
		held.RequestID = strings.TrimSuffix(held.RequestID, "-missing")
		require.Equal(t, before, initialWalletPGState(t, admin, held))
	})
	t.Run("source_corruption_is_still_rejected_by_financial_apply", func(t *testing.T) {
		held, _ := refundIntentPGHeld(t, admin)
		require.NoError(t, admin.Model(&BalanceLedger{}).Where("request_id=?", held.RequestID).Update("delta", -38).Error)
		before := initialWalletPGState(t, admin, held)
		ready, err := RequestUnsentReservationRefund(t.Context(), held)
		require.NoError(t, err)
		require.Equal(t, BillingRefundReady, ready.State)
		before.Owners[0].State, before.Owners[0].UpdatedAt = ready.State, ready.UpdatedAt
		applied, err := ApplyBillingRefund(t.Context(), held.RequestID)
		require.False(t, applied)
		requireRefundIssue(t, err, "source_evidence")
		require.Equal(t, before, initialWalletPGState(t, admin, held))
	})
}

func TestUnsentReservationRefundOwnerBarrierPostgres(t *testing.T) {
	admin, _, role := selectedWalletGatePGFixture(t)
	manifest := installPreparedAdmissionTestEpoch(t, admin, role)
	encoded, err := common.Marshal(manifest)
	require.NoError(t, err)
	require.NoError(t, ConfigureBillingAccountAdmissionRuntime(string(encoded)))
	t.Cleanup(func() { billingAdmissionRuntimeState.Store(nil) })
	held, policy := refundIntentPGHeld(t, admin)
	release, generation, err := BeginBillingAccountAdmissionDispatch(t.Context(), held, policy)
	require.NoError(t, err)
	require.EqualValues(t, 1, generation)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	var workers sync.WaitGroup
	t.Cleanup(func() { cancel(); release(); workers.Wait() })
	workers.Add(1)
	go func() {
		defer workers.Done()
		_, err := RequestUnsentReservationRefund(ctx, held)
		done <- err
	}()
	var blocked int
	require.Eventually(t, func() bool {
		return admin.Raw(`SELECT count(*) FROM pg_catalog.pg_stat_activity
 WHERE usename=? AND datname=current_database() AND wait_event_type='Lock'
 AND query LIKE '%billing_finalizations%' AND query LIKE '%FOR UPDATE%'`, role).Scan(&blocked).Error == nil && blocked == 1
	}, 5*time.Second, 5*time.Millisecond)
	cancel()
	require.Error(t, <-done)
	var current BillingFinalization
	require.NoError(t, admin.First(&current, "request_id=?", held.RequestID).Error)
	require.Equal(t, BillingHeld, current.State)
	release()
	ready, err := RequestUnsentReservationRefund(t.Context(), held)
	require.NoError(t, err)
	require.Equal(t, BillingRefundReady, ready.State)
	lateRelease, generation, err := BeginBillingAccountAdmissionDispatch(t.Context(), held, policy)
	require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
	require.Nil(t, lateRelease)
	require.Zero(t, generation)
	require.NoError(t, admin.Exec("REVOKE EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) FROM "+role).Error)
	applied, err := ApplyBillingRefund(t.Context(), held.RequestID)
	require.NoError(t, err)
	require.True(t, applied, "current new-work authority cannot cancel this existing admitted liability")
	after := initialWalletPGState(t, admin, held)
	assert.Equal(t, 1000, after.User.Quota)
	assert.Equal(t, 1000, after.Key.RemainQuota)
}
