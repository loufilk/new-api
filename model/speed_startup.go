package model

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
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

const speedSchemaReadinessHint = "speed billing schema is not ready; run CORE_IM21_MIGRATION_MODE=migrate with the current image first"

// CheckSpeedBillingSchema is startup-only and read-only. LIMIT 0 checks the
// mapped columns; PostgreSQL additionally verifies the receipt and upsert keys
// on the exact relations the worker writes.
func CheckSpeedBillingSchema(ctx context.Context, db *gorm.DB) error {
	if db == nil {
		return ErrSpeedBillingUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if db.Dialector != nil && db.Dialector.Name() == "postgres" {
		// Retain the caller's connection/transaction, discard previous query
		// clauses, and suppress raw driver diagnostics.
		readDB := db.WithContext(ctx).Session(&gorm.Session{NewDB: true, Logger: gormlogger.Discard})
		return checkSpeedBillingPostgresSchema(readDB)
	}

	for _, value := range []any{&SpeedBillingReceipt{}, &SpeedBillingUsageBucket{}} {
		statement := &gorm.Statement{DB: db}
		if err := statement.Parse(value); err != nil {
			return err
		}
		rows, err := db.WithContext(ctx).Model(value).Select(statement.Schema.DBNames).Limit(0).Rows()
		if err != nil {
			return fmt.Errorf("%s: %w", speedSchemaReadinessHint, err)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}

func checkSpeedBillingPostgresSchema(db *gorm.DB) error {
	for _, check := range []struct {
		value   any
		purpose string
		keys    []string
		primary bool
	}{
		{&SpeedBillingReceipt{}, "event receipt primary key", []string{"event_id"}, true},
		{&SpeedBillingUsageBucket{}, "usage bucket unique arbiter", []string{
			"user_id", "bucket_at", "token_id", "channel_id", "model_name", "use_group", "node_name",
		}, false},
	} {
		statement := &gorm.Statement{DB: db}
		if err := statement.Parse(check.value); err != nil {
			return fmt.Errorf("%s: cannot resolve model for %s", speedSchemaReadinessHint, check.purpose)
		}
		ready, err := speedBillingPostgresArbiterReady(statement, check.keys, check.primary)
		if err != nil {
			return fmt.Errorf("%s: cannot verify columns and %s", speedSchemaReadinessHint, check.purpose)
		}
		if !ready {
			return fmt.Errorf("%s: missing or incompatible %s", speedSchemaReadinessHint, check.purpose)
		}
	}
	return nil
}

// Keep the real mapped SELECT and the catalog probe in one PostgreSQL
// statement: a pooled connection need not preserve session search_path across
// two statements. The referenced zero-row CTE also checks SELECT privileges
// for the columns the existing readiness test reads.
// Match the exact column set of ON CONFLICT, not index name, column order, or
// INCLUDE columns. A matching DEFERRABLE index is incompatible even alongside
// an immediate index. Plain INSERT for receipts requires the event-ID PK.
func speedBillingPostgresArbiterReady(statement *gorm.Statement, keys []string, primary bool) (bool, error) {
	table := statement.Quote(statement.Schema.Table)
	columns := make([]string, 0, len(statement.Schema.DBNames))
	for _, column := range statement.Schema.DBNames {
		columns = append(columns, statement.Quote(column))
	}
	// Only identifiers from the GORM model are interpolated, already quoted.
	const query = `
WITH speed_startup_mapped_columns AS MATERIALIZED (
	SELECT %s FROM %s LIMIT 0
), target AS (
	SELECT c.oid FROM pg_catalog.pg_class c
	WHERE c.oid = pg_catalog.to_regclass(?) AND c.relkind IN ('r', 'p')
), required AS (
	SELECT pg_catalog.array_agg(a.attnum ORDER BY a.attnum) AS key_attnums
	FROM pg_catalog.pg_attribute a
	JOIN target t ON t.oid = a.attrelid
	WHERE a.attnum > 0 AND NOT a.attisdropped
	  AND a.attname::pg_catalog.text COLLATE pg_catalog."C" = ANY (pg_catalog.string_to_array(?, ','))
	HAVING pg_catalog.count(*) = ?
)
SELECT NOT EXISTS (SELECT 1 FROM speed_startup_mapped_columns)
   AND COALESCE(pg_catalog.bool_and(i.indimmediate AND i.indisready AND i.indislive), false)
FROM pg_catalog.pg_index i
JOIN target t ON t.oid = i.indrelid
CROSS JOIN required r
WHERE i.indisvalid AND i.indisunique AND NOT i.indisexclusion
  AND i.indpred IS NULL AND i.indexprs IS NULL
  AND (NOT ? OR i.indisprimary)
  AND ARRAY(
	SELECT DISTINCT k.attnum
	FROM pg_catalog.unnest(i.indkey::pg_catalog.int2[]) WITH ORDINALITY AS k(attnum, pos)
	WHERE k.pos <= i.indnkeyatts
	ORDER BY k.attnum
  ) = r.key_attnums`
	sql := fmt.Sprintf(query, strings.Join(columns, ", "), table)
	row := statement.DB.Raw(sql, table, strings.Join(keys, ","), len(keys), primary).Row()
	if row == nil {
		return false, ErrSpeedBillingUnavailable
	}
	var ready bool
	err := row.Scan(&ready)
	return ready, err
}
