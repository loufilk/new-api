package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var measuredRefundFixtureSerial atomic.Int64

type measuredRefundFixture struct {
	owner    BillingFinalization
	recovery BillingSettlementRecovery
}

func measuredRefundPostgresFixture(t *testing.T, mixed bool, requestOverride ...string) measuredRefundFixture {
	t.Helper()
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires disposable PostgreSQL 18.6/18.7 fixture")
	}
	require.NoError(t, DB.AutoMigrate(&BillingFinalization{}))
	require.NoError(t, MigrateBillingProjection(t.Context(), DB))
	t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "true")
	serial := measuredRefundFixtureSerial.Add(1)
	user := User{Username: fmt.Sprintf("measured-refund-%d", serial), AffCode: fmt.Sprintf("mrf%d", serial),
		Quota: 1000, QuotaPaid: 1000, Status: common.UserStatusEnabled}
	order, hold := []LedgerAccount{AccountReward, AccountPaid}, 100
	if mixed {
		user.QuotaPaid, user.QuotaBonus, user.QuotaReward = 500, 300, 200
		order, hold = []LedgerAccount{AccountBonus, AccountReward, AccountPaid}, 600
	}
	require.NoError(t, DB.Create(&user).Error)
	request := fmt.Sprintf("measured-refund-owner-%d", user.Id)
	if len(requestOverride) != 0 {
		request = requestOverride[0]
	}
	key := Token{UserId: user.Id, Key: fmt.Sprintf("synthetic-measured-refund-key-%d", user.Id),
		RemainQuota: 1000, Status: common.TokenStatusEnabled, ExpiredTime: -1}
	require.NoError(t, DB.Create(&key).Error)
	channel := Channel{Name: request}
	require.NoError(t, DB.Create(&channel).Error)
	authorization := BillingFinalization{RequestID: request, UserID: user.Id, Source: "wallet", TokenID: key.Id, TokenFingerprint: BillingTokenFingerprint(key.Key)}
	owner, attempt, err := ReserveBillingFinalization(t.Context(), authorization, nil, hold, func(tx *gorm.DB, receipt *BillingFinalization) error {
		ledger, err := DebitQuotaTx(tx, LedgerEntry{UserId: user.Id, Delta: hold, Reason: LedgerReasonBillingPreConsume,
			ReferenceType: "relay", ReferenceId: request, RequestId: request, IdempotencyKey: "billing:preconsume:" + request}, order...)
		if err != nil {
			return err
		}
		for _, row := range ledger.Rows {
			switch LedgerAccount(row.Account) {
			case AccountPaid:
				receipt.Paid -= row.Delta
			case AccountBonus:
				receipt.Bonus -= row.Delta
			case AccountReward:
				receipt.Reward -= row.Delta
			}
		}
		if err := ReserveBillingTokenTx(tx, receipt, hold, false); err != nil {
			return err
		}
		receipt.SourceHeld, receipt.TokenHeld = hold, hold
		return nil
	})
	require.NoError(t, err)
	require.True(t, attempt.Applied)
	require.True(t, attempt.FreshInitialPrepared)
	fixture := measuredRefundFixture{owner: owner, recovery: BillingSettlementRecovery{Version: 1, ChannelID: channel.Id, LogExpected: true}}
	for _, account := range order {
		fixture.recovery.AccountOrder = append(fixture.recovery.AccountOrder, string(account))
	}
	t.Cleanup(func() {
		// Only synthetic rows belonging to this fixture. Immutable model hooks
		// remain enabled for the code under test; cleanup uses explicit SQL.
		for _, query := range []string{
			"DELETE FROM bonus_source_restorations WHERE allocation_id IN (SELECT id FROM bonus_source_allocations WHERE user_id = ?)",
			"DELETE FROM bonus_source_allocations WHERE user_id = ?",
			"DELETE FROM bonus_source_removals WHERE user_id = ?",
			"DELETE FROM bonus_source_states WHERE user_id = ?",
			"DELETE FROM bonus_source_lots WHERE user_id = ?",
			"DELETE FROM bonus_source_accounts WHERE user_id = ?",
			"DELETE FROM billing_projection_events WHERE user_id = ?",
			"DELETE FROM billing_finalizations WHERE user_id = ?",
			"DELETE FROM balance_ledger WHERE user_id = ?",
			"DELETE FROM balance_ledger_operations WHERE user_id = ?",
			"DELETE FROM tokens WHERE user_id = ?",
			"DELETE FROM users WHERE id = ?",
		} {
			require.NoError(t, DB.Exec(query, user.Id).Error)
		}
		require.NoError(t, DB.Delete(&channel).Error)
	})
	return fixture
}

