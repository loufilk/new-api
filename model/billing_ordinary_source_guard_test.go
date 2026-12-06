package model

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestOrdinaryReservationRejectsUnsupportedSourceBeforeSQL(t *testing.T) {
	// A missing DB is deliberate: unsupported sources must not reach SQL, a
	// wallet lock, or either callback. These tests must not run in parallel.
	old := DB
	DB = nil
	t.Cleanup(func() { DB = old })
	for _, source := range []string{"", "lane_paid_v1", "experimental", " wallet", "WALLET"} {
		for _, extending := range []bool{false, true} {
			t.Run(fmt.Sprintf("%q/extending=%t", source, extending), func(t *testing.T) {
				auth := BillingFinalization{RequestID: "ordinary-source-guard", UserID: 1, Source: source}
				var previous *BillingFinalization
				if extending {
					p := auth
					p.State = BillingHeld
					previous = &p
				}
				applyCalled, inspectCalled := false, false
				result, attempt, err := ReserveBillingFinalization(t.Context(), auth, previous, 10, func(*gorm.DB, *BillingFinalization) error {
					applyCalled = true
					return nil
				}, func(*gorm.DB, BillingFinalization) error {
					inspectCalled = true
					return nil
				})
				require.Error(t, err)
				code, class := BillingRefundErrorCode(err)
				require.Equal(t, "receipt_invalid", code)
				require.Equal(t, "review_required", class)
				require.Zero(t, result)
				require.Zero(t, attempt)
				require.False(t, applyCalled)
				require.False(t, inspectCalled)
			})
		}
	}
}

func TestOrdinarySourceEvidenceRejectsBeforeWalletLock(t *testing.T) {
	for _, source := range []string{"", "lane_paid_v1", "experimental", " wallet", "WALLET"} {
		t.Run(fmt.Sprintf("%q", source), func(t *testing.T) {
			receipt := BillingFinalization{RequestID: "ordinary-evidence-guard", UserID: 1, Source: source}
			// Nil transaction makes any premature lock or ledger read fail the
			// regression instead of masking it behind another database error.
			for _, err := range []error{
				validateBillingSourceTx(nil, &receipt),
				validateBillingSourceWithWalletTimingTx(nil, &receipt, nil),
			} {
				require.Error(t, err)
				code, class := BillingRefundErrorCode(err)
				require.Equal(t, "source_evidence", code)
				require.Equal(t, "review_required", class)
			}
		})
	}
}

// Run only after the operator supplies an empty, disposable PostgreSQL DB.
// This test never uses a configured service DB or falls back to SQLite.
func TestOrdinarySourceGuardPostgresCompatibility(t *testing.T) {
	dsn := os.Getenv("TEST_ORDINARY_SOURCE_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires isolated TEST_ORDINARY_SOURCE_POSTGRES_DSN")
	}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	tables, err := db.Migrator().GetTables()
	require.NoError(t, err)
	require.Empty(t, tables, "refusing a nonempty ordinary-source regression database")
	oldDB, oldRedis := DB, common.RedisEnabled
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	DB, common.RedisEnabled = db, false
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	t.Cleanup(func() { DB, common.RedisEnabled = oldDB, oldRedis; common.SetDatabaseTypes(oldMain, oldLog) })
	require.NoError(t, db.AutoMigrate(&User{}, &Token{}, &BillingFinalization{}, &BalanceLedgerOperation{}, &BalanceLedger{}))
	user := User{Username: "ordinary-source-compat", AffCode: "ordinary-source-compat", Status: common.UserStatusEnabled, Quota: 100, QuotaPaid: 100}
	require.NoError(t, db.Create(&user).Error)

	t.Run("supported_initial_sources_reach_atomic_callback", func(t *testing.T) {
		// The subscription identity is filled by the callback, not required on
		// the initial authorization. Do not replace the source-only guard with
		// full receipt validation before that callback.
		for _, source := range []string{"wallet", "subscription"} {
			auth := BillingFinalization{RequestID: "supported-" + source, UserID: user.Id, Source: source}
			stop := errors.New("synthetic stop before source mutation")
			calls := 0
			_, attempt, err := ReserveBillingFinalization(t.Context(), auth, nil, 10, func(*gorm.DB, *BillingFinalization) error {
				calls++
				return stop
			})
			require.ErrorIs(t, err, stop)
			require.Equal(t, 1, calls)
			require.Zero(t, attempt)
			var owners int64
			require.NoError(t, db.Model(&BillingFinalization{}).Where("request_id = ?", auth.RequestID).Count(&owners).Error)
			require.Zero(t, owners, "callback failure must roll back its ordinary owner")
		}
	})

	t.Run("zero_wallet_hold_keeps_normal_finalization", func(t *testing.T) {
		auth := BillingFinalization{RequestID: "supported-zero-wallet", UserID: user.Id, Source: "wallet"}
		held, attempt, err := ReserveBillingFinalization(t.Context(), auth, nil, 0, func(*gorm.DB, *BillingFinalization) error { return nil })
		require.NoError(t, err)
		require.True(t, attempt.Applied)
		applied, err := SettleBillingFinalization(t.Context(), held, 0, func(*gorm.DB) error { return nil })
		require.NoError(t, err)
		require.True(t, applied)
		applied, err = SettleBillingFinalization(t.Context(), held, 0, func(*gorm.DB) error {
			return errors.New("replay must not repeat callback")
		})
		require.NoError(t, err)
		require.False(t, applied)
	})

	t.Run("legacy_task_token_dto_does_not_need_source", func(t *testing.T) {
		token := Token{UserId: user.Id, Key: "synthetic-legacy-task-key", Status: common.TokenStatusEnabled, RemainQuota: 100, UsedQuota: 20}
		require.NoError(t, db.Create(&token).Error)
		partial := BillingFinalization{UserID: user.Id, TokenID: token.Id, TokenFingerprint: BillingTokenFingerprint(token.Key)}
		require.Empty(t, partial.Source)
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return ApplyBillingTokenDeltaTx(tx, &partial, -10) }))
		var after Token
		require.NoError(t, db.First(&after, token.Id).Error)
		require.Equal(t, 90, after.RemainQuota)
		require.Equal(t, 30, after.UsedQuota)
	})
	var after User
	require.NoError(t, db.First(&after, user.Id).Error)
	require.Equal(t, user.Quota, after.Quota)
	require.Equal(t, user.QuotaPaid, after.QuotaPaid)
}
