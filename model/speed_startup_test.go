package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type speedStartupRecordingPool struct {
	gorm.ConnPool
	queries []string
}

func (p *speedStartupRecordingPool) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	p.queries = append(p.queries, query)
	return p.ConnPool.QueryContext(ctx, query, args...)
}

func (p *speedStartupRecordingPool) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	p.queries = append(p.queries, query)
	return p.ConnPool.QueryRowContext(ctx, query, args...)
}

func TestSpeedBillingSchemaReadinessPostgresDoesNotWrite(t *testing.T) {
	newSpeedBillingPostgresFixture(t, 100, 0, 0)
	require.NoError(t, MigrateSpeedBilling(DB), "repeating a completed schema migration must succeed")
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		// Keep the original transaction handle available for its owner to
		// finish. The readiness session must issue one combined query per
		// table through that caller-owned connection, not the global pool.
		ownerDB := tx.WithContext(t.Context())
		pool := &speedStartupRecordingPool{ConnPool: ownerDB.Statement.ConnPool}
		ownerDB.Statement.ConnPool = pool
		require.NoError(t, CheckSpeedBillingSchema(t.Context(), ownerDB))
		require.Len(t, pool.queries, 2)
		for i, value := range []any{&SpeedBillingReceipt{}, &SpeedBillingUsageBucket{}} {
			stmt := &gorm.Statement{DB: tx}
			require.NoError(t, stmt.Parse(value))
			require.Contains(t, pool.queries[i], " FROM "+stmt.Quote(stmt.Schema.Table)+" LIMIT 0")
			for _, column := range stmt.Schema.DBNames {
				require.Contains(t, pool.queries[i], stmt.Quote(column))
			}
			require.Contains(t, pool.queries[i], "NOT EXISTS (SELECT 1 FROM speed_startup_mapped_columns)")
			require.Contains(t, pool.queries[i], "FROM pg_catalog.pg_index")
		}
		return nil
	}, &sql.TxOptions{ReadOnly: true}), "serving readiness must work without write or DDL authority")
}