type measuredRefundMoneyState struct {
	User       User
	Keys       []Token
	Channel    Channel
	Operations []BalanceLedgerOperation
	Ledger     []BalanceLedger
	Projection []BillingProjectionEvent
	Bonus      []BonusSourceState
	Allocation []BonusSourceAllocation
}

func (f measuredRefundFixture) money(t *testing.T) measuredRefundMoneyState {
	t.Helper()
	var result measuredRefundMoneyState
	require.NoError(t, DB.First(&result.User, f.owner.UserID).Error)
	require.NoError(t, DB.Unscoped().Where("user_id = ?", f.owner.UserID).Order("id").Find(&result.Keys).Error)
	require.NoError(t, DB.First(&result.Channel, f.recovery.ChannelID).Error)
	require.NoError(t, DB.Where("user_id = ?", f.owner.UserID).Order("id").Find(&result.Operations).Error)
	require.NoError(t, DB.Where("user_id = ?", f.owner.UserID).Order("id").Find(&result.Ledger).Error)
	require.NoError(t, DB.Where("user_id = ?", f.owner.UserID).Order("request_id").Find(&result.Projection).Error)
	require.NoError(t, DB.Where("user_id = ?", f.owner.UserID).Order("lot_id").Find(&result.Bonus).Error)
	require.NoError(t, DB.Where("user_id = ?", f.owner.UserID).Order("id").Find(&result.Allocation).Error)
	return result
}

func (f measuredRefundFixture) storedOwner(t *testing.T) BillingFinalization {
	t.Helper()
	var result BillingFinalization
	require.NoError(t, DB.First(&result, "request_id = ?", f.owner.RequestID).Error)
	return result
}

