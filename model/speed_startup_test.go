package model

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSpeedBillingSchemaReadinessPostgresDoesNotWrite(t *testing.T) {
	newSpeedBillingPostgresFixture(t, 100, 0, 0)
	require.NoError(t, DB.AutoMigrate(&TokenRoutingMetric{}))
	require.NoError(t, MigrateSpeedBilling(DB), "repeating a completed schema migration must succeed")
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return CheckSpeedBillingSchema(t.Context(), tx)
	}, &sql.TxOptions{ReadOnly: true}), "serving readiness must work without write or DDL authority")
}

func TestSpeedBillingSchemaReadinessPostgresRejectsIncompleteUpgrade(t *testing.T) {
	newSpeedBillingPostgresFixture(t, 100, 0, 0)
	require.NoError(t, DB.AutoMigrate(&TokenRoutingMetric{}))
	rollback := errors.New("restore deliberately incomplete schema")
	err := DB.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, tx.Migrator().DropColumn(&SpeedBillingReceipt{}, "payload"))
		err := CheckSpeedBillingSchema(t.Context(), tx)
		require.ErrorContains(t, err, "run CORE_IM21_MIGRATION_MODE=migrate")
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	require.NoError(t, CheckSpeedBillingSchema(t.Context(), DB))
}

func TestSpeedBillingSchemaRejectsMissingDailyQuota(t *testing.T) {
	newSpeedBillingPostgresFixture(t, 100, 0, 0)
	require.NoError(t, DB.AutoMigrate(&TokenRoutingMetric{}))
	rollback := errors.New("restore daily quota")
	err := DB.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, tx.Migrator().DropColumn(&Token{}, "daily_quota"))
		require.ErrorContains(t, CheckSpeedBillingSchema(t.Context(), tx), "run CORE_IM21_MIGRATION_MODE=migrate")
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	require.NoError(t, CheckSpeedBillingSchema(t.Context(), DB))
}