func TestSpeedBillingSchemaReadinessPostgresRejectsIncompleteUpgrade(t *testing.T) {
	newSpeedBillingPostgresFixture(t, 100, 0, 0)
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

func TestSpeedBillingSchemaReadinessPostgresArbiters(t *testing.T) {
	newSpeedBillingPostgresFixture(t, 100, 0, 0)
	require.NoError(t, CheckSpeedBillingSchema(t.Context(), DB))

	// Use the worker's actual mapped names, but create shadow tables with the
	// same columns and no indexes. The already-validated original relations
	// remain visible later in search_path and must not satisfy the shadow check.
	mappedTable := func(value any) string {
		t.Helper()
		stmt := &gorm.Statement{DB: DB}
		require.NoError(t, stmt.Parse(value))
		return stmt.Quote(stmt.Schema.Table)
	}
	receipt := mappedTable(&SpeedBillingReceipt{})
	bucket := mappedTable(&SpeedBillingUsageBucket{})
	const eventPK = "ALTER TABLE %s ADD PRIMARY KEY (event_id) INCLUDE (request_id)"
	const usageKeys = "(user_id, bucket_at, token_id, channel_id, model_name, use_group, node_name)"
	const bucketUnique = "CREATE UNIQUE INDEX startup_usage_full ON %s " + usageKeys
	const bucketDeferred = "ALTER TABLE %s ADD UNIQUE (node_name, use_group, model_name, channel_id, token_id, bucket_at, user_id) DEFERRABLE INITIALLY IMMEDIATE"
	const bucketIncluded = "CREATE UNIQUE INDEX startup_usage_covering ON %s (node_name, use_group, model_name, channel_id, token_id, bucket_at, user_id) INCLUDE (quota)"

	for _, tc := range []struct {
		name       string
		eventDDL   string
		bucketDDL  []string
		wantError  string
		bucketView bool
	}{
		{"usable reversed keys and included columns", eventPK, []string{bucketIncluded}, "", false},
		{"same-named original relation cannot qualify shadow bucket", eventPK, nil, "usage bucket unique arbiter", false},
		{"partial bucket index", eventPK, []string{bucketUnique + " WHERE user_id > 0"}, "usage bucket unique arbiter", false},
		{"bucket expression in place of a key", eventPK, []string{
			"CREATE UNIQUE INDEX startup_usage_expr ON %s (user_id, bucket_at, token_id, channel_id, model_name, use_group, lower(node_name))",
		}, "usage bucket unique arbiter", false},
		{"extra bucket key is not an included column", eventPK, []string{
			"CREATE UNIQUE INDEX startup_usage_extra ON %s (user_id, bucket_at, token_id, channel_id, model_name, use_group, node_name, quota)",
		}, "usage bucket unique arbiter", false},
		{"missing bucket key", eventPK, []string{
			"CREATE UNIQUE INDEX startup_usage_short ON %s (user_id, bucket_at, token_id, channel_id, model_name, use_group)",
		}, "usage bucket unique arbiter", false},
		{"deferred arbiter alone", eventPK, []string{bucketDeferred}, "usage bucket unique arbiter", false},
		{"deferred arbiter alongside immediate", eventPK, []string{bucketUnique, bucketDeferred}, "usage bucket unique arbiter", false},
		{"unrelated deferred key is not inferred", eventPK, []string{
			bucketUnique, "ALTER TABLE %s ADD UNIQUE (user_id, quota) DEFERRABLE INITIALLY IMMEDIATE",
		}, "", false},
		{name: "readable materialized bucket with correct unique keys is not a table",
			eventDDL: eventPK, bucketDDL: []string{bucketIncluded},
			wantError: "missing or incompatible usage bucket unique arbiter", bucketView: true},
		{"same-named original relation cannot qualify shadow receipt", "", []string{bucketUnique}, "event receipt primary key", false},
		{"plain unique index is not the declared receipt primary key",
			"CREATE UNIQUE INDEX startup_event_unique ON %s (event_id)", []string{bucketUnique}, "event receipt primary key", false},
		{"receipt primary key also permits another account",
			"ALTER TABLE %s ADD PRIMARY KEY (event_id, user_id)", []string{bucketUnique}, "event receipt primary key", false},
		{"receipt primary key is deferrable",
			"ALTER TABLE %s ADD PRIMARY KEY (event_id) DEFERRABLE INITIALLY IMMEDIATE", []string{bucketUnique}, "event receipt primary key", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rollback := errors.New("discard isolated startup schema fixture")
			err := DB.Transaction(func(tx *gorm.DB) error {
				require.NoError(t, tx.Exec("CREATE SCHEMA speed_startup_arbiter_fixture").Error)
				const fixture = "speed_startup_arbiter_fixture."
				require.NoError(t, tx.Exec("CREATE TABLE "+fixture+receipt+" (LIKE "+receipt+")").Error)
				bucketDDL := "CREATE TABLE " + fixture + bucket + " (LIKE " + bucket + ")"
				if tc.bucketView {
					// Default WITH DATA makes an empty, readable MV. Its
					// matching covering index would pass the catalog-only
					// arbiter check without the relation-kind restriction.
					bucketDDL = "CREATE MATERIALIZED VIEW " + fixture + bucket + " AS SELECT * FROM " + bucket + " LIMIT 0"
				}
				require.NoError(t, tx.Exec(bucketDDL).Error)
				require.NoError(t, tx.Exec(`SELECT pg_catalog.set_config(
					'search_path', 'speed_startup_arbiter_fixture,' || pg_catalog.quote_ident(pg_catalog.current_schema()), true
				)`).Error)
				if tc.eventDDL != "" {
					require.NoError(t, tx.Exec(fmt.Sprintf(tc.eventDDL, receipt)).Error)
				}
				for _, ddl := range tc.bucketDDL {
					require.NoError(t, tx.Exec(fmt.Sprintf(ddl, bucket)).Error)
				}

				if tc.bucketView {
					stmt := &gorm.Statement{DB: tx}
					require.NoError(t, stmt.Parse(&SpeedBillingUsageBucket{}))
					rows, err := tx.Model(&SpeedBillingUsageBucket{}).Select(stmt.Schema.DBNames).Limit(0).Rows()
					require.NoError(t, err, "the materialized view satisfies the original mapped-column check")
					require.NoError(t, rows.Close())
				}
				err := CheckSpeedBillingSchema(t.Context(), tx)
				if tc.wantError == "" {
					require.NoError(t, err)
				} else {
					require.ErrorContains(t, err, "run CORE_IM21_MIGRATION_MODE=migrate")
					require.ErrorContains(t, err, tc.wantError)
					require.NotContains(t, err.Error(), "speed_startup_arbiter_fixture")
				}
				return rollback
			})
			require.ErrorIs(t, err, rollback)
		})
	}
	require.NoError(t, CheckSpeedBillingSchema(t.Context(), DB))
}
