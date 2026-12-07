package model

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func refundIntentPGHeld(t *testing.T, admin *gorm.DB) (BillingFinalization, BillingAccountAdmissionPolicy) {
	t.Helper()
	auth, policy := initialWalletPGSeed(t, admin)
	result, err := ReserveInitialWalletWithAccountAdmission(t.Context(), auth, 37, policy, []string{"reward", "paid"}, false)
	require.NoError(t, err)
	require.True(t, result.Attempt.Applied)
	require.Equal(t, BillingHeld, result.Receipt.State)
	return result.Receipt, policy
}

func requireRefundIssue(t *testing.T, err error, want string) {
	t.Helper()
	require.Error(t, err)
	code, class := BillingRefundErrorCode(err)
	require.Equal(t, want, code)
	require.Equal(t, billingRefundReview, class)
}

func TestBillingRefundIntentPostgres(t *testing.T) {
	admin, _, _ := selectedWalletGatePGFixture(t)
	t.Run("intent_commits_while_original_user_is_locked", func(t *testing.T) {
		held, _ := refundIntentPGHeld(t, admin)
		before := initialWalletPGState(t, admin, held)
		blocker := admin.WithContext(t.Context()).Begin()
		require.NoError(t, blocker.Error)
		t.Cleanup(func() { _ = blocker.Rollback().Error })
		require.NoError(t, blocker.Exec("SELECT id FROM public.users WHERE id=? FOR UPDATE", held.UserID).Error)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		ready, err := RequestBillingRefund(ctx, held)
		require.NoError(t, err, "intent persistence must not wait for the financial user lock")
		require.Equal(t, BillingRefundReady, ready.State)
		before.Owners[0].State = BillingRefundReady
		before.Owners[0].UpdatedAt = ready.UpdatedAt
		require.Equal(t, before, initialWalletPGState(t, admin, held), "intent changes only the existing owner state")
		replay, err := RequestBillingRefund(ctx, held)
		require.NoError(t, err)
		require.Equal(t, *ready, *replay)
		require.NoError(t, blocker.Rollback().Error)
		applied, err := ApplyBillingRefund(t.Context(), held.RequestID)
		require.NoError(t, err)
		require.True(t, applied)
		after := initialWalletPGState(t, admin, held)
		require.Equal(t, 1000, after.User.Quota)
		require.Equal(t, 1000, after.Key.RemainQuota)
		require.Equal(t, BillingRefunded, after.Owners[0].State)
		applied, err = ApplyBillingRefund(t.Context(), held.RequestID)
		require.NoError(t, err)
		require.False(t, applied)
		require.Equal(t, after, initialWalletPGState(t, admin, held))
	})
	for _, field := range []string{"actual_quota", "settlement_recovery", "task_id", "task_public_id"} {
		t.Run("held_"+field+"_cannot_become_unused", func(t *testing.T) {
			held, _ := refundIntentPGHeld(t, admin)
			var value any = 1
			if field == "settlement_recovery" || field == "task_public_id" {
				value = "measured-or-task-evidence"
			}
			require.NoError(t, admin.Model(&BillingFinalization{}).Where("request_id=?", held.RequestID).Update(field, value).Error)
			before := initialWalletPGState(t, admin, held)
			owner, err := RequestBillingRefund(t.Context(), held)
			require.Nil(t, owner)
			requireRefundIssue(t, err, "terminal_conflict")
			require.Equal(t, before, initialWalletPGState(t, admin, held))
			// Even a malformed historical ready row cannot move money.
			require.NoError(t, admin.Model(&BillingFinalization{}).Where("request_id=?", held.RequestID).Update("state", BillingRefundReady).Error)
			before = initialWalletPGState(t, admin, held)
			applied, err := ApplyBillingRefund(t.Context(), held.RequestID)
			require.False(t, applied)
			requireRefundIssue(t, err, "terminal_conflict")
			require.Equal(t, before, initialWalletPGState(t, admin, held))
		})
	}
	for _, state := range []string{BillingSettlementReview, BillingDeliveryUnknown} {
		t.Run(state+"_wins", func(t *testing.T) {
			held, _ := refundIntentPGHeld(t, admin)
			if state == BillingSettlementReview {
				require.NoError(t, RequestRecoverableBillingSettlement(t.Context(), held, 25,
					BillingSettlementRecovery{Version: 1, AccountOrder: []string{string(AccountPaid)}}))
			} else {
				require.NoError(t, MarkBillingDeliveryUnknown(t.Context(), held))
			}
			before := initialWalletPGState(t, admin, held)
			owner, err := RequestBillingRefund(t.Context(), held)
			require.Nil(t, owner)
			require.ErrorIs(t, err, ErrBillingFinalized)
			require.Equal(t, before, initialWalletPGState(t, admin, held))
		})
	}
	t.Run("missing_owner_and_changed_original_authorization_refuse", func(t *testing.T) {
		held, _ := refundIntentPGHeld(t, admin)
		before := initialWalletPGState(t, admin, held)
		for _, mode := range []string{"missing", "fingerprint", "held_amount"} {
			original := held
			want := "identity_mismatch"
			switch mode {
			case "missing":
				original.RequestID += "-missing"
				want = "owner_missing"
			case "fingerprint":
				original.TokenFingerprint = strings.Repeat("a", 64)
			case "held_amount":
				original.Paid++
				original.SourceHeld++
			}
			owner, err := RequestBillingRefund(t.Context(), original)
			require.Nil(t, owner)
			requireRefundIssue(t, err, want)
			require.Equal(t, before, initialWalletPGState(t, admin, held))
		}
	})
	t.Run("source_evidence_remains_mandatory_at_apply", func(t *testing.T) {
		held, _ := refundIntentPGHeld(t, admin)
		require.NoError(t, admin.Model(&BalanceLedger{}).Where("request_id=?", held.RequestID).Update("delta", -38).Error)
		before := initialWalletPGState(t, admin, held)
		ready, err := RequestBillingRefund(t.Context(), held)
		require.NoError(t, err)
		require.Equal(t, BillingRefundReady, ready.State)
		before.Owners[0].State = BillingRefundReady
		before.Owners[0].UpdatedAt = ready.UpdatedAt
		applied, err := ApplyBillingRefund(t.Context(), held.RequestID)
		require.False(t, applied)
		requireRefundIssue(t, err, "source_evidence")
		require.Equal(t, before, initialWalletPGState(t, admin, held), "an admitted intent is not source evidence")
		require.NoError(t, RecordBillingRefundFailure(t.Context(), held.RequestID, err))
		var review BillingFinalization
		require.NoError(t, admin.First(&review, "request_id=?", held.RequestID).Error)
		require.Equal(t, BillingRefundReview, review.State)
		require.Equal(t, "source_evidence", review.LastErrorCode)
	})
	t.Run("suppressed_state_update_is_not_an_acknowledgement", func(t *testing.T) {
		held, _ := refundIntentPGHeld(t, admin)
		require.NoError(t, admin.Exec(`CREATE FUNCTION public.qa_suppress_refund_intent() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN IF NEW.state = 'refund_ready_v2' THEN RETURN NULL; END IF; RETURN NEW; END $$`).Error)
		require.NoError(t, admin.Exec(`CREATE TRIGGER qa_suppress_refund_intent BEFORE UPDATE ON public.billing_finalizations
 FOR EACH ROW EXECUTE FUNCTION public.qa_suppress_refund_intent()`).Error)
		t.Cleanup(func() {
			require.NoError(t, admin.Exec("DROP TRIGGER qa_suppress_refund_intent ON public.billing_finalizations").Error)
			require.NoError(t, admin.Exec("DROP FUNCTION public.qa_suppress_refund_intent()").Error)
		})
		before := initialWalletPGState(t, admin, held)
		owner, err := RequestBillingRefund(t.Context(), held)
		require.Nil(t, owner)
		requireRefundIssue(t, err, "intent_unconfirmed")
		require.Equal(t, before, initialWalletPGState(t, admin, held))
	})
}

