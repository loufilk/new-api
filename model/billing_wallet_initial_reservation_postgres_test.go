package model

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var initialWalletFixtureSerial atomic.Int64

type initialWalletFinancialState struct {
	User        User
	Key         Token
	Owners      []BillingFinalization
	Operations  []BalanceLedgerOperation
	Ledger      []BalanceLedger
	Accounts    []BonusSourceAccount
	States      []BonusSourceState
	Lots        []BonusSourceLot
	Allocations []BonusSourceAllocation
}

func initialWalletPGSeed(t *testing.T, admin *gorm.DB) (BillingFinalization, BillingAccountAdmissionPolicy) {
	t.Helper()
	name := fmt.Sprintf("iw%d", initialWalletFixtureSerial.Add(1))
	user := User{Username: name, AffCode: name, Quota: 1000, QuotaPaid: 1000, Status: common.UserStatusEnabled}
	require.NoError(t, admin.Create(&user).Error)
	key := Token{UserId: user.Id, Key: "synthetic-initial-wallet-" + name, RemainQuota: 1000,
		Status: common.TokenStatusEnabled, ExpiredTime: -1}
	require.NoError(t, admin.Create(&key).Error)
	require.NoError(t, admin.Create(&BonusSourceAccount{UserID: user.Id}).Error)
	policy := BillingAccountAdmissionPolicy{UserID: user.Id, Enabled: true, MaxPending: 32, MaxReservedQuota: 5000, Revision: 1}
	require.NoError(t, admin.Exec(`INSERT INTO public.billing_account_admission_policies
 (user_id,enabled,max_pending,max_reserved_quota,revision) VALUES(?,true,32,5000,1)`, user.Id).Error)
	return BillingFinalization{RequestID: "initial-wallet-" + name, UserID: user.Id, Source: "wallet",
		TokenID: key.Id, TokenFingerprint: BillingTokenFingerprint(key.Key)}, policy
}

func initialWalletPGState(t *testing.T, admin *gorm.DB, owner BillingFinalization) initialWalletFinancialState {
	t.Helper()
	var state initialWalletFinancialState
	require.NoError(t, admin.First(&state.User, owner.UserID).Error)
	require.NoError(t, admin.Unscoped().First(&state.Key, owner.TokenID).Error)
	require.NoError(t, admin.Where("user_id=?", owner.UserID).Order("request_id").Find(&state.Owners).Error)
	require.NoError(t, admin.Where("user_id=?", owner.UserID).Order("id").Find(&state.Operations).Error)
	require.NoError(t, admin.Where("user_id=?", owner.UserID).Order("id").Find(&state.Ledger).Error)
	require.NoError(t, admin.Where("user_id=?", owner.UserID).Find(&state.Accounts).Error)
	require.NoError(t, admin.Where("user_id=?", owner.UserID).Order("lot_id").Find(&state.States).Error)
	require.NoError(t, admin.Where("user_id=?", owner.UserID).Order("id").Find(&state.Lots).Error)
	require.NoError(t, admin.Where("user_id=?", owner.UserID).Order("id").Find(&state.Allocations).Error)
	return state
}

