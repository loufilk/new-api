package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/jackc/pgx/v5"
)

const inventorySessionSQL = `SELECT pg_catalog.current_setting('server_version_num')::int, pg_catalog.current_database(), current_user, session_user,
 pg_catalog.current_setting('transaction_isolation'), pg_catalog.current_setting('transaction_read_only'),
 COALESCE(pg_catalog.current_setting('newapi.billing_history_inventory_fixture', true), ''),
 (NOT r.rolsuper AND NOT r.rolbypassrls AND NOT r.rolcreaterole AND NOT r.rolcreatedb AND NOT r.rolreplication AND r.rolcanlogin
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m WHERE m.member=r.oid)
  AND NOT pg_catalog.has_database_privilege(pg_catalog.current_database(),'CREATE,TEMP')
  AND NOT pg_catalog.has_schema_privilege('public','CREATE') AND pg_catalog.has_schema_privilege('public','USAGE')
  AND pg_catalog.pg_my_temp_schema()=0 AND pg_catalog.current_setting('server_encoding')='UTF8'
  AND (SELECT count(*)=3 FROM pg_catalog.pg_settings g WHERE g.unit='ms' AND
   CASE g.name
    WHEN 'statement_timeout' THEN g.setting::bigint BETWEEN 1 AND 5000
    WHEN 'lock_timeout' THEN g.setting::bigint BETWEEN 1 AND 1000
    WHEN 'idle_in_transaction_session_timeout' THEN g.setting::bigint BETWEEN 1 AND 3000
    ELSE false END)),
 floor(extract(epoch from pg_catalog.transaction_timestamp()))::bigint
FROM pg_catalog.pg_roles r WHERE r.rolname=current_user`

const inventoryRelationSQL = `SELECT c.oid
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
JOIN pg_catalog.pg_am am ON am.oid=c.relam
JOIN pg_catalog.pg_roles r ON r.rolname=current_user
WHERE n.nspname='public' AND c.relname='billing_finalizations' AND c.relkind='r' AND c.relpersistence='p' AND am.amname='heap'
 AND NOT c.relispartition AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
 AND c.relowner<>r.oid AND n.nspowner<>r.oid
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhrelid=c.oid OR i.inhparent=c.oid)
 AND pg_catalog.has_table_privilege(c.oid,'SELECT')
 AND NOT pg_catalog.has_table_privilege(c.oid,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN')
 AND NOT pg_catalog.has_any_column_privilege(c.oid,'INSERT,UPDATE,REFERENCES')`

const inventoryColumnsSQL = `SELECT count(*)=10
FROM pg_catalog.pg_attribute a
WHERE a.attrelid=$1::oid AND a.attnum>0 AND NOT a.attisdropped AND
 ((a.attname='request_id' AND a.atttypid='pg_catalog.varchar'::pg_catalog.regtype AND a.atttypmod=68 AND a.attnotnull)
 OR (a.attname IN ('state','source','task_public_id') AND a.atttypid='pg_catalog.varchar'::pg_catalog.regtype)
 OR (a.attname='settlement_recovery' AND a.atttypid='pg_catalog.text'::pg_catalog.regtype)
 OR (a.attname IN ('created_at','updated_at','next_retry_at','settlement_log_retry_at','task_id') AND a.atttypid='pg_catalog.int8'::pg_catalog.regtype))`

