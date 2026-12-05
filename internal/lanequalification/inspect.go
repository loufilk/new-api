// Package lanequalification inspects legacy escrow experiments without granting
// authority to dispatch, mutate money, migrate tables, or enable lanes.
package lanequalification

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"time"
)

var ErrInspection = errors.New("lane inspection unavailable; verify isolated database schema, permissions and deadline")
var schemaName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

// Report intentionally contains aggregate counts only: no credentials, original
// Key fingerprints, user IDs, request IDs, SQL strings, or database addresses.
type Report struct {
	SchemaState       string           `json:"schema_state"`
	SnapshotAt        time.Time        `json:"snapshot_at"`
	ReadOnly          bool             `json:"read_only"`
	Checks            map[string]int64 `json:"checks"`
	LegacyEscrowClear bool             `json:"legacy_escrow_clear"`
	ActivationAllowed bool             `json:"activation_allowed"`
	Blockers          []string         `json:"blockers"`
}

func newReport() Report {
	return Report{SchemaState: "unavailable", Checks: map[string]int64{}, Blockers: []string{
		"common_financial_owner_not_integrated", "continuous_generation_fence_not_integrated",
		"funding_and_key_transfer_not_qualified", "pricing_protocol_and_failure_matrix_not_qualified",
	}}
}

// Inspect runs SELECTs in one repeatable-read, read-only PostgreSQL transaction.
// Missing tables never create schema. Present partial, foreign-table, view, or
// RLS-filtered schemas fail closed. This is NOT a runtime fencing mechanism.
func Inspect(ctx context.Context, db *sql.DB, schema string, timeout time.Duration) (Report, error) {
	r := newReport()
	if ctx == nil || db == nil || !schemaName.MatchString(schema) || timeout < time.Second || timeout > time.Minute {
		return r, ErrInspection
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return r, ErrInspection
	}
	defer tx.Rollback()
	// Server-side bounds survive a client cancellation/disconnect. row_security
	// off raises an error instead of returning a hidden partial financial set.
	if _, err = tx.ExecContext(ctx, `SELECT set_config('statement_timeout', $1, true), set_config('lock_timeout', '1000', true), set_config('row_security', 'off', true)`, fmt.Sprint(timeout.Milliseconds())); err != nil {
		return r, ErrInspection
	}
	if err = tx.QueryRowContext(ctx, `SELECT transaction_timestamp(), current_setting('transaction_read_only') = 'on'`).Scan(&r.SnapshotAt, &r.ReadOnly); err != nil || !r.ReadOnly {
		return r, ErrInspection
	}
	var schemaExists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_namespace WHERE nspname=$1)`, schema).Scan(&schemaExists); err != nil || !schemaExists {
		return r, ErrInspection
	}
	rows, err := tx.QueryContext(ctx, `SELECT c.relname, c.relkind::text FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=$1 AND c.relname IN ('enterprise_lanes','enterprise_lane_requests','enterprise_lane_usage_projections','billing_finalizations','balance_ledger','balance_ledger_operations')`, schema)
	if err != nil {
		return r, ErrInspection
	}
	tables := map[string]bool{}
	for rows.Next() {
		var name, kind string
		if err = rows.Scan(&name, &kind); err != nil {
			rows.Close()
			return r, ErrInspection
		}
		if kind != "r" && kind != "p" {
			rows.Close()
			return r, ErrInspection
		}
		tables[name] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return r, ErrInspection
	}
	if !tables["enterprise_lanes"] && !tables["enterprise_lane_requests"] && !tables["enterprise_lane_usage_projections"] {
		r.SchemaState, r.LegacyEscrowClear = "absent", true
		if tables["balance_ledger"] {
			var legacyRows int64
			if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM "`+schema+`".balance_ledger WHERE reference_type='enterprise_lane_lab'`).Scan(&legacyRows); err != nil {
				return r, ErrInspection
			}
			r.Checks["legacy_ledger_without_schema"] = legacyRows
			r.LegacyEscrowClear = legacyRows == 0
		}
		if err = tx.Commit(); err != nil {
			return newReport(), ErrInspection
		}
		return r, nil
	}
	for _, name := range []string{"enterprise_lanes", "enterprise_lane_requests", "billing_finalizations", "balance_ledger", "balance_ledger_operations"} {
		if !tables[name] {
			r.SchemaState = "partial"
			return r, ErrInspection
		}
	}
	r.SchemaState = "legacy_lab"
	prefix := `"` + schema + `".`
	for _, check := range checks(prefix) {
		var count int64
		if err = tx.QueryRowContext(ctx, check.sql).Scan(&count); err != nil {
			return r, ErrInspection
		}
		r.Checks[check.name] = count
	}
	var projectionColumn bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=$1 AND table_name='enterprise_lane_requests' AND column_name='usage_projection_pending')`, schema).Scan(&projectionColumn); err != nil || projectionColumn != tables["enterprise_lane_usage_projections"] {
		return r, ErrInspection
	}
	if projectionColumn {
		for _, check := range projectionChecks(prefix) {
			var count int64
			if err = tx.QueryRowContext(ctx, check.sql).Scan(&count); err != nil {
				return r, ErrInspection
			}
			r.Checks[check.name] = count
		}
	}
	if err = tx.Commit(); err != nil {
		return newReport(), ErrInspection
	}
	r.LegacyEscrowClear = true
	for name, count := range r.Checks {
		if name != "lanes" && name != "requests" && count != 0 {
			r.LegacyEscrowClear = false
		}
	}
	return r, nil
}

type check struct{ name, sql string }
