package model

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	"gorm.io/gorm"
)

var ErrBillingProjectionReadiness = errors.New("billing shadow projection not ready; verify primary PostgreSQL schema-v1 and role privileges")

// CheckBillingProjectionProducerReady is a startup prerequisite, not a schema
// installer or an assertion that every historical/legacy writer emits events.
// OFF remains a zero-query no-op, including for an uninitialised database.
func CheckBillingProjectionProducerReady(ctx context.Context, db *gorm.DB) error {
	if os.Getenv("BILLING_SHADOW_PROJECTION_ENABLED") != "true" {
		return nil
	}
	return checkBillingProjectionReady(ctx, db, false)
}

// CheckBillingProjectionWorkerReady validates the standalone PG worker before
// it processes its first batch. This does not qualify the separate CH exporter.
func CheckBillingProjectionWorkerReady(ctx context.Context, db *gorm.DB) error {
	return checkBillingProjectionReady(ctx, db, true)
}

type projectionReadyColumn struct {
	table, name, kind string
	notNull           bool
}

// This is the exact existing additive v1 schema, not a new migration version.
// Do not infer it from table names, a projection ACK, or an old test result.
var projectionReadyV1 = map[string]map[string]string{
	"billing_projection_events": {
		"request_id": "character varying(64)", "user_id": "bigint", "token_id": "bigint",
		"source": "character varying(16)", "actual_quota": "bigint", "settled_at": "bigint",
		"version": "bigint", "payload_hash": "character varying(64)", "delivered_at": "bigint", "created_at": "bigint",
	},
	"billing_projection_applied": {"request_id": "character varying(64)", "payload_hash": "character varying(64)"},
	"billing_projection_buckets": {
		"bucket_start": "bigint", "user_id": "bigint", "token_id": "bigint",
		"source": "character varying(16)", "request_count": "bigint", "total_quota": "bigint",
	},
}

func validProjectionReadyColumns(columns []projectionReadyColumn) bool {
	if len(columns) != 18 {
		return false
	}
	seen := make(map[string]bool, len(columns))
	for _, column := range columns {
		key := column.table + "/" + column.name
		if seen[key] || !column.notNull || projectionReadyV1[column.table][column.name] != column.kind || column.kind == "" {
			return false
		}
		seen[key] = true
	}
	return true
}

const projectionReadyRelationSQL = `SELECT c.relname,
 c.relkind = 'r' AND c.relpersistence = 'p' AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
 AND pg_catalog.to_regclass(c.relname)::oid = c.oid
 AND pg_catalog.has_schema_privilege(n.oid, 'USAGE')
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_trigger t WHERE t.tgrelid=c.oid AND NOT t.tgisinternal)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_rewrite r WHERE r.ev_class=c.oid),
 pg_catalog.has_table_privilege(c.oid, 'SELECT'),
 pg_catalog.has_table_privilege(c.oid, 'INSERT'),
 pg_catalog.has_table_privilege(c.oid, 'UPDATE')
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname='public' AND c.relname IN
 ('billing_projection_events','billing_projection_applied','billing_projection_buckets')
 ORDER BY c.relname LIMIT 4`

const projectionReadyColumnSQL = `SELECT c.relname, a.attname, pg_catalog.format_type(a.atttypid,a.atttypmod),
 a.attnotnull AND a.attgenerated='' AND a.attidentity=''
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_catalog.pg_attribute a ON a.attrelid=c.oid
 WHERE n.nspname='public' AND c.relname IN
 ('billing_projection_events','billing_projection_applied','billing_projection_buckets')
 AND a.attnum>0 AND NOT a.attisdropped ORDER BY c.relname,a.attnum LIMIT 19`

// Need the same immediate uniqueness used by ON CONFLICT and a valid pending
// index. Names alone are not evidence. No EXPLAIN ANALYZE or table scan occurs.
const projectionReadyIndexSQL = `SELECT c.relname, i.indisprimary,
 pg_catalog.string_agg(a.attname,',' ORDER BY k.position)
 FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid=i.indrelid
 JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_catalog.pg_class ix ON ix.oid=i.indexrelid
 JOIN pg_catalog.pg_am am ON am.oid=ix.relam
 CROSS JOIN LATERAL pg_catalog.unnest(i.indkey) WITH ORDINALITY k(attnum,position)
 JOIN pg_catalog.pg_attribute a ON a.attrelid=c.oid AND a.attnum=k.attnum
 WHERE n.nspname='public' AND c.relname IN
 ('billing_projection_events','billing_projection_applied','billing_projection_buckets')
 AND am.amname='btree' AND i.indisvalid AND i.indisready AND i.indislive AND i.indimmediate
 AND i.indpred IS NULL AND i.indexprs IS NULL AND i.indnkeyatts=i.indnatts
 GROUP BY c.relname,i.indexrelid,i.indisprimary ORDER BY c.relname,i.indexrelid LIMIT 32`