func TestInitialWalletReservationPostgres(t *testing.T) {
	admin, _, _ := selectedWalletGatePGFixture(t)
	for _, mode := range []string{"empty_reward_order", "empty_bonus_order", "reward_available", "bonus_available",
		"bonus_not_eligible", "bonus_expired", "bonus_revoked", "missing_account", "legacy_paid",
		"zero_available_history", "unusual_account"} {
		t.Run(mode, func(t *testing.T) {
			auth, policy := initialWalletPGSeed(t, admin)
			order := []string{"reward", "paid"}
			wantTotal, wantPaid, wantBonus, wantReward := 900, 100, 0, 0
			if mode == "empty_bonus_order" || mode == "bonus_available" || mode == "bonus_expired" || mode == "bonus_revoked" {
				order = []string{"bonus", "reward", "paid"}
			}
			if mode == "reward_available" || mode == "bonus_available" || mode == "bonus_not_eligible" || mode == "bonus_expired" || mode == "bonus_revoked" {
				account := AccountBonus
				if mode == "reward_available" {
					account = AccountReward
					wantReward = 25
				} else if mode == "bonus_available" {
					wantBonus = 25
				}
				_, err := CreditQuota(LedgerEntry{UserId: auth.UserID, Account: account, Delta: 25,
					Reason: LedgerReasonSignupBonus, ReferenceType: "qa", ReferenceId: auth.RequestID,
					IdempotencyKey: "initial-grant:" + auth.RequestID})
				require.NoError(t, err)
				wantTotal = 925
				wantPaid = 100 - wantBonus - wantReward
				if mode == "bonus_expired" {
					require.NoError(t, admin.Exec("UPDATE bonus_source_lots SET expires_at=1 WHERE user_id=?", auth.UserID).Error)
					wantTotal = 900
				}
				if mode == "bonus_revoked" {
					require.NoError(t, admin.Exec("UPDATE bonus_source_lots SET revocable=true WHERE user_id=?", auth.UserID).Error)
					require.NoError(t, admin.Exec("UPDATE bonus_source_states SET revocation_active=true WHERE user_id=?", auth.UserID).Error)
					wantTotal = 900
				}
			}
			if mode == "missing_account" || mode == "legacy_paid" {
				require.NoError(t, admin.Exec("DELETE FROM bonus_source_accounts WHERE user_id=?", auth.UserID).Error)
			}
			if mode == "legacy_paid" {
				require.NoError(t, admin.Model(&User{}).Where("id=?", auth.UserID).Update("quota_paid", 0).Error)
			}
			if mode == "unusual_account" {
				require.NoError(t, admin.Exec("UPDATE bonus_source_accounts SET cutover_ledger_id=-1 WHERE user_id=?", auth.UserID).Error)
			}
			if mode == "zero_available_history" {
				lot := BonusSourceLot{UserID: auth.UserID, SourceKey: auth.RequestID, Kind: "qa", GrantQuota: 5,
					ExpiresAt: 1, RefundTerms: "restore_original_expiry"}
				require.NoError(t, admin.Create(&lot).Error)
				require.NoError(t, admin.Create(&BonusSourceState{LotID: lot.ID, UserID: auth.UserID, Expired: 5}).Error)
			}
			result, err := ReserveInitialWalletWithAccountAdmission(t.Context(), auth, 100, policy, order, false)
			require.NoError(t, err)
			require.True(t, result.Attempt.Applied)
			require.True(t, result.Attempt.FreshInitialPrepared)
			assert.Equal(t, wantTotal, result.TotalAfter)
			assert.Equal(t, wantPaid, result.Receipt.Paid)
			assert.Equal(t, wantBonus, result.Receipt.Bonus)
			assert.Equal(t, wantReward, result.Receipt.Reward)
			assert.Equal(t, 100, result.Receipt.PreConsumed)
			assert.Equal(t, 100, result.Receipt.SourceHeld)
			assert.Equal(t, 100, result.Receipt.TokenHeld)
			assert.Equal(t, BillingHeld, result.Receipt.State)
			after := initialWalletPGState(t, admin, auth)
			assert.Equal(t, wantTotal, after.User.Quota)
			assert.Equal(t, 1000-wantPaid, after.User.QuotaPaid)
			assert.Equal(t, 900, after.Key.RemainQuota)
			assert.Equal(t, 100, after.Key.UsedQuota)
			require.Len(t, after.Accounts, 1)
			if mode == "unusual_account" {
				assert.Equal(t, -1, after.Accounts[0].CutoverLedgerID, "the original fallback does not silently rewrite an unusual account")
			}
			if mode == "legacy_paid" {
				assert.Positive(t, after.Accounts[0].CutoverLedgerID, "legacy backfill precedes the original source-account initialization")
			}
			if mode == "bonus_not_eligible" {
				assert.Equal(t, 25, after.User.QuotaBonus)
			}
			if mode == "bonus_expired" || mode == "bonus_revoked" || mode == "zero_available_history" {
				require.Len(t, after.States, 1)
				assert.Zero(t, after.States[0].Available)
				if mode == "bonus_revoked" {
					assert.Equal(t, 25, after.States[0].Revoked)
				} else if mode == "bonus_expired" {
					assert.Equal(t, 25, after.States[0].Expired)
				} else {
					assert.Equal(t, 5, after.States[0].Expired)
				}
			}
			// Exercise the existing public debit's replay contract, rather than
			// re-implementing its signature hash in this test. Original order is
			// part of the persisted canonical operation even for all-paid shares.
			accounts := make([]LedgerAccount, len(order))
			for i, account := range order {
				accounts[i] = LedgerAccount(account)
			}
			require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
				ledger, err := DebitQuotaTx(tx, LedgerEntry{UserId: auth.UserID, Delta: 100, Reason: LedgerReasonBillingPreConsume,
					ReferenceType: "relay", ReferenceId: auth.RequestID, RequestId: auth.RequestID,
					IdempotencyKey: "billing:preconsume:" + auth.RequestID}, accounts...)
				if err != nil {
					return err
				}
				require.True(t, ledger.Replayed)
				shares, err := WalletRequestReceiptTx(tx, auth.UserID, auth.RequestID)
				assert.Equal(t, 100, sharesTotal(shares))
				return err
			}))
			replay, err := ReserveInitialWalletWithAccountAdmission(t.Context(), auth, 100, policy, order, false)
			require.NoError(t, err)
			assert.Equal(t, result.Receipt, replay.Receipt)
			assert.False(t, replay.Attempt.Applied)
			assert.False(t, replay.Attempt.FreshInitialPrepared)
			assert.Zero(t, replay.TotalAfter, "a readback is not acknowledged fresh balance for a new session")
			assert.Equal(t, after, initialWalletPGState(t, admin, auth))
		})
	}
}