const inventoryPrimaryIndexSQL = `SELECT idx.relname
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class idx ON idx.oid=i.indexrelid
JOIN pg_catalog.pg_am am ON am.oid=idx.relam
JOIN pg_catalog.pg_attribute a ON a.attrelid=i.indrelid AND a.attname='request_id' AND a.attnum>0 AND NOT a.attisdropped
JOIN pg_catalog.pg_constraint con ON con.conindid=i.indexrelid AND con.conrelid=i.indrelid
JOIN pg_catalog.pg_opclass op ON op.oid=i.indclass[0] AND op.opcmethod=am.oid
JOIN pg_catalog.pg_namespace opn ON opn.oid=op.opcnamespace
WHERE i.indrelid=$1::oid AND idx.relkind='i' AND am.amname='btree' AND op.opcdefault AND opn.nspname='pg_catalog'
 AND con.contype='p' AND con.convalidated AND NOT con.condeferrable
 AND con.conkey=ARRAY[a.attnum] AND i.indisprimary AND i.indisunique AND i.indimmediate
 AND i.indisvalid AND i.indisready AND i.indislive AND i.indnkeyatts=1 AND i.indnatts=1
 AND i.indpred IS NULL AND i.indexprs IS NULL AND i.indkey[0]=a.attnum AND i.indcollation[0]=a.attcollation AND i.indoption[0]=0`

const inventoryProjection = `SELECT request_id, state, source, created_at, updated_at, next_retry_at, settlement_log_retry_at,
 CASE WHEN task_id IS NULL OR task_public_id IS NULL THEN NULL ELSE (task_id <> 0 OR task_public_id <> '') END AS has_task_binding,
 (settlement_recovery <> '') AS has_recovery
FROM ONLY public.billing_finalizations`

const inventoryFirstPage = inventoryProjection + ` ORDER BY request_id ASC LIMIT $1::bigint`
const inventoryNextPage = inventoryProjection + ` WHERE request_id > $1::varchar ORDER BY request_id ASC LIMIT $2::bigint`

// The plan is transient and can include a cursor. No JSON fragment or driver
// diagnostic reaches the caller. There is no alternate plan or query fallback.
func planMatchesInventoryIndex(raw []byte, primary string, continuation bool) bool {
	if len(raw) == 0 || len(raw) > 16384 || primary == "" {
		return false
	}
	type planNode struct {
		NodeType  string            `json:"Node Type"`
		Schema    string            `json:"Schema"`
		Relation  string            `json:"Relation Name"`
		Index     string            `json:"Index Name"`
		Direction string            `json:"Scan Direction"`
		IndexCond string            `json:"Index Cond"`
		Filter    json.RawMessage   `json:"Filter"`
		Recheck   json.RawMessage   `json:"Recheck Cond"`
		InitPlan  json.RawMessage   `json:"InitPlan"`
		Plans     []json.RawMessage `json:"Plans"`
	}
	var wrapped []struct {
		Plan planNode `json:"Plan"`
	}
	if common.Unmarshal(raw, &wrapped) != nil || len(wrapped) != 1 {
		return false
	}
	limit := wrapped[0].Plan
	if limit.NodeType != "Limit" || len(limit.Plans) != 1 || len(limit.Filter) > 0 || len(limit.Recheck) > 0 || len(limit.InitPlan) > 0 {
		return false
	}
	var scan planNode
	return common.Unmarshal(limit.Plans[0], &scan) == nil && (scan.NodeType == "Index Scan" || scan.NodeType == "Index Only Scan") &&
		scan.Schema == "public" && scan.Relation == "billing_finalizations" && scan.Index == primary && scan.Direction == "Forward" &&
		len(scan.Plans) == 0 && len(scan.Filter) == 0 && len(scan.Recheck) == 0 && len(scan.InitPlan) == 0 && (scan.IndexCond != "") == continuation
}