func TestMeasuredWalletRefundPostgres(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mixed  bool
		actual int
	}{
		{"paid_only", false, 70},
		{"entire_unused_hold", false, 0},
		{"mixed_original_accounts", true, 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, tc.mixed)
			result, err := SettleMeasuredWalletRefund(t.Context(), f.owner, tc.actual, f.recovery)
			require.NoError(t, err)
			require.True(t, result.Applied)
			require.NotNil(t, result.Ledger)
			assert.False(t, result.Ledger.Replayed)
			assert.Equal(t, tc.actual, sharesTotal(result.Outstanding))
			state := f.money(t)
			assert.Equal(t, 1000-tc.actual, state.User.Quota)
			require.Len(t, state.Keys, 1)
			assert.Equal(t, 1000-tc.actual, state.Keys[0].RemainQuota)
			assert.Equal(t, tc.actual, state.Keys[0].UsedQuota)
			assert.Equal(t, tc.actual, state.User.UsedQuota)
			assert.Equal(t, 1, state.User.RequestCount)
			assert.EqualValues(t, tc.actual, state.Channel.UsedQuota)
			require.Len(t, state.Projection, 1)
			assert.EqualValues(t, tc.actual, state.Projection[0].ActualQuota)
			assert.Equal(t, BillingSettled, f.storedOwner(t).State)
			if tc.mixed {
				assert.Equal(t, 450, state.User.QuotaPaid)
				assert.Equal(t, 150, state.User.QuotaBonus)
				assert.Equal(t, 100, state.User.QuotaReward)
				require.Len(t, state.Bonus, 1)
				assert.Equal(t, 150, state.Bonus[0].Available)
				assert.Equal(t, 150, state.Bonus[0].Outstanding)
				require.Len(t, state.Allocation, 1)
				assert.Equal(t, 150, state.Allocation[0].Refunded)
			}
			replay, err := SettleMeasuredWalletRefund(t.Context(), f.owner, tc.actual, f.recovery)
			require.NoError(t, err)
			assert.Equal(t, BillingWalletRefundSettlement{}, replay, "terminal replay has no fresh hydration result")
			assert.Equal(t, state, f.money(t), "wallet, Key, usage and outbox replay exactly once")
		})
	}
	for _, mode := range []string{"revoked", "soft_deleted", "hard_deleted"} {
		t.Run("original_key_"+mode, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			switch mode {
			case "revoked":
				require.NoError(t, DB.Model(&Token{}).Where("id = ?", f.owner.TokenID).Updates(map[string]any{"status": common.TokenStatusDisabled, "expired_time": 1}).Error)
			case "soft_deleted":
				require.NoError(t, DB.Delete(&Token{}, f.owner.TokenID).Error)
			case "hard_deleted":
				require.NoError(t, DB.Unscoped().Delete(&Token{}, f.owner.TokenID).Error)
			}
			result, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
			require.NoError(t, err)
			assert.True(t, result.Applied)
			state := f.money(t)
			assert.Equal(t, 930, state.User.Quota)
			assert.Equal(t, 70, state.User.UsedQuota)
			if mode == "hard_deleted" {
				assert.Empty(t, state.Keys)
			} else {
				require.Len(t, state.Keys, 1)
				assert.Equal(t, 930, state.Keys[0].RemainQuota)
				if mode == "revoked" {
					assert.Equal(t, common.TokenStatusDisabled, state.Keys[0].Status)
				} else {
					assert.True(t, state.Keys[0].DeletedAt.Valid)
				}
			}
		})
	}
	for _, kind := range []string{"fee", "wss"} {
		t.Run("independent_"+kind+"_is_not_refundable_principal", func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			entry := LedgerEntry{UserId: f.owner.UserID, Delta: 9, Reason: LedgerReasonBillingSettle,
				ReferenceType: "relay", ReferenceId: f.owner.RequestID, RequestId: f.owner.RequestID}
			if kind == "fee" {
				entry.Metadata = `{"independent_fee":"violation_fee"}`
				entry.IdempotencyKey = fmt.Sprintf("billing:settle:%s:9", f.owner.RequestID)
			} else {
				entry.IdempotencyKey = fmt.Sprintf("billing:settle:%s:wss:1:9", f.owner.RequestID)
			}
			_, err := DebitQuota(entry, AccountPaid)
			require.NoError(t, err)
			result, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
			require.NoError(t, err)
			assert.True(t, result.Applied)
			assert.Equal(t, 70, sharesTotal(result.Outstanding))
			state := f.money(t)
			assert.Equal(t, 921, state.User.Quota, "the independent 9-unit debit remains charged")
			assert.Equal(t, 930, state.Keys[0].RemainQuota)
		})
	}
	t.Run("bonus_refund_retains_original_expiry", func(t *testing.T) {
		f := measuredRefundPostgresFixture(t, true)
		expires := common.GetTimestamp() + 30
		// Give the synthetic original lot a fixed expiry, then advance only the
		// accounting clock past it. The held 300 bonus units cannot expire.
		require.NoError(t, DB.Exec("UPDATE bonus_source_lots SET expires_at = ? WHERE user_id = ?", expires, f.owner.UserID).Error)
		oldClock := bonusSourceNow
		bonusSourceNow = func() int64 { return expires + 1 }
		t.Cleanup(func() { bonusSourceNow = oldClock })
		result, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 300, f.recovery)
		require.NoError(t, err)
		assert.True(t, result.Applied)
		var lot BonusSourceLot
		require.NoError(t, DB.First(&lot, "user_id = ?", f.owner.UserID).Error)
		assert.Equal(t, expires, lot.ExpiresAt)
		state := f.money(t)
		assert.Equal(t, 150, state.User.QuotaBonus)
		require.Len(t, state.Bonus, 1)
		assert.Equal(t, 150, state.Bonus[0].Available)
		assert.Equal(t, 150, state.Bonus[0].Outstanding)
		// The restored units still expire under the original terms; they were
		// not converted to paid credit or minted as a new non-expiring lot.
		require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
			var user User
			if err := lockForUpdate(tx).First(&user, f.owner.UserID).Error; err != nil {
				return err
			}
			return expireBonusSourcesTx(tx, &user, bonusSourceNow())
		}))
		state = f.money(t)
		assert.Zero(t, state.User.QuotaBonus)
		assert.Equal(t, 450, state.User.QuotaPaid)
		assert.Equal(t, 100, state.User.QuotaReward)
		assert.Equal(t, 150, state.Bonus[0].Expired)
		assert.Equal(t, 150, state.Bonus[0].Outstanding)
	})
	t.Run("request_id_exactly_64_bytes", func(t *testing.T) {
		f := measuredRefundPostgresFixture(t, false, strings.Repeat("q", 64))
		result, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
		require.NoError(t, err)
		assert.True(t, result.Applied)
		assert.Equal(t, 930, f.money(t).User.Quota)
	})
}