func TestInitialWalletReservationRefusalPostgres(t *testing.T) {
	admin, _, role := selectedWalletGatePGFixture(t)
	for _, mode := range []string{"cap", "policy_revision", "token_disabled", "token_expired", "token_fingerprint",
		"token_insufficient", "wallet_insufficient", "orphan_state", "orphan_lot", "missing_account_with_lot",
		"bonus_permission", "unrecognized_request_ledger", "preconsume_after_partial_refund"} {
		t.Run(mode, func(t *testing.T) {
			auth, policy := initialWalletPGSeed(t, admin)
			target := 100
			var expected error
			switch mode {
			case "cap":
				policy.MaxReservedQuota = 99
				require.NoError(t, admin.Exec("UPDATE billing_account_admission_policies SET max_reserved_quota=99 WHERE user_id=?", auth.UserID).Error)
				expected = ErrBillingAccountAdmissionLimit
			case "policy_revision":
				policy.Revision++
				expected = ErrBillingAccountAdmissionUnavailable
			case "token_disabled":
				require.NoError(t, admin.Model(&Token{}).Where("id=?", auth.TokenID).Update("status", common.TokenStatusDisabled).Error)
				expected = ErrTokenInvalid
			case "token_expired":
				require.NoError(t, admin.Model(&Token{}).Where("id=?", auth.TokenID).Update("expired_time", 1).Error)
				expected = ErrTokenInvalid
			case "token_fingerprint":
				auth.TokenFingerprint = BillingTokenFingerprint("synthetic-replacement")
			case "token_insufficient":
				require.NoError(t, admin.Model(&Token{}).Where("id=?", auth.TokenID).Update("remain_quota", 99).Error)
				expected = ErrBillingTokenInsufficient
			case "wallet_insufficient":
				target = 1001
				expected = ErrLedgerInsufficientBalance
			case "orphan_state":
				require.NoError(t, admin.Create(&BonusSourceState{LotID: int64(auth.UserID) + 1_000_000_000, UserID: auth.UserID}).Error)
				expected = ErrBonusSourceInvariant
			case "orphan_lot", "missing_account_with_lot":
				require.NoError(t, admin.Create(&BonusSourceLot{UserID: auth.UserID, SourceKey: auth.RequestID,
					Kind: "qa", GrantQuota: 5, RefundTerms: "restore_original_expiry"}).Error)
				if mode == "missing_account_with_lot" {
					require.NoError(t, admin.Exec("DELETE FROM bonus_source_accounts WHERE user_id=?", auth.UserID).Error)
				}
				expected = ErrBonusSourceInvariant
			case "bonus_permission":
				require.NoError(t, admin.Exec("REVOKE SELECT ON public.bonus_source_states FROM "+role).Error)
				t.Cleanup(func() { require.NoError(t, admin.Exec("GRANT SELECT ON public.bonus_source_states TO "+role).Error) })
			case "unrecognized_request_ledger":
				require.NoError(t, admin.Create(&BalanceLedger{UserId: auth.UserID, Account: string(AccountPaid),
					Delta: -1, Reason: "unknown_request_charge", ReferenceType: "relay", ReferenceId: auth.RequestID,
					RequestId: auth.RequestID, IdempotencyKey: "unknown:" + auth.RequestID}).Error)
			case "preconsume_after_partial_refund":
				require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
					_, err := DebitQuotaTx(tx, LedgerEntry{UserId: auth.UserID, Delta: 100, Reason: LedgerReasonBillingPreConsume,
						ReferenceType: "relay", ReferenceId: auth.RequestID, RequestId: auth.RequestID,
						IdempotencyKey: "billing:preconsume:" + auth.RequestID}, AccountReward, AccountPaid)
					if err != nil {
						return err
					}
					_, remaining, err := CreditWalletRefundTx(tx, LedgerEntry{UserId: auth.UserID,
						Account: AccountPaid, Reason: LedgerReasonBillingSettle, ReferenceType: "relay",
						ReferenceId: auth.RequestID, RequestId: auth.RequestID,
						IdempotencyKey: "billing:settle_refund:" + auth.RequestID + ":30"}, 30)
					assert.Equal(t, 70, sharesTotal(remaining))
					return err
				}))
			}
			before := initialWalletPGState(t, admin, auth)
			result, err := ReserveInitialWalletWithAccountAdmission(t.Context(), auth, target, policy, []string{"reward", "paid"}, false)
			require.Error(t, err)
			if expected != nil {
				assert.ErrorIs(t, err, expected)
			}
			if mode == "bonus_permission" {
				assert.NotErrorIs(t, err, ErrLedgerInsufficientBalance)
			}
			assert.False(t, result.Attempt.Applied)
			assert.False(t, result.Attempt.FreshInitialPrepared)
			assert.Zero(t, result.TotalAfter)
			assert.Equal(t, before, initialWalletPGState(t, admin, auth), "all staged wallet/Key/source/owner changes roll back")
		})
	}
}

