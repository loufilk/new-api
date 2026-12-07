package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func measuredRefundEmptyBonusProof(t *testing.T, userID int) (bool, error) {
	t.Helper()
	var empty bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		user, err := (*walletLockTiming)(nil).lockFinancialUserRecord(tx, userID)
		if err != nil {
			return err
		}
		empty, err = measuredWalletRefundEmptyBonusTx(tx, user)
		return err
	})
	return empty, err
}

func measuredRefundBonusGrant(userID int, suffix string) LedgerEntry {
	return LedgerEntry{UserId: userID, Account: AccountBonus, Delta: 5,
		Reason: LedgerReasonSignupBonus, ReferenceType: "qa", ReferenceId: suffix,
		IdempotencyKey: fmt.Sprintf("measured-refund-bonus:%d:%s", userID, suffix)}
}

func TestMeasuredWalletRefundBonusMaintenancePostgres(t *testing.T) {
	for _, mode := range []string{"empty", "missing_account", "negative_account_cutover", "negative_account_created",
		"null_account_cutover", "null_account_created", "legacy_bonus_needs_import", "available_bonus", "expired_bonus", "revoked_bonus",
		"zero_available_history", "orphan_state", "orphan_lot", "missing_account_with_lot", "negative_state", "negative_wallet_bonus"} {
		t.Run(mode, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			wantBonus, wantError := 0, false
			switch mode {
			case "missing_account", "legacy_bonus_needs_import", "missing_account_with_lot":
				require.NoError(t, DB.Exec("DELETE FROM bonus_source_accounts WHERE user_id = ?", f.owner.UserID).Error)
			case "negative_account_cutover":
				require.NoError(t, DB.Exec("UPDATE bonus_source_accounts SET cutover_ledger_id = -1 WHERE user_id = ?", f.owner.UserID).Error)
			case "negative_account_created":
				require.NoError(t, DB.Exec("UPDATE bonus_source_accounts SET created_at = -1 WHERE user_id = ?", f.owner.UserID).Error)
			case "null_account_cutover":
				require.NoError(t, DB.Exec("UPDATE bonus_source_accounts SET cutover_ledger_id = NULL WHERE user_id = ?", f.owner.UserID).Error)
			case "null_account_created":
				require.NoError(t, DB.Exec("UPDATE bonus_source_accounts SET created_at = NULL WHERE user_id = ?", f.owner.UserID).Error)
			}
			if mode == "available_bonus" || mode == "expired_bonus" || mode == "revoked_bonus" {
				_, err := CreditQuota(measuredRefundBonusGrant(f.owner.UserID, mode))
				require.NoError(t, err)
				wantBonus = 5
				if mode == "expired_bonus" {
					wantBonus = 0
					require.NoError(t, DB.Exec("UPDATE bonus_source_lots SET expires_at = 1 WHERE user_id = ?", f.owner.UserID).Error)
				}
				if mode == "revoked_bonus" {
					wantBonus = 0
					require.NoError(t, DB.Exec("UPDATE bonus_source_lots SET revocable = true WHERE user_id = ?", f.owner.UserID).Error)
					require.NoError(t, DB.Exec("UPDATE bonus_source_states SET revocation_active = true WHERE user_id = ?", f.owner.UserID).Error)
				}
			}
			if mode == "legacy_bonus_needs_import" {
				wantBonus = 5
				require.NoError(t, DB.Model(&User{}).Where("id = ?", f.owner.UserID).
					Updates(map[string]any{"quota": 905, "quota_bonus": 5}).Error)
			}
			if mode == "zero_available_history" || mode == "orphan_lot" || mode == "negative_state" || mode == "missing_account_with_lot" {
				lot := BonusSourceLot{UserID: f.owner.UserID, SourceKey: fmt.Sprintf("history:%d", f.owner.UserID),
					Kind: "qa", GrantQuota: 5, ExpiresAt: 1, RefundTerms: "restore_original_expiry"}
				require.NoError(t, DB.Create(&lot).Error)
				if mode == "zero_available_history" {
					require.NoError(t, DB.Create(&BonusSourceState{LotID: lot.ID, UserID: f.owner.UserID, Expired: 5}).Error)
				} else if mode == "negative_state" {
					require.NoError(t, DB.Create(&BonusSourceState{LotID: lot.ID, UserID: f.owner.UserID, Available: -1}).Error)
					wantError = true
				} else {
					wantError = true
				}
			}
			if mode == "orphan_state" {
				require.NoError(t, DB.Create(&BonusSourceState{LotID: int64(f.owner.UserID) + 1_000_000_000, UserID: f.owner.UserID}).Error)
				wantError = true
			}
			if mode == "negative_wallet_bonus" {
				require.NoError(t, DB.Model(&User{}).Where("id = ?", f.owner.UserID).
					Updates(map[string]any{"quota": 899, "quota_bonus": -1}).Error)
				wantError = true
			}
			empty, err := measuredRefundEmptyBonusProof(t, f.owner.UserID)
			if mode == "negative_wallet_bonus" {
				require.ErrorIs(t, err, ErrBonusSourceInvariant)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, mode == "empty", empty, "only the complete empty default source set may skip maintenance")
			before := f.money(t)
			result, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
			if wantError {
				require.ErrorIs(t, err, ErrBonusSourceInvariant)
				assert.Equal(t, BillingWalletRefundSettlement{}, result)
				assert.Equal(t, before, f.money(t))
				assert.Equal(t, BillingSettlementReview, f.storedOwner(t).State)
				if mode == "missing_account_with_lot" {
					var accounts int64
					require.NoError(t, DB.Model(&BonusSourceAccount{}).Where("user_id = ?", f.owner.UserID).Count(&accounts).Error)
					assert.Zero(t, accounts, "an unexplained historical lot does not authorize legacy account creation")
				}
				return
			}
			require.NoError(t, err)
			require.True(t, result.Applied)
			after := f.money(t)
			assert.Equal(t, 930+wantBonus, after.User.Quota)
			assert.Equal(t, 930, after.User.QuotaPaid)
			assert.Equal(t, wantBonus, after.User.QuotaBonus)
			require.Len(t, after.Keys, 1)
			assert.Equal(t, 930, after.Keys[0].RemainQuota)
			assert.Equal(t, 70, after.User.UsedQuota)
			require.Len(t, after.Projection, 1)
			var account struct{ CutoverLedgerID, CreatedAt sql.NullInt64 }
			require.NoError(t, DB.Model(&BonusSourceAccount{}).Where("user_id = ?", f.owner.UserID).Take(&account).Error)
			switch mode {
			case "missing_account", "legacy_bonus_needs_import":
				assert.True(t, account.CutoverLedgerID.Valid)
				assert.Positive(t, account.CutoverLedgerID.Int64, "the original one-time account creation still runs")
			case "negative_account_cutover":
				assert.Equal(t, sql.NullInt64{Int64: -1, Valid: true}, account.CutoverLedgerID)
			case "negative_account_created":
				assert.Equal(t, sql.NullInt64{Int64: -1, Valid: true}, account.CreatedAt)
			case "null_account_cutover":
				assert.False(t, account.CutoverLedgerID.Valid)
			case "null_account_created":
				assert.False(t, account.CreatedAt.Valid)
			}
			if mode == "legacy_bonus_needs_import" {
				var lot BonusSourceLot
				require.NoError(t, DB.Where("user_id = ?", f.owner.UserID).Take(&lot).Error)
				assert.Equal(t, "legacy_nonexpiring", lot.Kind)
				assert.Equal(t, 5, lot.GrantQuota)
				require.Len(t, after.Bonus, 1)
				assert.Equal(t, 5, after.Bonus[0].Available)
			}
			if mode == "expired_bonus" || mode == "zero_available_history" {
				require.Len(t, after.Bonus, 1)
				assert.Equal(t, 5, after.Bonus[0].Expired)
				assert.Zero(t, after.Bonus[0].Available)
			}
			if mode == "revoked_bonus" {
				require.Len(t, after.Bonus, 1)
				assert.Equal(t, 5, after.Bonus[0].Revoked)
				assert.Zero(t, after.Bonus[0].Available)
			}
		})
	}
}

