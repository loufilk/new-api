package model

import (
	"database/sql"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

// Policy readers cannot replace the relation, hide rows, or edit caps. This
// check is scoped to selected writers, not ordinary reservation startup. A
// separate installer owns policy changes and serializes them with the same
// financial-user lock. Missing schema is NOT equivalent to a disabled policy.
const billingAccountAdmissionCatalogSQL = `SELECT
 c.relkind='r' AND c.relpersistence='p' AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
 AND c.relowner<>r.oid AND current_user=session_user
 AND pg_catalog.has_table_privilege(current_user,c.oid,'SELECT')
 AND NOT pg_catalog.has_table_privilege(current_user,c.oid,'INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER')
 AND NOT pg_catalog.has_any_column_privilege(current_user,c.oid,'INSERT,UPDATE')
 AND NOT pg_catalog.has_schema_privilege(current_user,'public','CREATE')
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhparent=c.oid OR i.inhrelid=c.oid)
 AND (SELECT pg_catalog.count(*) FROM pg_catalog.pg_attribute a
      WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped)=5
 AND (SELECT pg_catalog.count(*) FROM pg_catalog.pg_attribute a
      WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped AND a.attnotnull
      AND ((a.attname='user_id' AND a.atttypid='pg_catalog.int8'::pg_catalog.regtype)
        OR (a.attname='enabled' AND a.atttypid='pg_catalog.bool'::pg_catalog.regtype)
        OR (a.attname='max_pending' AND a.atttypid='pg_catalog.int4'::pg_catalog.regtype)
        OR (a.attname IN ('max_reserved_quota','revision') AND a.atttypid='pg_catalog.int8'::pg_catalog.regtype)))=5
 AND (SELECT pg_catalog.count(*) FROM pg_catalog.pg_index i
      JOIN pg_catalog.pg_attribute a ON a.attrelid=c.oid AND a.attname='user_id'
      WHERE i.indrelid=c.oid AND i.indisprimary AND i.indisunique AND i.indisvalid AND i.indisready
        AND i.indislive AND i.indnatts=1 AND i.indnkeyatts=1 AND i.indkey[0]=a.attnum
        AND i.indpred IS NULL AND i.indexprs IS NULL)=1
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_catalog.pg_roles r ON r.rolname=session_user
 WHERE n.nspname='public' AND c.relname='billing_account_admission_policies'`

func checkBillingAccountAdmissionCatalogTx(tx *gorm.DB) error {
	if _, err := billingAccountAdmissionNativeTx(tx); err != nil {
		return err
	}
	var qualified bool
	read := tx.Session(&gorm.Session{NewDB: true, Logger: logger.Discard})
	row := read.Raw(billingAccountAdmissionCatalogSQL).Row()
	if row == nil || row.Scan(&qualified) != nil || !qualified || tx.Statement.Context.Err() != nil {
		return errBillingAccountAdmissionUnqualified
	}
	return nil
}

func billingAccountAdmissionNativeTx(tx *gorm.DB) (*sql.Tx, error) {
	if tx == nil || tx.Config == nil || tx.Statement == nil || tx.Statement.Context == nil ||
		tx.Statement.Context.Err() != nil || tx.Error != nil || tx.DryRun || tx.Dialector == nil || tx.Dialector.Name() != "postgres" {
		return nil, errBillingAccountAdmissionUnqualified
	}
	native, ok := tx.Statement.ConnPool.(*sql.Tx)
	if !ok || native == nil {
		return nil, errBillingAccountAdmissionUnqualified
	}
	return native, nil
}

// Observe policy, relation privileges and transaction visibility together.
// A failed predicate yields no row, which the shared parser rejects; genuine
// absence retains the anchored NULL row. Each call executes fresh SQL inside
// the current transaction, including the post-callback and no-increase checks.
const billingAccountAdmissionQualifiedPolicySQL = billingAccountAdmissionPolicyQueryPrefix + `$1
WHERE (` + billingAccountAdmissionCatalogSQL + `) IS TRUE
 AND pg_catalog.current_setting('transaction_isolation') OPERATOR(pg_catalog.=) 'read committed'
 AND pg_catalog.current_setting('transaction_read_only') OPERATOR(pg_catalog.=) 'off'
 AND NOT pg_catalog.row_security_active('public.billing_finalizations'::pg_catalog.regclass)`

func readBillingAccountAdmissionQualifiedPolicyTx(tx *gorm.DB, userID int) (billingAdmissionPolicyRow, error) {
	native, err := billingAccountAdmissionNativeTx(tx)
	if err != nil {
		return billingAdmissionPolicyRow{}, err
	}
	args, err := billingAdmissionQueryArguments(tx, native, billingAccountAdmissionQualifiedPolicySQL, userID)
	if err != nil {
		return billingAdmissionPolicyRow{}, err
	}
	return scanBillingAccountAdmissionPolicyRow(tx.Statement.Context,
		native.QueryRowContext(tx.Statement.Context, billingAccountAdmissionQualifiedPolicySQL, args...), userID)
}

// Only reserveBillingFinalization's explicit scoped receiver can call this
// after the existing user lock and successful owner save, before outer COMMIT.
// It never charges, releases, starts another transaction, or changes its owner.
func checkScopedBillingAccountAdmissionTx(tx *gorm.DB, owner BillingFinalization) error {
	if err := checkBillingAccountAdmissionCatalogTx(tx); err != nil {
		return err
	}
	return checkBillingAccountAdmissionTx(tx, owner)
}

// Ordinary admission is independent from the sealed native Chat fixture. Its
// caller already owns the original financial-user lock in the reservation TX.
// The expected policy must still match the read-only policy table, including
// its revision and limits, on every new hold, increase and existing readback.
func checkOrdinaryBillingAccountAdmissionTx(tx *gorm.DB, owner BillingFinalization, expected BillingAccountAdmissionPolicy) error {
	if !expected.validForUser(owner.UserID) || owner.Source != "wallet" {
		return errBillingAccountAdmissionUnqualified
	}
	return checkBillingAccountAdmissionQualifiedOutstandingTx(tx, owner, expected)
}

const (
	ordinaryBillingAdmissionOwnerTable = "public.billing_finalizations"
	ordinaryBillingAdmissionUserTable  = "public.users"
)

// Like scoped recovery's SQL plumbing, qualification demands the real native
// main pool and standard model names. This helper knows nothing about the
// sealed recovery store or dispatch authority.
func ordinaryBillingAdmissionStandardPostgres(db *gorm.DB) bool {
	if db == nil || db.Config == nil || db.Statement == nil ||
		db.Error != nil || db.DryRun || db.PrepareStmt || db.DisableNestedTransaction ||
		db.Dialector == nil || db.Dialector.Name() != "postgres" ||
		!common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return false
	}
	naming, standard := db.NamingStrategy.(schema.NamingStrategy)
	return standard && naming.TablePrefix == "" && !naming.SingularTable &&
		naming.NameReplacer == nil && !naming.NoLowerCase
}