func checkBillingProjectionReady(ctx context.Context, db *gorm.DB, worker bool) error {
	if ctx == nil || ctx.Err() != nil || db == nil || db.Config == nil || db.Dialector == nil || db.Statement == nil || requireProjectionPostgres(db) != nil {
		return ErrBillingProjectionReadiness
	}
	// Bind the already-configured main DB pool, without resolver callbacks,
	// inherited filters, a caller transaction or a fallback to another database.
	pool, ok := db.Config.ConnPool.(*sql.DB)
	if !ok || pool == nil || db.Statement.ConnPool != pool {
		return ErrBillingProjectionReadiness
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tx, err := pool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return ErrBillingProjectionReadiness
	}
	defer tx.Rollback()
	for _, query := range []string{"SET LOCAL statement_timeout = '2s'", "SET LOCAL lock_timeout = '500ms'", "SET LOCAL idle_in_transaction_session_timeout = '3s'"} {
		if _, err := tx.ExecContext(ctx, query); err != nil {
			return ErrBillingProjectionReadiness
		}
	}
	var primary bool
	if tx.QueryRowContext(ctx, `SELECT NOT pg_catalog.pg_is_in_recovery()
 AND pg_catalog.current_setting('default_transaction_read_only')='off'
 AND pg_catalog.current_setting('transaction_read_only')='on'
 AND pg_catalog.current_setting('transaction_isolation')='repeatable read'`).Scan(&primary) != nil || !primary {
		return ErrBillingProjectionReadiness
	}
	rows, err := tx.QueryContext(ctx, projectionReadyRelationSQL)
	if err != nil {
		return ErrBillingProjectionReadiness
	}
	seen := make(map[string]bool)
	for rows.Next() {
		var name string
		var valid, read, insert, update bool
		if rows.Scan(&name, &valid, &read, &insert, &update) != nil || !valid || projectionReadyV1[name] == nil || seen[name] ||
			(worker && (!read || (name != "billing_projection_events" && !insert) || (name != "billing_projection_applied" && !update))) ||
			(!worker && name == "billing_projection_events" && (!read || !insert)) {
			rows.Close()
			return ErrBillingProjectionReadiness
		}
		seen[name] = true
	}
	readErr, closeErr := rows.Err(), rows.Close()
	if readErr != nil || closeErr != nil || len(seen) != 3 {
		return ErrBillingProjectionReadiness
	}
	rows, err = tx.QueryContext(ctx, projectionReadyColumnSQL)
	if err != nil {
		return ErrBillingProjectionReadiness
	}
	columns := make([]projectionReadyColumn, 0, 18)
	for rows.Next() {
		var column projectionReadyColumn
		if len(columns) >= 18 || rows.Scan(&column.table, &column.name, &column.kind, &column.notNull) != nil {
			rows.Close()
			return ErrBillingProjectionReadiness
		}
		columns = append(columns, column)
	}
	readErr, closeErr = rows.Err(), rows.Close()
	if readErr != nil || closeErr != nil || !validProjectionReadyColumns(columns) {
		return ErrBillingProjectionReadiness
	}
	rows, err = tx.QueryContext(ctx, projectionReadyIndexSQL)
	if err != nil {
		return ErrBillingProjectionReadiness
	}
	keys := map[string]bool{}
	count := 0
	for rows.Next() {
		var name, columns string
		var primary bool
		if count++; count >= 32 || rows.Scan(&name, &primary, &columns) != nil {
			rows.Close()
			return ErrBillingProjectionReadiness
		}
		if primary {
			keys[name+"/"+columns] = true
		} else if name == "billing_projection_events" && columns == "delivered_at,created_at,request_id" {
			keys["pending"] = true
		}
	}
	readErr, closeErr = rows.Err(), rows.Close()
	if readErr != nil || closeErr != nil || !keys["billing_projection_events/request_id"] ||
		!keys["billing_projection_applied/request_id"] || !keys["billing_projection_buckets/bucket_start,user_id,token_id,source"] || !keys["pending"] ||
		ctx.Err() != nil || tx.Commit() != nil || ctx.Err() != nil {
		return ErrBillingProjectionReadiness
	}
	return nil
}