func TestMeasuredWalletRefundEvidenceRejectionsPostgres(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*testing.T, measuredRefundFixture)
	}{
		{"missing_original_debit", func(t *testing.T, f measuredRefundFixture) {
			require.NoError(t, DB.Exec("DELETE FROM balance_ledger WHERE user_id = ?", f.owner.UserID).Error)
		}},
		{"noncanonical_metadata", func(t *testing.T, f measuredRefundFixture) {
			require.NoError(t, DB.Exec("UPDATE balance_ledger SET metadata = 'unexpected' WHERE user_id = ?", f.owner.UserID).Error)
		}},
		{"balance_arithmetic", func(t *testing.T, f measuredRefundFixture) {
			require.NoError(t, DB.Exec("UPDATE balance_ledger SET balance_after = balance_after + 1 WHERE user_id = ?", f.owner.UserID).Error)
		}},
		{"foreign_operation_owner", func(t *testing.T, f measuredRefundFixture) {
			require.NoError(t, DB.Exec("UPDATE balance_ledger_operations SET user_id = user_id + 1000000 WHERE user_id = ?", f.owner.UserID).Error)
			t.Cleanup(func() {
				require.NoError(t, DB.Exec("UPDATE balance_ledger_operations SET user_id = ? WHERE idempotency_key = ?", f.owner.UserID, "billing:preconsume:"+f.owner.RequestID).Error)
			})
		}},
		{"operation_has_hidden_foreign_detail", func(t *testing.T, f measuredRefundFixture) {
			var original BalanceLedger
			require.NoError(t, DB.First(&original, "user_id = ?", f.owner.UserID).Error)
			original.Id = 0
			original.ReferenceId += "-foreign"
			require.NoError(t, DB.Create(&original).Error)
		}},
		{"duplicate_account_with_valid_total", func(t *testing.T, f measuredRefundFixture) {
			var original BalanceLedger
			require.NoError(t, DB.First(&original, "user_id = ?", f.owner.UserID).Error)
			require.NoError(t, DB.Exec("UPDATE balance_ledger SET delta = -50, balance_after = 950 WHERE id = ?", original.Id).Error)
			original.Id, original.Delta, original.BalanceBefore, original.BalanceAfter = 0, -50, 950, 900
			require.NoError(t, DB.Create(&original).Error)
		}},
		{"source_only_refund", func(t *testing.T, f measuredRefundFixture) {
			require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
				_, _, err := CreditWalletRefundTx(tx, LedgerEntry{UserId: f.owner.UserID, Account: AccountPaid,
					Reason: LedgerReasonBillingSettle, ReferenceType: "relay", ReferenceId: f.owner.RequestID,
					RequestId: f.owner.RequestID, IdempotencyKey: fmt.Sprintf("billing:settle_refund:%s:30", f.owner.RequestID)}, 30)
				return err
			}))
		}},
		{"source_only_header", func(t *testing.T, f measuredRefundFixture) {
			entry := LedgerEntry{UserId: f.owner.UserID, Account: AccountPaid, Delta: 30, Reason: LedgerReasonBillingSettle,
				ReferenceType: "relay", ReferenceId: f.owner.RequestID, RequestId: f.owner.RequestID,
				IdempotencyKey: fmt.Sprintf("billing:settle_refund:%s:30", f.owner.RequestID), CreditShares: []LedgerShare{{AccountPaid, 30}}}
			require.NoError(t, DB.Create(&BalanceLedgerOperation{IdempotencyKey: entry.IdempotencyKey, UserId: f.owner.UserID,
				Operation: "credit", OperationSignature: ledgerOperationSignature(entry, ledgerOpCredit), TotalBefore: 900, TotalAfter: 930}).Error)
		}},
		{"original_key_replaced", func(t *testing.T, f measuredRefundFixture) {
			require.NoError(t, DB.Model(&Token{}).Where("id = ?", f.owner.TokenID).Update("key", "synthetic-replacement-credential").Error)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			tc.mutate(t, f)
			before := f.money(t)
			result, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
			require.Error(t, err)
			assert.Equal(t, BillingWalletRefundSettlement{}, result)
			assert.Equal(t, before, f.money(t), "a failed proof cannot change money, Key, usage or outbox")
			owner := f.storedOwner(t)
			assert.Equal(t, BillingSettlementReview, owner.State)
			assert.Equal(t, 70, owner.ActualQuota, "measured work remains a durable obligation")
		})
	}
}

