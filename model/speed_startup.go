package model

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// InitSpeedDatabases prepares the application pools before any runtime starts.
// Only the explicit migrator (or the legacy combined/master auto-migration
// path) may perform DDL. Scaling a gateway/admin or restarting a managed worker
// must not require schema ownership or contend with another AutoMigrate.
func InitSpeedDatabases(migrate bool) error {
	if err := initDB(migrate, !migrate); err != nil {
		return fmt.Errorf("initialize speed primary database: %w", err)
	}
	if err := initLogDB(migrate); err != nil {
		return fmt.Errorf("initialize speed log database: %w", err)
	}
	if migrate {
		if err := MigrateSpeedBilling(DB); err != nil {
			return fmt.Errorf("migrate speed billing schema: %w", err)
		}
		if err := MigrateRetiredFrontendOptions(); err != nil {
			return fmt.Errorf("migrate retired frontend options: %w", err)
		}
	}
	return CheckSpeedBillingSchema(context.Background(), DB)
}

// CheckSpeedBillingSchema is a startup-only read. Selecting every mapped
// column with LIMIT 0 catches an incomplete upgrade before a gateway accepts
// traffic; HasTable alone would accept an older, incompatible table shape.
func CheckSpeedBillingSchema(ctx context.Context, db *gorm.DB) error {
	if db == nil {
		return ErrSpeedBillingUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Serving with an old token table would silently treat a configured
	// daily limit as unlimited. Probe the new admission and audit tables
	// before accepting ingress, without granting the runtime DDL rights.
	for _, value := range []any{&SpeedBillingReceipt{}, &SpeedBillingUsageBucket{}, &Token{}, &TokenDailyUsage{}, &TokenDailyHold{}, &GroupKeyTransfer{}, &Channel{}, &TokenRoutingMetric{}} {
		statement := &gorm.Statement{DB: db}
		if err := statement.Parse(value); err != nil {
			return err
		}
		rows, err := db.WithContext(ctx).Model(value).Select(statement.Schema.DBNames).Limit(0).Rows()
		if err != nil {
			return fmt.Errorf("speed billing schema is not ready; run CORE_IM21_MIGRATION_MODE=migrate with the current image first: %w", err)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}