func TestInitialWalletReservationUsesCurrentLockedUserPostgres(t *testing.T) {
	admin, _, role := selectedWalletGatePGFixture(t)
	for _, mode := range []string{"grant_commits_before_initial_lock", "cancel_while_user_locked"} {
		t.Run(mode, func(t *testing.T) {
			auth, policy := initialWalletPGSeed(t, admin)
			before := initialWalletPGState(t, admin, auth)
			blocker := admin.WithContext(t.Context()).Begin()
			require.NoError(t, blocker.Error)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			var workers sync.WaitGroup
			t.Cleanup(func() { cancel(); _ = blocker.Rollback().Error; workers.Wait() })
			if mode == "grant_commits_before_initial_lock" {
				_, err := CreditQuotaTx(blocker, LedgerEntry{UserId: auth.UserID, Account: AccountBonus, Delta: 25,
					Reason: LedgerReasonSignupBonus, ReferenceType: "qa", ReferenceId: auth.RequestID,
					IdempotencyKey: "concurrent-initial-bonus:" + auth.RequestID})
				require.NoError(t, err)
			} else {
				require.NoError(t, LockFinancialUserTx(blocker, auth.UserID))
			}
			type completion struct {
				result BillingWalletInitialReservation
				err    error
			}
			done := make(chan completion, 1)
			workers.Go(func() {
				result, err := ReserveInitialWalletWithAccountAdmission(ctx, auth, 100, policy, []string{"bonus", "reward", "paid"}, false)
				done <- completion{result, err}
			})
			// Observe a real backend waiting for the original User lock before
			// committing the bonus grant or cancelling the reservation.
			require.Eventually(t, func() bool {
				var blocked int64
				return admin.Raw(`SELECT count(*) FROM pg_catalog.pg_stat_activity
 WHERE usename=? AND datname=current_database() AND wait_event_type='Lock'
 AND query LIKE '%users%' AND query LIKE '%FOR UPDATE%'`, role).Scan(&blocked).Error == nil && blocked == 1
			}, 2*time.Second, 5*time.Millisecond)
			if mode == "grant_commits_before_initial_lock" {
				require.NoError(t, blocker.Commit().Error)
			} else {
				cancel()
			}
			var finished completion
			select {
			case finished = <-done:
			case <-time.After(6 * time.Second):
				t.Fatal("initial wallet reservation did not release its native transaction")
			}
			if mode == "grant_commits_before_initial_lock" {
				require.NoError(t, finished.err)
				assert.Equal(t, 25, finished.result.Receipt.Bonus)
				assert.Equal(t, 75, finished.result.Receipt.Paid)
				assert.Equal(t, 925, finished.result.TotalAfter)
				state := initialWalletPGState(t, admin, auth)
				require.Len(t, state.States, 1)
				assert.Equal(t, 25, state.States[0].Outstanding)
				assert.Zero(t, state.States[0].Available)
			} else {
				require.Error(t, finished.err)
				assert.ErrorIs(t, ctx.Err(), context.Canceled)
				assert.False(t, finished.result.Attempt.Applied)
				assert.False(t, finished.result.Attempt.FreshInitialPrepared)
				assert.Zero(t, finished.result.TotalAfter)
				require.NoError(t, blocker.Rollback().Error)
				assert.Equal(t, before, initialWalletPGState(t, admin, auth))
			}
			users, _, _ := selectedWalletGateCounts(&selectedWalletTransactions, auth.UserID)
			assert.Zero(t, users)
		})
	}
}