func TestMeasuredWalletRefundRollbackPostgres(t *testing.T) {
	for _, table := range []string{"tokens", "users", "billing_projection_events"} {
		t.Run("failure_after_wallet_"+table, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			before := f.money(t)
			injected := errors.New("synthetic measured settlement failure")
			const hook = "measured-wallet-refund-failure"
			hits := 0
			callback := func(tx *gorm.DB) {
				if tx.Statement.Table != table {
					return
				}
				if table == "users" {
					updates, ok := tx.Statement.Dest.(map[string]any)
					if !ok || updates["used_quota"] == nil {
						return
					}
				}
				hits++
				tx.AddError(injected)
			}
			if table == "billing_projection_events" {
				require.NoError(t, DB.Callback().Create().Before("gorm:create").Register(hook, callback))
			} else {
				require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(hook, callback))
			}
			removed := false
			remove := func() {
				if removed {
					return
				}
				removed = true
				if table == "billing_projection_events" {
					require.NoError(t, DB.Callback().Create().Remove(hook))
				} else {
					require.NoError(t, DB.Callback().Update().Remove(hook))
				}
			}
			t.Cleanup(remove)
			result, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
			require.ErrorIs(t, err, injected)
			assert.Equal(t, 1, hits)
			assert.Equal(t, BillingWalletRefundSettlement{}, result)
			assert.Equal(t, before, f.money(t))
			assert.Equal(t, BillingSettlementReview, f.storedOwner(t).State)
			remove()
			if table == "tokens" {
				// A later transaction must read its own original evidence even
				// when the earlier transaction already validated the same rows.
				require.NoError(t, DB.Exec("UPDATE balance_ledger SET metadata = 'changed-after-rollback' WHERE user_id = ?", f.owner.UserID).Error)
				changed := f.money(t)
				rejected, retryErr := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
				require.Error(t, retryErr)
				assert.Equal(t, BillingWalletRefundSettlement{}, rejected)
				assert.Equal(t, changed, f.money(t))
				require.NoError(t, DB.Exec("UPDATE balance_ledger SET metadata = '' WHERE user_id = ?", f.owner.UserID).Error)
			}
			result, err = SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
			require.NoError(t, err)
			assert.True(t, result.Applied)
			assert.Equal(t, 930, f.money(t).User.Quota)
		})
	}
	t.Run("canceled_before_entry_keeps_held_owner", func(t *testing.T) {
		f := measuredRefundPostgresFixture(t, false)
		before := f.money(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		result, err := SettleMeasuredWalletRefund(ctx, f.owner, 70, f.recovery)
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, BillingWalletRefundSettlement{}, result)
		assert.Equal(t, before, f.money(t))
		assert.Equal(t, BillingHeld, f.storedOwner(t).State)
	})
	t.Run("ordinary_callback_cannot_reuse_earlier_source_evidence", func(t *testing.T) {
		f := measuredRefundPostgresFixture(t, false)
		before := f.money(t)
		called := false
		applied, err := SettleRecoverableBillingFinalization(t.Context(), f.owner, 70, f.recovery, func(tx *gorm.DB) error {
			called = true
			if err := tx.Exec("UPDATE balance_ledger SET metadata = 'changed-in-callback' WHERE user_id = ?", f.owner.UserID).Error; err != nil {
				return err
			}
			_, _, err := CreditWalletRefundTx(tx, LedgerEntry{UserId: f.owner.UserID, Account: AccountPaid,
				Reason: LedgerReasonBillingSettle, ReferenceType: "relay", ReferenceId: f.owner.RequestID,
				RequestId: f.owner.RequestID, IdempotencyKey: fmt.Sprintf("billing:settle_refund:%s:30", f.owner.RequestID)}, 30)
			return err
		})
		require.True(t, called)
		require.Error(t, err)
		assert.False(t, applied)
		assert.Equal(t, before, f.money(t))
	})
	for _, invalid := range []string{"", " spaced", "spaced ", strings.Repeat("q", 65)} {
		t.Run(fmt.Sprintf("invalid_request_%q", invalid), func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			before := f.money(t)
			invalidOwner := f.owner
			invalidOwner.RequestID = invalid
			result, err := SettleMeasuredWalletRefund(t.Context(), invalidOwner, 70, f.recovery)
			require.Error(t, err)
			assert.Equal(t, BillingWalletRefundSettlement{}, result)
			assert.Equal(t, before, f.money(t))
			assert.Equal(t, BillingHeld, f.storedOwner(t).State)
		})
	}
}