func TestMeasuredWalletRefundEmptyBonusVisibilityPostgres(t *testing.T) {
	for _, mode := range []string{"rls_accounts", "rls_states", "rls_lots", "filtered_view", "temporary_shadow", "inheritance"} {
		t.Run(mode, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			rollback := errors.New("rollback visibility fixture DDL")
			err := DB.Transaction(func(tx *gorm.DB) error {
				user, err := (*walletLockTiming)(nil).lockFinancialUserRecord(tx, f.owner.UserID)
				if err != nil {
					return err
				}
				switch mode {
				case "rls_accounts", "rls_states", "rls_lots":
					table := map[string]string{"rls_accounts": "bonus_source_accounts", "rls_states": "bonus_source_states", "rls_lots": "bonus_source_lots"}[mode]
					if mode == "rls_states" {
						if err := tx.Create(&BonusSourceState{LotID: int64(user.Id) + 1_000_000_000, UserID: user.Id}).Error; err != nil {
							return err
						}
					}
					if mode == "rls_lots" {
						if err := tx.Create(&BonusSourceLot{UserID: user.Id, SourceKey: fmt.Sprintf("hidden:%d", user.Id), Kind: "qa", GrantQuota: 5}).Error; err != nil {
							return err
						}
					}
					if err := tx.Exec("ALTER TABLE public." + table + " ENABLE ROW LEVEL SECURITY").Error; err != nil {
						return err
					}
					if err := tx.Exec("ALTER TABLE public." + table + " FORCE ROW LEVEL SECURITY").Error; err != nil {
						return err
					}
					if err := tx.Exec("CREATE POLICY measured_refund_hidden ON public." + table + " USING (false)").Error; err != nil {
						return err
					}
				case "filtered_view":
					if err := tx.Create(&BonusSourceState{LotID: int64(user.Id) + 1_000_000_000, UserID: user.Id}).Error; err != nil {
						return err
					}
					if err := tx.Exec("ALTER TABLE public.bonus_source_states RENAME TO measured_refund_hidden_states").Error; err != nil {
						return err
					}
					if err := tx.Exec("CREATE VIEW public.bonus_source_states AS SELECT * FROM public.measured_refund_hidden_states WHERE false").Error; err != nil {
						return err
					}
				case "temporary_shadow":
					if err := tx.Exec("CREATE TEMP TABLE bonus_source_lots (LIKE public.bonus_source_lots) ON COMMIT DROP").Error; err != nil {
						return err
					}
				case "inheritance":
					if err := tx.Exec("CREATE TABLE public.measured_refund_child_lots () INHERITS (public.bonus_source_lots)").Error; err != nil {
						return err
					}
				}
				empty, err := measuredWalletRefundEmptyBonusTx(tx, user)
				if err != nil {
					return err
				}
				assert.False(t, empty, "a filtered or non-default relation cannot prove the complete set is empty")
				return rollback
			})
			require.ErrorIs(t, err, rollback)
			empty, err := measuredRefundEmptyBonusProof(t, f.owner.UserID)
			require.NoError(t, err)
			assert.True(t, empty, "rolling back the schema fixture restores the exact original proof")
		})
	}
	t.Run("SQL_failure_is_not_a_missing_account", func(t *testing.T) {
		f := measuredRefundPostgresFixture(t, false)
		before := f.money(t)
		require.NoError(t, DB.Exec("ALTER TABLE public.bonus_source_accounts RENAME COLUMN cutover_ledger_id TO measured_refund_unreadable_cutover").Error)
		t.Cleanup(func() {
			require.NoError(t, DB.Exec("ALTER TABLE public.bonus_source_accounts RENAME COLUMN measured_refund_unreadable_cutover TO cutover_ledger_id").Error)
		})
		result, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
		var pgError *pgconn.PgError
		require.ErrorAs(t, err, &pgError)
		assert.Equal(t, "42703", pgError.Code)
		assert.Equal(t, BillingWalletRefundSettlement{}, result)
		assert.Equal(t, before, f.money(t))
		assert.Equal(t, BillingSettlementReview, f.storedOwner(t).State)
	})
}

