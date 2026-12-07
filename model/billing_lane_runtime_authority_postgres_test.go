package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Count actual client queries while retaining the native sql.DB/sql.Tx and
// unmodified pgx results, planner, role checks and PostgreSQL row locks.
type fundedAuthorityQueryConnector struct {
	driver.Connector
	queries atomic.Int64
}

func (c *fundedAuthorityQueryConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	pg, ok := conn.(*stdlib.Conn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("authority fixture requires native pgx connection")
	}
	return &fundedAuthorityQueryConn{Conn: pg, observer: c}, nil
}

type fundedAuthorityQueryConn struct {
	*stdlib.Conn
	observer *fundedAuthorityQueryConnector
}

func (c *fundedAuthorityQueryConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.observer.queries.Add(1)
	return c.Conn.QueryContext(ctx, query, args)
}

func newFundedAuthorityObservedRuntime(t *testing.T, f *fundedLaneRuntimePGFixture) (*FundedLaneRuntimeV1, *fundedAuthorityQueryConnector) {
	t.Helper()
	dialect, ok := f.r.main.Dialector.(*postgres.Dialector)
	require.True(t, ok)
	cfg, err := pgx.ParseConfig(dialect.Config.DSN)
	require.NoError(t, err)
	// Per-transaction server counters prove which definer actually ran, without
	// changing either reviewed function or relying on asynchronous global stats.
	require.NoError(t, f.admin.Exec("ALTER ROLE "+pgx.Identifier{cfg.User}.Sanitize()+" SET track_functions='pl'").Error)
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	observer := &fundedAuthorityQueryConnector{Connector: stdlib.GetConnector(*cfg)}
	pool := sql.OpenDB(observer)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	pool.SetMaxOpenConns(2)
	pool.SetMaxIdleConns(2)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true, Logger: logger.Discard})
	require.NoError(t, err)
	r, err := NewFundedLaneRuntimeV1(t.Context(), db, f.cfg)
	require.NoError(t, err)
	return r, observer
}

type fundedAuthorityCallCounts struct {
	WriterCalls  int64
	RuntimeCalls int64
}

func readFundedAuthorityCalls(t *testing.T, tx *gorm.DB) fundedAuthorityCallCounts {
	t.Helper()
	var calls fundedAuthorityCallCounts
	require.NoError(t, tx.Raw(`SELECT
 coalesce((SELECT calls FROM pg_catalog.pg_stat_xact_user_functions WHERE funcid='newapi_account_admission_control_v1.require_writer_epoch(pg_catalog.int8,pg_catalog.text,pg_catalog.text)'::pg_catalog.regprocedure),0) AS writer_calls,
 coalesce((SELECT calls FROM pg_catalog.pg_stat_xact_user_functions WHERE funcid='newapi_funded_lane_control_v1.require_runtime(pg_catalog.int8,pg_catalog.text)'::pg_catalog.regprocedure),0) AS runtime_calls`).Scan(&calls).Error)
	return calls
}

func assertFundedAuthorityCallDelta(t *testing.T, tx *gorm.DB, before fundedAuthorityCallCounts, writer, runtime int64) {
	t.Helper()
	// Pending backend counters can include earlier, not yet flushed calls.
	// Compare only this authority check within the same original transaction.
	after := readFundedAuthorityCalls(t, tx)
	assert.Equal(t, writer, after.WriterCalls-before.WriterCalls)
	assert.Equal(t, runtime, after.RuntimeCalls-before.RuntimeCalls)
}

func TestFundedLaneAuthorityPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, observer := newFundedAuthorityObservedRuntime(t, f)
	t.Run("three_client_queries_and_both_original_locks_until_commit", func(t *testing.T) {
		tx := r.main.WithContext(t.Context()).Begin()
		require.NoError(t, tx.Error)
		defer tx.Rollback()
		before := readFundedAuthorityCalls(t, tx)
		observer.queries.Store(0)
		require.NoError(t, r.lockAuthority(tx))
		assert.EqualValues(t, 3, observer.queries.Load())
		assertFundedAuthorityCallDelta(t, tx, before, 1, 1)
		for _, table := range []string{"newapi_account_admission_control_v1.writer_epoch", "newapi_funded_lane_control_v1.installation"} {
			blocked := f.admin.Transaction(func(other *gorm.DB) error {
				return other.Exec("SELECT singleton FROM " + table + " WHERE singleton FOR UPDATE NOWAIT").Error
			})
			var lockErr *pgconn.PgError
			require.ErrorAs(t, blocked, &lockErr)
			assert.Equal(t, "55P03", lockErr.Code)
		}
		require.NoError(t, tx.Commit().Error)
		for _, table := range []string{"newapi_account_admission_control_v1.writer_epoch", "newapi_funded_lane_control_v1.installation"} {
			require.NoError(t, f.admin.Transaction(func(other *gorm.DB) error {
				return other.Exec("SELECT singleton FROM " + table + " WHERE singleton FOR UPDATE NOWAIT").Error
			}))
		}
	})
	t.Run("wrong_session_stops_before_catalog_planning", func(t *testing.T) {
		tx := r.main.WithContext(t.Context()).Begin()
		require.NoError(t, tx.Error)
		defer tx.Rollback()
		require.NoError(t, tx.Exec("SET LOCAL search_path=public,pg_catalog").Error)
		before := readFundedAuthorityCalls(t, tx)
		observer.queries.Store(0)
		require.ErrorIs(t, r.lockAuthority(tx), ErrFundedLaneV1Unavailable)
		assert.EqualValues(t, 1, observer.queries.Load())
		assertFundedAuthorityCallDelta(t, tx, before, 0, 0)
	})
	for _, tc := range []struct {
		name, change, restore string
	}{
		{"writer_volatility", "ALTER FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) IMMUTABLE", "ALTER FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) VOLATILE"},
		{"runtime_volatility", "ALTER FUNCTION newapi_funded_lane_control_v1.require_runtime(bigint,text) IMMUTABLE", "ALTER FUNCTION newapi_funded_lane_control_v1.require_runtime(bigint,text) VOLATILE"},
		{"runtime_parallel", "ALTER FUNCTION newapi_funded_lane_control_v1.require_runtime(bigint,text) PARALLEL SAFE", "ALTER FUNCTION newapi_funded_lane_control_v1.require_runtime(bigint,text) PARALLEL UNSAFE"},
		{"runtime_public_execute", "GRANT EXECUTE ON FUNCTION newapi_funded_lane_control_v1.require_runtime(bigint,text) TO PUBLIC", "REVOKE EXECUTE ON FUNCTION newapi_funded_lane_control_v1.require_runtime(bigint,text) FROM PUBLIC"},
	} {
		t.Run(tc.name+"_denies_before_either_guard", func(t *testing.T) {
			require.NoError(t, f.admin.Exec(tc.change).Error)
			t.Cleanup(func() { require.NoError(t, f.admin.Exec(tc.restore).Error) })
			tx := r.main.WithContext(t.Context()).Begin()
			require.NoError(t, tx.Error)
			defer tx.Rollback()
			before := readFundedAuthorityCalls(t, tx)
			observer.queries.Store(0)
			require.ErrorIs(t, r.lockAuthority(tx), ErrFundedLaneV1Unavailable)
			assert.EqualValues(t, 2, observer.queries.Load())
			assertFundedAuthorityCallDelta(t, tx, before, 0, 0)
		})
	}
	t.Run("unqualified_immutable_body_is_never_planned", func(t *testing.T) {
		require.NoError(t, f.admin.Exec("CREATE SEQUENCE public.authority_planner_probe").Error)
		var ownerName string
		require.NoError(t, f.admin.Raw("SELECT rolname FROM pg_catalog.pg_roles WHERE oid=?", f.cfg.OwnerOID).Scan(&ownerName).Error)
		require.NotEmpty(t, ownerName)
		require.NoError(t, f.admin.Exec("GRANT USAGE ON SEQUENCE public.authority_planner_probe TO "+pgx.Identifier{ownerName}.Sanitize()).Error)
		t.Cleanup(func() {
			require.NoError(t, f.admin.Exec(`CREATE OR REPLACE FUNCTION newapi_funded_lane_control_v1.require_runtime(p_generation bigint,p_candidate text)
 RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER
 SET search_path TO pg_catalog SET row_security TO off AS $runtime_body$`+fundedLaneV1RuntimeGuardBody+`$runtime_body$`).Error)
			require.NoError(t, f.admin.Exec("DROP SEQUENCE public.authority_planner_probe").Error)
		})
		require.NoError(t, f.admin.Exec(`CREATE OR REPLACE FUNCTION newapi_funded_lane_control_v1.require_runtime(p_generation bigint,p_candidate text)
 RETURNS boolean LANGUAGE plpgsql IMMUTABLE SECURITY DEFINER
 SET search_path TO pg_catalog SET row_security TO off AS $probe$
 BEGIN PERFORM pg_catalog.nextval('public.authority_planner_probe'::pg_catalog.regclass); RETURN true; END
 $probe$`).Error)
		tx := r.main.WithContext(t.Context()).Begin()
		require.NoError(t, tx.Error)
		observer.queries.Store(0)
		require.ErrorIs(t, r.lockAuthority(tx), ErrFundedLaneV1Unavailable)
		assert.EqualValues(t, 2, observer.queries.Load())
		require.NoError(t, tx.Rollback().Error)
		var planned bool
		require.NoError(t, f.admin.Raw("SELECT is_called FROM public.authority_planner_probe").Scan(&planned).Error)
		assert.False(t, planned)
		// EXPLAIN without ANALYZE is the positive control: this malformed
		// immutable function really executes during planning if sent to PG.
		require.NoError(t, r.main.Exec("EXPLAIN SELECT newapi_funded_lane_control_v1.require_runtime(1, 'probe')").Error)
		require.NoError(t, f.admin.Raw("SELECT is_called FROM public.authority_planner_probe").Scan(&planned).Error)
		assert.True(t, planned)
	})
	t.Run("mismatched_writer_identity_never_calls_runtime", func(t *testing.T) {
		original := r.epoch.systemID
		r.epoch.systemID = "1"
		require.NotEqual(t, original, r.epoch.systemID)
		defer func() { r.epoch.systemID = original }()
		tx := r.main.WithContext(t.Context()).Begin()
		require.NoError(t, tx.Error)
		defer tx.Rollback()
		before := readFundedAuthorityCalls(t, tx)
		observer.queries.Store(0)
		require.ErrorIs(t, r.lockAuthority(tx), ErrFundedLaneV1Unavailable)
		assert.EqualValues(t, 3, observer.queries.Load())
		assertFundedAuthorityCallDelta(t, tx, before, 1, 0)
		// An independent writer can still lock installation: the CASE did not
		// run the second guard after a valid but mismatched writer observation.
		require.NoError(t, f.admin.Transaction(func(other *gorm.DB) error {
			return other.Exec("SELECT singleton FROM newapi_funded_lane_control_v1.installation WHERE singleton FOR UPDATE NOWAIT").Error
		}))
	})
	for _, tc := range []struct {
		name, table, active string
	}{
		{"writer", "newapi_account_admission_control_v1.writer_epoch", "qualified"},
		{"runtime", "newapi_funded_lane_control_v1.installation", "active"},
	} {
		t.Run(tc.name+"_stop_is_observed_in_the_next_transaction", func(t *testing.T) {
			require.NoError(t, f.admin.Exec("UPDATE "+tc.table+" SET phase='stopped' WHERE singleton").Error)
			t.Cleanup(func() {
				require.NoError(t, f.admin.Exec("UPDATE "+tc.table+" SET phase=? WHERE singleton", tc.active).Error)
			})
			require.ErrorIs(t, r.transaction(t.Context(), func(*gorm.DB) error {
				require.FailNow(t, "stopped authority reached a financial callback")
				return nil
			}), ErrFundedLaneV1Unavailable)
		})
	}
}
