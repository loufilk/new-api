package model

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var ErrBillingAccountAdmissionConfigurationRequired = errors.New("account admission configuration is required for this database")

// CheckBillingAccountAdmissionStartup prevents an omitted process manifest from
// creating an ordinary writer alongside an installed admission epoch. An epoch
// schema also fences startup while all policies are disabled or being prepared.
// Before epoch installation, a visible, disabled policy table remains inert.
// This check creates no configuration, policy, permission or financial state.
func CheckBillingAccountAdmissionStartup(ctx context.Context, db *gorm.DB, raw string) error {
	if raw != "" {
		// The configured path performs full artifact/epoch qualification later,
		// after options load and before ingress or financial workers can start.
		return nil
	}
	if ctx == nil || ctx.Err() != nil || db == nil || db.Config == nil || db.Dialector == nil || db.Error != nil || db.DryRun {
		return ErrBillingAccountAdmissionUnavailable
	}
	if db.Dialector.Name() != "postgres" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := db.Session(&gorm.Session{NewDB: true, Logger: logger.Discard}).WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var hasEpoch bool
		var relationOID int64
		row := tx.Raw(`SELECT
 EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname='newapi_account_admission_control_v1'),
 coalesce(pg_catalog.to_regclass('public.billing_account_admission_policies')::pg_catalog.int8,0)`).Row()
		if row == nil || row.Scan(&hasEpoch, &relationOID) != nil || ctx.Err() != nil {
			return ErrBillingAccountAdmissionUnavailable
		}
		if hasEpoch {
			return ErrBillingAccountAdmissionConfigurationRequired
		}
		if relationOID == 0 {
			return nil
		}
		// Reading the concrete relation takes its ACCESS SHARE lock. Observe
		// its identity/visibility and activation in this same statement, so an
		// intervening replacement or RLS change cannot hide an enabled policy.
		var enabled, visibleFlag bool
		row = tx.Raw(`SELECT
 c.oid::pg_catalog.int8=? AND c.relkind='r' AND c.relpersistence='p' AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
  AND pg_catalog.has_table_privilege(current_user,c.oid,'SELECT')
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhparent=c.oid OR i.inhrelid=c.oid)
  AND EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a WHERE a.attrelid=c.oid AND a.attname='enabled'
   AND a.attnum>0 AND NOT a.attisdropped AND a.attnotnull AND a.atttypid='pg_catalog.bool'::pg_catalog.regtype),
 EXISTS (SELECT 1 FROM public.billing_account_admission_policies WHERE enabled IS DISTINCT FROM false),
 EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname='newapi_account_admission_control_v1')
FROM pg_catalog.pg_class c WHERE c.oid=pg_catalog.to_regclass('public.billing_account_admission_policies')`, relationOID).Row()
		if row == nil || row.Scan(&visibleFlag, &enabled, &hasEpoch) != nil || !visibleFlag || ctx.Err() != nil {
			return ErrBillingAccountAdmissionUnavailable
		}
		if enabled || hasEpoch {
			return ErrBillingAccountAdmissionConfigurationRequired
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted, ReadOnly: true})
	if errors.Is(err, ErrBillingAccountAdmissionConfigurationRequired) {
		return ErrBillingAccountAdmissionConfigurationRequired
	}
	if err != nil || ctx.Err() != nil {
		return ErrBillingAccountAdmissionUnavailable
	}
	return nil
}