func TestMeasuredWalletRefundSingleUserReadPostgres(t *testing.T) {
	t.Run("one_full_lock_read_then_original_accounting", func(t *testing.T) {
		f := measuredRefundPostgresFixture(t, false)
		const hook = "measured-refund-user-read-count"
		reads, bonusReads := 0, 0
		require.NoError(t, DB.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "users" {
				reads++
				assert.Empty(t, tx.Statement.Selects)
				_, locked := tx.Statement.Clauses["FOR"]
				assert.True(t, locked)
			}
			if strings.HasPrefix(tx.Statement.Table, "bonus_source_") {
				bonusReads++
			}
		}))
		t.Cleanup(func() { _ = DB.Callback().Query().Remove(hook) })
		result, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
		require.NoError(t, DB.Callback().Query().Remove(hook))
		require.NoError(t, err)
		assert.True(t, result.Applied)
		assert.Equal(t, 1, reads)
		assert.Zero(t, bonusReads, "the native empty-set proof replaces all four full maintenance reads")
		assert.Equal(t, 930, f.money(t).User.Quota)
	})
	for _, mode := range []string{"existing", "soft_deleted", "hard_deleted"} {
		t.Run(mode, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			if mode == "soft_deleted" {
				require.NoError(t, DB.Delete(&User{}, f.owner.UserID).Error)
			}
			if mode == "hard_deleted" {
				require.NoError(t, DB.Unscoped().Delete(&User{}, f.owner.UserID).Error)
			}
			timing := &walletLockTiming{started: time.Now()}
			err := DB.Transaction(func(tx *gorm.DB) error {
				user, err := timing.lockFinancialUserRecord(tx, f.owner.UserID)
				if err == nil {
					assert.Equal(t, f.owner.UserID, user.Id)
					assert.Equal(t, 900, user.QuotaPaid)
				}
				return err
			})
			if mode == "existing" {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			}
			assert.Equal(t, mode == "existing", timing.lockAcquired)
			assert.False(t, timing.lockQueryStarted.IsZero())
			assert.False(t, timing.lockReturned.Before(timing.lockQueryStarted))
		})
	}
	t.Run("generic_ledger_keeps_full_maintenance", func(t *testing.T) {
		f := measuredRefundPostgresFixture(t, false)
		const hook = "measured-refund-generic-bonus-read"
		var readTables, dryRunTables []string
		require.NoError(t, DB.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
			if strings.HasPrefix(tx.Statement.Table, "bonus_source_") {
				// GORM invokes Query callbacks while building the expiry
				// states subquery. That DryRun is part of the lots statement,
				// rather than a fifth database round trip.
				if tx.DryRun {
					dryRunTables = append(dryRunTables, tx.Statement.Table)
					return
				}
				readTables = append(readTables, tx.Statement.Table)
			}
		}))
		t.Cleanup(func() { _ = DB.Callback().Query().Remove(hook) })
		_, err := CreditQuota(LedgerEntry{UserId: f.owner.UserID, Account: AccountPaid, Delta: 1,
			Reason: LedgerReasonAdminAdd, IdempotencyKey: fmt.Sprintf("generic-refund-scope:%d", f.owner.UserID)})
		require.NoError(t, DB.Callback().Query().Remove(hook))
		require.NoError(t, err)
		assert.Equal(t, []string{"bonus_source_accounts", "bonus_source_states", "bonus_source_lots", "bonus_source_lots"}, readTables)
		assert.Equal(t, []string{"bonus_source_states"}, dryRunTables)
		assert.Equal(t, 901, f.money(t).User.Quota)
	})
}