func TestBillingRefundIntentDispatchBarrierPostgres(t *testing.T) {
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
	t.Cleanup(release)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	var workers sync.WaitGroup
	t.Cleanup(func() { cancel(); release(); workers.Wait() })
	workers.Add(1)
	go func() {
		defer workers.Done()
		_, err := RequestBillingRefund(ctx, held)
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
	require.Equal(t, BillingHeld, current.State, "a held native sender cannot be overtaken by refund intent")
	release()
	ready, err := RequestBillingRefund(t.Context(), held)
	require.NoError(t, err)
	require.Equal(t, BillingRefundReady, ready.State)
	lateRelease, generation, err := BeginBillingAccountAdmissionDispatch(t.Context(), held, policy)
	require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
	require.Nil(t, lateRelease)
	require.Zero(t, generation, "a sender arriving after refund intent has no dispatch authority")
	// Revoking new-work permission cannot cancel an already admitted liability.
	require.NoError(t, admin.Exec("REVOKE EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) FROM "+role).Error)
	applied, err := ApplyBillingRefund(t.Context(), held.RequestID)
	require.NoError(t, err)
	require.True(t, applied)
	after := initialWalletPGState(t, admin, held)
	assert.Equal(t, 1000, after.User.Quota)
	assert.Equal(t, 1000, after.Key.RemainQuota)
}
