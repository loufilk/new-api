package lanequalification

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tests are deliberately opt-in: create only their own disposable schema, never
// drop a configured schema or inspect an operator's existing financial rows.
func TestInspectPostgresEscrowBoundaries(t *testing.T) {
	dsn := os.Getenv("TEST_LANE_INSPECT_PG_DSN")
	if dsn == "" {
		t.Skip("explicit isolated PostgreSQL DSN required")
	}
	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	schema := fmt.Sprintf("lane_inspect_%d", time.Now().UnixNano())
	_, err = db.Exec(`CREATE SCHEMA "` + schema + `"`)
	require.NoError(t, err)
	t.Cleanup(func() { _, err := db.Exec(`DROP SCHEMA "` + schema + `" CASCADE`); require.NoError(t, err) })
	p := `"` + schema + `".`
	r, err := Inspect(t.Context(), db, schema, 5*time.Second)
	require.NoError(t, err)
	assert.Equal(t, "absent", r.SchemaState)
	assert.True(t, r.LegacyEscrowClear)
	assert.False(t, r.ActivationAllowed)

	_, err = db.Exec(`CREATE TABLE ` + p + `enterprise_lanes (lane_key text PRIMARY KEY,lane_id text,epoch bigint,user_id bigint,token_id bigint,token_fingerprint text,paid_budget bigint,token_budget bigint,paid_available bigint,token_available bigint,held bigint,spent bigint,open_requests bigint,paid_returned bigint,token_returned bigint,state text)`)
	require.NoError(t, err)
	_, err = Inspect(t.Context(), db, schema, 5*time.Second)
	require.ErrorIs(t, err, ErrInspection, "partial schema must not pass")
	for _, q := range []string{
		`CREATE TABLE ` + p + `enterprise_lane_requests (request_id text PRIMARY KEY,lane_id text,epoch bigint,user_id bigint,token_id bigint,token_fingerprint text,held bigint,actual bigint,state text,refund_proof text)`,
		`CREATE TABLE ` + p + `billing_finalizations (request_id text PRIMARY KEY)`,
		`CREATE TABLE ` + p + `balance_ledger_operations (id bigint PRIMARY KEY,idempotency_key text,operation text,user_id bigint,total_before bigint,total_after bigint)`,
		`CREATE TABLE ` + p + `balance_ledger (operation_id bigint,user_id bigint,account text,delta bigint,balance_before bigint,balance_after bigint,total_before bigint,total_after bigint,idempotency_key text,reason text,reference_type text,reference_id text)`,
		`INSERT INTO ` + p + `enterprise_lanes VALUES ('a:1','a',1,1,2,repeat('a',64),100,100,0,0,0,10,0,90,90,'drained')`,
		`INSERT INTO ` + p + `enterprise_lane_requests VALUES ('request_1','a',1,1,2,repeat('a',64),20,10,'settled','')`,
		`INSERT INTO ` + p + `balance_ledger_operations VALUES (1,'enterprise_lane_fund:a:1','debit',1,200,100),(2,'enterprise_lane_return:a:1','credit',1,100,190)`,
		`INSERT INTO ` + p + `balance_ledger VALUES (1,1,'paid',-100,200,100,200,100,'enterprise_lane_fund:a:1','enterprise_lane_fund','enterprise_lane_lab','a:1'),(2,1,'paid',90,100,190,100,190,'enterprise_lane_return:a:1','enterprise_lane_return','enterprise_lane_lab','a:1')`,
	} {
		_, err = db.Exec(q)
		require.NoError(t, err)
	}
	inspect := func() Report {
		r, err := Inspect(t.Context(), db, schema, 5*time.Second)
		require.NoError(t, err)
		assert.True(t, r.ReadOnly)
		assert.False(t, r.ActivationAllowed)
		return r
	}
	assert.True(t, inspect().LegacyEscrowClear, "consistent drained fixture")

	// Reverse-direction evidence matters even when every surviving lane is
	// fully drained. An operation-only record used to be invisible here.
	for _, tc := range []struct {
		name, key       string
		change, restore []string
	}{
		{
			name: "orphan_operation_only", key: "legacy_operation_binding_mismatch",
			change:  []string{`INSERT INTO ` + p + `balance_ledger_operations VALUES (91,'enterprise_lane_fund:missing:1','debit',1,200,100)`},
			restore: []string{`DELETE FROM ` + p + `balance_ledger_operations WHERE id=91`},
		},
		{
			name: "extra_operation_for_existing_lane", key: "legacy_operation_binding_mismatch",
			change:  []string{`INSERT INTO ` + p + `balance_ledger_operations VALUES (91,'enterprise_lane_fund:a:1','debit',1,200,100)`},
			restore: []string{`DELETE FROM ` + p + `balance_ledger_operations WHERE id=91`},
		},
		{
			name: "orphan_entry_only", key: "legacy_ledger_binding_mismatch",
			change:  []string{`INSERT INTO ` + p + `balance_ledger VALUES (91,1,'paid',-100,200,100,200,100,'enterprise_lane_fund:missing:1','enterprise_lane_fund','enterprise_lane_lab','missing:1')`},
			restore: []string{`DELETE FROM ` + p + `balance_ledger WHERE operation_id=91`},
		},
		{
			name: "orphan_matching_pair", key: "legacy_operation_binding_mismatch",
			change: []string{
				`INSERT INTO ` + p + `balance_ledger_operations VALUES (91,'enterprise_lane_fund:missing:1','debit',1,200,100)`,
				`INSERT INTO ` + p + `balance_ledger VALUES (91,1,'paid',-100,200,100,200,100,'enterprise_lane_fund:missing:1','enterprise_lane_fund','enterprise_lane_lab','missing:1')`,
			},
			restore: []string{`DELETE FROM ` + p + `balance_ledger WHERE operation_id=91`, `DELETE FROM ` + p + `balance_ledger_operations WHERE id=91`},
		},
		{
			name: "extra_unmarked_row_on_lane_header", key: "legacy_ledger_binding_mismatch",
			change:  []string{`INSERT INTO ` + p + `balance_ledger VALUES (1,1,'paid',1,0,1,0,1,'ordinary-extra','topup','order','order-91')`},
			restore: []string{`DELETE FROM ` + p + `balance_ledger WHERE idempotency_key='ordinary-extra'`},
		},
		{
			name: "lane_reason_with_rewritten_identity", key: "legacy_ledger_binding_mismatch",
			change:  []string{`INSERT INTO ` + p + `balance_ledger VALUES (91,1,'paid',-100,200,100,200,100,'ordinary-key','enterprise_lane_fund','ordinary','missing:1')`},
			restore: []string{`DELETE FROM ` + p + `balance_ledger WHERE operation_id=91`},
		},
		{
			name: "lane_key_with_rewritten_metadata", key: "legacy_ledger_binding_mismatch",
			change:  []string{`INSERT INTO ` + p + `balance_ledger VALUES (91,1,'paid',-100,200,100,200,100,'enterprise_lane_fund:missing:1','ordinary','ordinary','missing:1')`},
			restore: []string{`DELETE FROM ` + p + `balance_ledger WHERE operation_id=91`},
		},
		{
			name: "malformed_lane_operation_key", key: "legacy_operation_binding_mismatch",
			change:  []string{`INSERT INTO ` + p + `balance_ledger_operations VALUES (91,'enterprise_lane_fund:','debit',1,200,100)`},
			restore: []string{`DELETE FROM ` + p + `balance_ledger_operations WHERE id=91`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, q := range tc.change {
				_, err := db.Exec(q)
				require.NoError(t, err)
			}
			r := inspect()
			assert.False(t, r.LegacyEscrowClear)
			assert.Positive(t, r.Checks[tc.key])
			for _, q := range tc.restore {
				_, err := db.Exec(q)
				require.NoError(t, err)
			}
			assert.True(t, inspect().LegacyEscrowClear)
		})
	}
	// Similar-looking ordinary references are not the reserved lane namespace.
	// This also prevents accidental SQL LIKE "_" wildcard classification.
	for _, ordinaryKey := range []string{"enterpriseXlaneXfund:missing:1", "ordinary:enterprise_lane_fund:a:1", "enterprise_lane_fundamental:a:1"} {
		_, err := db.Exec(`INSERT INTO `+p+`balance_ledger_operations VALUES (91,$1,'credit',1,100,110)`, ordinaryKey)
		require.NoError(t, err)
		_, err = db.Exec(`INSERT INTO `+p+`balance_ledger VALUES (91,1,'paid',10,100,110,100,110,$1,'topup','order','order-91')`, ordinaryKey)
		require.NoError(t, err)
		assert.True(t, inspect().LegacyEscrowClear, ordinaryKey)
		_, err = db.Exec(`DELETE FROM ` + p + `balance_ledger WHERE operation_id=91`)
		require.NoError(t, err)
		_, err = db.Exec(`DELETE FROM ` + p + `balance_ledger_operations WHERE id=91`)
		require.NoError(t, err)
	}
	for _, tc := range []struct{ name, change, restore, key string }{
		{"unknown_not_expired", `UPDATE ` + p + `enterprise_lane_requests SET state='delivery_unknown'`, `UPDATE ` + p + `enterprise_lane_requests SET state='settled'`, "unresolved_requests"},
		{"epoch_binding", `UPDATE ` + p + `enterprise_lane_requests SET epoch=2`, `UPDATE ` + p + `enterprise_lane_requests SET epoch=1`, "request_binding_or_terminal_mismatch"},
		{"ordinary_collision", `INSERT INTO ` + p + `billing_finalizations VALUES ('request_1')`, `DELETE FROM ` + p + `billing_finalizations`, "ordinary_owner_collision"},
		{"budget_corruption", `UPDATE ` + p + `enterprise_lanes SET paid_budget=99`, `UPDATE ` + p + `enterprise_lanes SET paid_budget=100`, "invalid_lane_budget_or_identity"},
		{"fund_wrong_amount", `UPDATE ` + p + `balance_ledger SET delta=-99 WHERE operation_id=1`, `UPDATE ` + p + `balance_ledger SET delta=-100 WHERE operation_id=1`, "funding_receipt_mismatch"},
		{"return_wrong_user", `UPDATE ` + p + `balance_ledger SET user_id=9 WHERE operation_id=2`, `UPDATE ` + p + `balance_ledger SET user_id=1 WHERE operation_id=2`, "return_receipt_mismatch"},
		{"null_terminal", `UPDATE ` + p + `enterprise_lane_requests SET state=NULL`, `UPDATE ` + p + `enterprise_lane_requests SET state='settled'`, "unresolved_requests"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := db.Exec(tc.change)
			require.NoError(t, err)
			r := inspect()
			assert.False(t, r.LegacyEscrowClear)
			assert.Positive(t, r.Checks[tc.key])
			_, err = db.Exec(tc.restore)
			require.NoError(t, err)
		})
	}
	assert.True(t, inspect().LegacyEscrowClear)
	for _, q := range []string{
		`ALTER TABLE ` + p + `enterprise_lane_requests ADD COLUMN usage_projection_pending boolean NOT NULL DEFAULT false, ADD COLUMN usage_channel_id bigint NOT NULL DEFAULT 0, ADD COLUMN usage_prompt_tokens bigint NOT NULL DEFAULT 0, ADD COLUMN usage_completion_tokens bigint NOT NULL DEFAULT 0, ADD COLUMN usage_model text NOT NULL DEFAULT '', ADD COLUMN usage_group text NOT NULL DEFAULT '', ADD COLUMN usage_observed_at bigint NOT NULL DEFAULT 0`,
		`CREATE TABLE ` + p + `enterprise_lane_usage_projections (request_id text PRIMARY KEY,lane_id text,epoch bigint,user_id bigint,token_id bigint,actual bigint,projected_at bigint,usage_channel_id bigint,usage_prompt_tokens bigint,usage_completion_tokens bigint,usage_model text,usage_group text,usage_observed_at bigint)`,
	} {
		_, err = db.Exec(q)
		require.NoError(t, err)
	}
	assert.True(t, inspect().LegacyEscrowClear, "model-only legacy terminal has no projection")
	_, err = db.Exec(`UPDATE ` + p + `enterprise_lane_requests SET usage_channel_id=1,usage_prompt_tokens=128,usage_completion_tokens=16,usage_model='mock',usage_group='test',usage_observed_at=10,usage_projection_pending=true`)
	require.NoError(t, err)
	r = inspect()
	assert.False(t, r.LegacyEscrowClear)
	assert.EqualValues(t, 1, r.Checks["pending_projections"])
	assert.EqualValues(t, 1, r.Checks["projection_identity_or_amount_mismatch"])
	_, err = db.Exec(`INSERT INTO ` + p + `enterprise_lane_usage_projections VALUES ('request_1','a',1,1,2,10,11,1,128,16,'mock','test',10)`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE ` + p + `enterprise_lane_requests SET usage_projection_pending=false`)
	require.NoError(t, err)
	assert.True(t, inspect().LegacyEscrowClear)
	_, err = db.Exec(`UPDATE ` + p + `enterprise_lane_usage_projections SET actual=11`)
	require.NoError(t, err)
	r = inspect()
	assert.False(t, r.LegacyEscrowClear)
	assert.EqualValues(t, 1, r.Checks["projection_identity_or_amount_mismatch"])
	var stillCorrupt int
	require.NoError(t, db.QueryRow(`SELECT actual FROM `+p+`enterprise_lane_usage_projections`).Scan(&stillCorrupt))
	assert.Equal(t, 11, stillCorrupt, "inspection cannot repair or mutate evidence")
	_, err = Inspect(t.Context(), db, schema+"_missing", 5*time.Second)
	assert.ErrorIs(t, err, ErrInspection)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = Inspect(ctx, db, schema, 5*time.Second)
	assert.ErrorIs(t, err, ErrInspection)
	_, err = Inspect(t.Context(), db, `public;DROP TABLE x`, 5*time.Second)
	assert.ErrorIs(t, err, ErrInspection)
}

func TestInspectPostgresAbsentLaneSchemaFinancialResidue(t *testing.T) {
	dsn := os.Getenv("TEST_LANE_INSPECT_PG_DSN")
	if dsn == "" {
		t.Skip("explicit isolated PostgreSQL DSN required")
	}
	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	for _, tc := range []struct {
		name       string
		operations bool
		entries    bool
	}{
		{name: "operation_only", operations: true},
		{name: "entry_only", entries: true},
		{name: "both", operations: true, entries: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := fmt.Sprintf("lane_inspect_residue_%d", time.Now().UnixNano())
			_, err := db.Exec(`CREATE SCHEMA "` + schema + `"`)
			require.NoError(t, err)
			t.Cleanup(func() { _, err := db.Exec(`DROP SCHEMA "` + schema + `" CASCADE`); require.NoError(t, err) })
			p := `"` + schema + `".`
			if tc.operations {
				_, err = db.Exec(`CREATE TABLE ` + p + `balance_ledger_operations (id bigint PRIMARY KEY,idempotency_key text)`)
				require.NoError(t, err)
				_, err = db.Exec(`INSERT INTO ` + p + `balance_ledger_operations VALUES (1,'enterpriseXlaneXfund:a:1')`)
				require.NoError(t, err)
			}
			if tc.entries {
				_, err = db.Exec(`CREATE TABLE ` + p + `balance_ledger (operation_id bigint,idempotency_key text,reason text,reference_type text)`)
				require.NoError(t, err)
				_, err = db.Exec(`INSERT INTO ` + p + `balance_ledger VALUES (1,'ordinary:enterprise_lane_fund:a:1','topup','order')`)
				require.NoError(t, err)
			}
			read := func() Report {
				r, err := Inspect(t.Context(), db, schema, 5*time.Second)
				require.NoError(t, err)
				assert.Equal(t, "absent", r.SchemaState)
				assert.True(t, r.ReadOnly)
				assert.False(t, r.ActivationAllowed)
				return r
			}
			assert.True(t, read().LegacyEscrowClear, "ordinary evidence is not legacy escrow")
			if tc.operations {
				_, err = db.Exec(`UPDATE ` + p + `balance_ledger_operations SET idempotency_key='enterprise_lane_fund:a:1'`)
				require.NoError(t, err)
				r := read()
				assert.False(t, r.LegacyEscrowClear)
				assert.EqualValues(t, 1, r.Checks["legacy_operations_without_schema"])
				if tc.entries {
					assert.EqualValues(t, 1, r.Checks["legacy_ledger_without_schema"], "linked unmarked row is also evidence")
				}
				_, err = db.Exec(`UPDATE ` + p + `balance_ledger_operations SET idempotency_key='ordinary-key'`)
				require.NoError(t, err)
			}
			if tc.entries {
				// Every independent marker must survive the absent-schema path;
				// missing/redacted sibling metadata must not hide the record.
				for _, change := range []string{
					`idempotency_key='enterprise_lane_return:a:1'`,
					`idempotency_key='ordinary-key', reason='enterprise_lane_return'`,
					`reason='ordinary', reference_type='enterprise_lane_lab'`,
				} {
					_, err = db.Exec(`UPDATE ` + p + `balance_ledger SET ` + change)
					require.NoError(t, err)
					r := read()
					assert.False(t, r.LegacyEscrowClear)
					assert.EqualValues(t, 1, r.Checks["legacy_ledger_without_schema"])
					if tc.operations {
						assert.EqualValues(t, 1, r.Checks["legacy_operations_without_schema"], "linked unmarked header is also evidence")
					}
				}
			}
		})
	}
}