type measuredRefundBonusContextKey struct{}

func TestMeasuredWalletRefundBonusConcurrentGrantPostgres(t *testing.T) {
	for _, mode := range []string{"grant_commits_before_refund_lock", "grant_waits_for_refund_commit"} {
		t.Run(mode, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			var wg sync.WaitGroup
			release := make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			var blocker *gorm.DB
			const queryHook, createHook = "measured-refund-concurrent-user", "measured-refund-concurrent-operation"
			t.Cleanup(func() {
				cancel()
				unblock()
				if blocker != nil {
					_ = blocker.Rollback().Error
				}
				wg.Wait()
				_ = DB.Callback().Query().Remove(queryHook)
				_ = DB.Callback().Create().Remove(createHook)
			})
			pids := make(chan int, 2)
			require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(queryHook, func(tx *gorm.DB) {
				if tx.Statement.Table != "users" || tx.Statement.Context.Value(measuredRefundBonusContextKey{}) != "waiter" {
					return
				}
				native, err := billingAccountAdmissionNativeTx(tx)
				var pid int
				if err == nil {
					err = native.QueryRowContext(tx.Statement.Context, "SELECT pg_backend_pid()").Scan(&pid)
				}
				if err != nil {
					tx.AddError(err)
					return
				}
				select {
				case pids <- pid:
				default:
				}
			}))
			refundResult, grantResult := make(chan error, 1), make(chan error, 1)
			refundContext, grantContext := ctx, ctx
			if mode == "grant_commits_before_refund_lock" {
				blocker = DB.WithContext(ctx).Begin()
				require.NoError(t, blocker.Error)
				_, err := CreditQuotaTx(blocker, measuredRefundBonusGrant(f.owner.UserID, mode))
				require.NoError(t, err)
				refundContext = context.WithValue(ctx, measuredRefundBonusContextKey{}, "waiter")
			} else {
				reached := make(chan struct{}, 1)
				require.NoError(t, DB.Callback().Create().Before("gorm:create").Register(createHook, func(tx *gorm.DB) {
					op, ok := tx.Statement.Dest.(*BalanceLedgerOperation)
					if !ok || op.IdempotencyKey != fmt.Sprintf("billing:settle_refund:%s:30", f.owner.RequestID) {
						return
					}
					select {
					case reached <- struct{}{}:
					default:
					}
					select {
					case <-release:
					case <-ctx.Done():
						tx.AddError(ctx.Err())
					}
				}))
				grantContext = context.WithValue(ctx, measuredRefundBonusContextKey{}, "waiter")
				defer unblock()
				wg.Go(func() {
					_, err := SettleMeasuredWalletRefund(refundContext, f.owner, 70, f.recovery)
					refundResult <- err
				})
				select {
				case <-reached:
				case <-ctx.Done():
					require.NoError(t, ctx.Err())
				}
				wg.Go(func() {
					grantResult <- DB.WithContext(grantContext).Transaction(func(tx *gorm.DB) error {
						_, err := CreditQuotaTx(tx, measuredRefundBonusGrant(f.owner.UserID, mode))
						return err
					})
				})
			}
			if mode == "grant_commits_before_refund_lock" {
				wg.Go(func() {
					_, err := SettleMeasuredWalletRefund(refundContext, f.owner, 70, f.recovery)
					refundResult <- err
				})
			}
			var waiter int
			select {
			case waiter = <-pids:
			case <-ctx.Done():
				require.NoError(t, ctx.Err())
			}
			require.Eventually(t, func() bool {
				var waiting bool
				return DB.Raw("SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE pid = ? AND wait_event_type = 'Lock')", waiter).Scan(&waiting).Error == nil && waiting
			}, 2*time.Second, 10*time.Millisecond, "the real competing writer must wait on the original financial user lock")
			if blocker != nil {
				require.NoError(t, blocker.Commit().Error)
			} else {
				unblock()
			}
			wg.Wait()
			require.NoError(t, <-refundResult)
			if blocker == nil {
				require.NoError(t, <-grantResult)
			}
			after := f.money(t)
			assert.Equal(t, 935, after.User.Quota)
			assert.Equal(t, 930, after.User.QuotaPaid)
			assert.Equal(t, 5, after.User.QuotaBonus)
			require.Len(t, after.Bonus, 1)
			assert.Equal(t, 5, after.Bonus[0].Available)
			assert.Equal(t, 930, after.Keys[0].RemainQuota)
			require.Len(t, after.Projection, 1)
			assert.Equal(t, BillingSettled, f.storedOwner(t).State)
		})
	}
}