func ordinaryBillingAdmissionMainPool(main *gorm.DB) *sql.DB {
	if !ordinaryBillingAdmissionStandardPostgres(main) {
		return nil
	}
	pool, native := main.Config.ConnPool.(*sql.DB)
	if !native || pool == nil || main.Statement.ConnPool != pool {
		return nil
	}
	return pool
}

func ordinaryBillingAdmissionOpenerPool(main, opener *gorm.DB) *sql.DB {
	pool := ordinaryBillingAdmissionMainPool(main)
	if DB != main || pool == nil || !ordinaryBillingAdmissionStandardPostgres(opener) ||
		opener.Config.ConnPool != pool || opener.Statement.ConnPool != pool ||
		opener.Statement.Context == nil || opener.Statement.Context.Err() != nil {
		return nil
	}
	return pool
}

// The actual transaction must resolve the unqualified wallet and Key models to
// the same permanent public relations read by the cap. Strict current_schemas
// excludes temp/shadow namespaces and an unexpected alias order. Owner writes
// and the financial user row lock additionally use explicit public tables.
// Use catalog operators so an unexpected search path cannot redefine equality.
const ordinaryBillingAdmissionSessionSQL = `SELECT
 pg_catalog.current_schemas(true) OPERATOR(pg_catalog.=) ARRAY['pg_catalog','public']::pg_catalog.name[]
 AND current_user OPERATOR(pg_catalog.=) session_user
 AND pg_catalog.current_setting('transaction_isolation') OPERATOR(pg_catalog.=) 'read committed'
 AND pg_catalog.current_setting('transaction_read_only') OPERATOR(pg_catalog.=) 'off'
 AND NOT pg_catalog.pg_is_in_recovery()
 AND (SELECT pg_catalog.count(*) FROM pg_catalog.pg_class c
 JOIN pg_catalog.pg_namespace n ON n.oid OPERATOR(pg_catalog.=) c.relnamespace
 WHERE n.nspname OPERATOR(pg_catalog.=) 'public'
 AND c.relname OPERATOR(pg_catalog.=) ANY (ARRAY[
  'billing_finalizations','users','tokens','balance_ledger','balance_ledger_operations'
 ]::pg_catalog.name[])
 AND c.relkind OPERATOR(pg_catalog.=) 'r' AND c.relpersistence OPERATOR(pg_catalog.=) 'p'
 AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
 AND pg_catalog.to_regclass(c.relname::pg_catalog.text)::pg_catalog.oid OPERATOR(pg_catalog.=) c.oid
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i
  WHERE i.inhparent OPERATOR(pg_catalog.=) c.oid OR i.inhrelid OPERATOR(pg_catalog.=) c.oid)
 ) OPERATOR(pg_catalog.=) 5`

func qualifyOrdinaryBillingAdmissionWriterTx(tx, main *gorm.DB, pool *sql.DB) error {
	if DB != main || pool == nil || ordinaryBillingAdmissionMainPool(main) != pool ||
		!ordinaryBillingAdmissionStandardPostgres(tx) || tx.Config.ConnPool != pool ||
		tx.Statement.Context == nil || tx.Statement.Context.Err() != nil {
		return ErrBillingAccountAdmissionUnavailable
	}
	native, ok := tx.Statement.ConnPool.(*sql.Tx)
	if !ok || native == nil {
		return ErrBillingAccountAdmissionUnavailable
	}
	ctx := tx.Statement.Context
	args, err := billingAdmissionQueryArguments(tx, native, ordinaryBillingAdmissionSessionSQL)
	if err != nil {
		return err
	}
	var qualified bool
	if native.QueryRowContext(ctx, ordinaryBillingAdmissionSessionSQL, args...).Scan(&qualified) != nil ||
		!qualified || ctx.Err() != nil || DB != main || ordinaryBillingAdmissionMainPool(main) != pool {
		return ErrBillingAccountAdmissionUnavailable
	}
	return nil
}