func readInventory(ctx context.Context, conn *pgx.Conn, revision string) (inventoryReport, error) {
	var zero inventoryReport
	if ctx == nil || ctx.Err() != nil || conn == nil || revision == "" {
		return zero, errInventory
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return zero, errInventory
	}
	defer tx.Rollback(ctx)
	var version int
	var database, role, session, isolation, readOnly, marker string
	var dedicated bool
	var now int64
	if tx.QueryRow(ctx, inventorySessionSQL).Scan(&version, &database, &role, &session, &isolation, &readOnly, &marker, &dedicated, &now) != nil ||
		version != inventoryPGVersion || database != inventoryDatabase || role != inventoryRole || session != role || isolation != "repeatable read" || readOnly != "on" || marker != inventoryMarker || !dedicated {
		return zero, errInventory
	}
	var oid, lockedOID, resolvedOID uint32
	if tx.QueryRow(ctx, inventoryRelationSQL).Scan(&oid) != nil || oid == 0 {
		return zero, errInventory
	}
	// Pin the already qualified canonical relation against DDL. ACCESS SHARE
	// is a read lock, also acquired by the following queries. Keep it in the
	// same bounded read-only transaction, never a parent or separate process.
	if _, err = tx.Exec(ctx, `LOCK TABLE ONLY public.billing_finalizations IN ACCESS SHARE MODE`); err != nil ||
		tx.QueryRow(ctx, inventoryRelationSQL).Scan(&lockedOID) != nil || lockedOID != oid ||
		tx.QueryRow(ctx, `SELECT 'public.billing_finalizations'::pg_catalog.regclass::pg_catalog.oid`).Scan(&resolvedOID) != nil || resolvedOID != oid {
		return zero, errInventory
	}
	var columns bool
	var primary string
	if tx.QueryRow(ctx, inventoryColumnsSQL, oid).Scan(&columns) != nil || !columns ||
		tx.QueryRow(ctx, inventoryPrimaryIndexSQL, oid).Scan(&primary) != nil || primary == "" {
		return zero, errInventory
	}
	scanner, err := newInventoryScanner(now)
	if err != nil {
		return zero, errInventory
	}
	for !scanner.finished {
		page, err := loadInventoryPage(ctx, tx, scanner, primary)
		if err != nil || scanner.applyPage(page) != nil {
			return zero, errInventory
		}
	}
	var live, dead int64
	err = tx.QueryRow(ctx, `SELECT n_live_tup,n_dead_tup FROM pg_catalog.pg_stat_all_tables WHERE relid=$1::oid`, oid).Scan(&live, &dead)
	if err == nil && live >= 0 && dead >= 0 {
		scanner.report.EstimatedLive, scanner.report.EstimatedDead = &live, &dead
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return zero, errInventory
	}
	if ctx.Err() != nil || tx.Commit(ctx) != nil || ctx.Err() != nil {
		return zero, errInventory
	}
	scanner.report.SourceRevision = revision
	scanner.report.ServerVersion = version
	scanner.report.ReadOnlySnapshotConfirmed = true
	scanner.report.PrimaryIndexVerified = true
	return scanner.report, nil
}

func loadInventoryPage(ctx context.Context, tx pgx.Tx, scanner *inventoryScanner, primary string) ([]inventoryRow, error) {
	limit := scanner.nextLimit()
	if limit <= 1 || limit > inventoryPageLimit+1 {
		return nil, errInventory
	}
	query := inventoryFirstPage
	args := []any{int64(limit)}
	if scanner.hasCursor {
		query, args = inventoryNextPage, []any{scanner.cursor, int64(limit)}
	}
	// EXPLAIN only, never ANALYZE. Arg binding is identical for the actual query.
	var plan []byte
	if tx.QueryRow(ctx, `EXPLAIN (VERBOSE TRUE, FORMAT JSON) `+query, args...).Scan(&plan) != nil || !planMatchesInventoryIndex(plan, primary, scanner.hasCursor) {
		return nil, errInventory
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, errInventory
	}
	defer rows.Close()
	page := make([]inventoryRow, 0, limit)
	for rows.Next() {
		var row inventoryRow
		if len(page) >= limit || rows.Scan(&row.requestID, &row.state, &row.source, &row.created, &row.updated, &row.next, &row.logRetry, &row.taskBinding, &row.recovery) != nil {
			return nil, errInventory
		}
		page = append(page, row)
	}
	if rows.Err() != nil || ctx.Err() != nil {
		return nil, errInventory
	}
	return page, nil
}
