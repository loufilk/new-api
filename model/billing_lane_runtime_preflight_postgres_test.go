package model

import (
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func fundedPreflightArguments(r *FundedLaneRuntimeV1) []any {
	return []any{r.epoch.loginOID, r.epoch.ownerOID, r.epoch.databaseOID,
		billingAdmissionWriterEpochGuardBody, fundedLaneV1RuntimeGuardBody}
}

func fundedPreflightProbeCalls(t *testing.T, admin *gorm.DB, sequence string) int64 {
	t.Helper()
	var count int64
	require.NoError(t, admin.Raw("SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM "+sequence).Scan(&count).Error)
	return count
}

// These objects can really run during planning, and they have the same native
// argument types as the catalog expressions. A false session result must not
// be the reason their side effects are avoided: the other two scalar predicates
// must still independently return true under this hostile search path.
func TestFundedLanePreflightSearchPathPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, observer := newFundedAuthorityObservedRuntime(t, f)
	var login string
	require.NoError(t, f.admin.Raw("SELECT rolname FROM pg_catalog.pg_roles WHERE oid=?", r.epoch.loginOID).Scan(&login).Error)
	require.NotEmpty(t, login)
	for _, statement := range []string{
		"CREATE SCHEMA authority_evil",
		"CREATE SEQUENCE authority_evil.operator_probe",
		"GRANT USAGE ON SCHEMA authority_evil TO " + pgx.Identifier{login}.Sanitize(),
		"GRANT USAGE ON SEQUENCE authority_evil.operator_probe TO " + pgx.Identifier{login}.Sanitize(),
	} {
		require.NoError(t, f.admin.Exec(statement).Error)
	}
	t.Cleanup(func() { require.NoError(t, f.admin.Exec("DROP SCHEMA authority_evil CASCADE").Error) })
	probes := []struct {
		name, typ, operator, constant string
	}{
		{"oid_equal", "pg_catalog.oid", "=", "1::pg_catalog.oid = 1::pg_catalog.oid"},
		{"oid_unequal", "pg_catalog.oid", "<>", "1::pg_catalog.oid <> 2::pg_catalog.oid"},
		{"int8_equal", "pg_catalog.int8", "=", "1::pg_catalog.int8 = 1::pg_catalog.int8"},
		{"int2_equal", "pg_catalog.int2", "=", "2::pg_catalog.int2 = 2::pg_catalog.int2"},
		{"int2_greater", "pg_catalog.int2", ">", "2::pg_catalog.int2 > 0::pg_catalog.int2"},
		{"name_equal", "pg_catalog.name", "=", "'x'::pg_catalog.name = 'x'::pg_catalog.name"},
		{"text_equal", "pg_catalog.text", "=", "'x'::pg_catalog.text = 'x'::pg_catalog.text"},
		{"char_equal", `pg_catalog."char"`, "=", `'r'::pg_catalog."char" = 'r'::pg_catalog."char"`},
		{"text_array_equal", "pg_catalog.text[]", "=", "ARRAY['x']::pg_catalog.text[] = ARRAY['x']::pg_catalog.text[]"},
		{"name_array_equal", "pg_catalog.name[]", "=", "ARRAY['x']::pg_catalog.name[] = ARRAY['x']::pg_catalog.name[]"},
	}
	for _, probe := range probes {
		require.NoError(t, f.admin.Exec(fmt.Sprintf(`CREATE FUNCTION authority_evil.%s(a %s,b %s)
 RETURNS pg_catalog.bool LANGUAGE plpgsql IMMUTABLE STRICT SET search_path TO pg_catalog AS $probe$
 BEGIN PERFORM pg_catalog.nextval('authority_evil.operator_probe'::pg_catalog.regclass);
 RETURN a OPERATOR(pg_catalog.%s) b; END $probe$`, probe.name, probe.typ, probe.typ, probe.operator)).Error)
		require.NoError(t, f.admin.Exec(fmt.Sprintf(`CREATE OPERATOR authority_evil.%s
 (LEFTARG=%s,RIGHTARG=%s,FUNCTION=authority_evil.%s)`, probe.operator, probe.typ, probe.typ, probe.name)).Error)
	}
	for _, typ := range []string{"oid", "text"} {
		require.NoError(t, f.admin.Exec(fmt.Sprintf(`CREATE FUNCTION authority_evil.type_%s(v pg_catalog.%s)
 RETURNS pg_catalog.bool LANGUAGE plpgsql IMMUTABLE SET search_path TO pg_catalog AS $probe$
 BEGIN PERFORM pg_catalog.nextval('authority_evil.operator_probe'::pg_catalog.regclass); RETURN true; END $probe$`, typ, typ)).Error)
		require.NoError(t, f.admin.Exec(fmt.Sprintf(`CREATE DOMAIN authority_evil.%s AS pg_catalog.%s
 CHECK(authority_evil.type_%s(VALUE))`, typ, typ, typ)).Error)
	}

	for _, mode := range []string{"force_generic_plan", "force_custom_plan"} {
		t.Run(mode, func(t *testing.T) {
			tx := r.main.WithContext(t.Context()).Begin()
			require.NoError(t, tx.Error)
			defer tx.Rollback()
			require.NoError(t, tx.Exec("SET LOCAL plan_cache_mode="+mode).Error)
			require.NoError(t, tx.Exec("SET LOCAL search_path=authority_evil,pg_catalog,public").Error)
			native := tx.Statement.ConnPool.(*sql.Tx)
			before := fundedPreflightProbeCalls(t, f.admin, "authority_evil.operator_probe")
			prepared, err := native.PrepareContext(t.Context(), fundedLaneV1PreflightSQL)
			require.NoError(t, err)
			defer prepared.Close()
			for range 2 {
				var session, epoch, runtime bool
				require.NoError(t, prepared.QueryRowContext(t.Context(), fundedPreflightArguments(r)...).Scan(&session, &epoch, &runtime))
				assert.False(t, session)
				assert.True(t, epoch, "the epoch catalog must be evaluated independently of the false session result")
				assert.True(t, runtime, "the runtime catalog must be evaluated independently of the false session result")
			}
			observer.queries.Store(0)
			require.ErrorIs(t, r.lockAuthority(tx), ErrFundedLaneV1Unavailable)
			assert.EqualValues(t, 1, observer.queries.Load(), "no definer statement is sent")
			assert.Equal(t, before, fundedPreflightProbeCalls(t, f.admin, "authority_evil.operator_probe"))

			// Positive controls prove every shadow is executable, including the
			// implicit comparisons behind IN/NOT IN and scalar-array operators.
			for _, probe := range probes {
				before = fundedPreflightProbeCalls(t, f.admin, "authority_evil.operator_probe")
				_, err = native.ExecContext(t.Context(), "EXPLAIN SELECT "+probe.constant)
				require.NoError(t, err, probe.name)
				assert.Greater(t, fundedPreflightProbeCalls(t, f.admin, "authority_evil.operator_probe"), before, probe.name)
			}
			for _, expression := range []string{
				"1::pg_catalog.oid IN (1::pg_catalog.oid,2::pg_catalog.oid)",
				"3::pg_catalog.oid NOT IN (1::pg_catalog.oid,2::pg_catalog.oid)",
				"1::pg_catalog.oid = ANY (ARRAY[1,2]::pg_catalog.oid[])",
				"3::pg_catalog.oid <> ALL (ARRAY[1,2]::pg_catalog.oid[])",
			} {
				before = fundedPreflightProbeCalls(t, f.admin, "authority_evil.operator_probe")
				_, err = native.ExecContext(t.Context(), "EXPLAIN SELECT "+expression)
				require.NoError(t, err)
				assert.Greater(t, fundedPreflightProbeCalls(t, f.admin, "authority_evil.operator_probe"), before, expression)
			}
			for _, expression := range []string{"'7'::oid", "'x'::text", "ARRAY['x']::text[]"} {
				before = fundedPreflightProbeCalls(t, f.admin, "authority_evil.operator_probe")
				_, err = native.ExecContext(t.Context(), "SELECT "+expression)
				require.NoError(t, err)
				assert.Greater(t, fundedPreflightProbeCalls(t, f.admin, "authority_evil.operator_probe"), before, expression)
			}
		})
	}
}

func TestFundedLanePreflightSessionPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, observer := newFundedAuthorityObservedRuntime(t, f)
	var login, owner, database string
	require.NoError(t, f.admin.Raw("SELECT rolname FROM pg_catalog.pg_roles WHERE oid=?", r.epoch.loginOID).Scan(&login).Error)
	require.NoError(t, f.admin.Raw("SELECT rolname FROM pg_catalog.pg_roles WHERE oid=?", r.epoch.ownerOID).Scan(&owner).Error)
	require.NoError(t, f.admin.Raw("SELECT pg_catalog.current_database()").Scan(&database).Error)
	for _, tc := range []struct {
		name, setup, teardown, command string
		options                        *sql.TxOptions
	}{
		{name: "repeatable_read", options: &sql.TxOptions{Isolation: sql.LevelRepeatableRead}},
		{name: "read_only", options: &sql.TxOptions{ReadOnly: true}},
		{name: "changed_role", setup: "GRANT " + pgx.Identifier{owner}.Sanitize() + " TO " + pgx.Identifier{login}.Sanitize(),
			teardown: "REVOKE " + pgx.Identifier{owner}.Sanitize() + " FROM " + pgx.Identifier{login}.Sanitize(), command: "SET LOCAL ROLE " + pgx.Identifier{owner}.Sanitize()},
		{name: "missing_model", setup: "ALTER TABLE public.tokens RENAME TO authority_hidden_tokens",
			teardown: "ALTER TABLE public.authority_hidden_tokens RENAME TO tokens"},
		{name: "temporary_model_shadow", setup: "GRANT TEMPORARY ON DATABASE " + pgx.Identifier{database}.Sanitize() + " TO " + pgx.Identifier{login}.Sanitize(),
			teardown: "REVOKE TEMPORARY ON DATABASE " + pgx.Identifier{database}.Sanitize() + " FROM " + pgx.Identifier{login}.Sanitize(), command: "CREATE TEMP TABLE users(id pg_catalog.int8) ON COMMIT DROP"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.setup != "" {
				require.NoError(t, f.admin.Exec(tc.setup).Error)
				t.Cleanup(func() { require.NoError(t, f.admin.Exec(tc.teardown).Error) })
			}
			// A connection that initialized pg_temp must not be returned to
			// this test's later otherwise-valid runtime transactions.
			r.pool.SetMaxIdleConns(0)
			defer r.pool.SetMaxIdleConns(2)
			tx := r.main.WithContext(t.Context()).Begin(tc.options)
			require.NoError(t, tx.Error)
			defer tx.Rollback()
			if tc.command != "" {
				require.NoError(t, tx.Exec(tc.command).Error)
			}
			before := readFundedAuthorityCalls(t, tx)
			observer.queries.Store(0)
			require.ErrorIs(t, r.lockAuthority(tx), ErrFundedLaneV1Unavailable)
			assert.EqualValues(t, 1, observer.queries.Load())
			assertFundedAuthorityCallDelta(t, tx, before, 0, 0)
		})
	}
	t.Run("invalid_native_context_is_rejected_before_sql", func(t *testing.T) {
		observer.queries.Store(0)
		require.ErrorIs(t, r.lockAuthority(nil), ErrFundedLaneV1Unavailable)
		require.ErrorIs(t, r.lockAuthority(r.main), ErrFundedLaneV1Unavailable)
		other := f.r.main.WithContext(t.Context()).Begin()
		require.NoError(t, other.Error)
		defer other.Rollback()
		require.ErrorIs(t, r.lockAuthority(other), ErrFundedLaneV1Unavailable)
		tx := r.main.WithContext(t.Context()).Begin()
		require.NoError(t, tx.Error)
		defer tx.Rollback()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, r.lockAuthority(tx.WithContext(ctx)), ErrFundedLaneV1Unavailable)
		assert.Zero(t, observer.queries.Load())
	})
}

func TestFundedLanePreflightCatalogPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, observer := newFundedAuthorityObservedRuntime(t, f)
	var definition, login, retired string
	require.NoError(t, f.admin.Raw(`SELECT pg_catalog.pg_get_functiondef(
 'newapi_funded_lane_control_v1.require_runtime(pg_catalog.int8,pg_catalog.text)'::pg_catalog.regprocedure)`).Scan(&definition).Error)
	require.NoError(t, f.admin.Raw("SELECT rolname FROM pg_catalog.pg_roles WHERE oid=?", r.epoch.loginOID).Scan(&login).Error)
	require.NoError(t, f.admin.Raw("SELECT rolname FROM pg_catalog.pg_roles WHERE oid=?", r.epoch.retiredOID[0]).Scan(&retired).Error)
	for _, tc := range []struct {
		name, change, restore string
	}{
		{"null_config", "ALTER FUNCTION newapi_funded_lane_control_v1.require_runtime(bigint,text) RESET ALL", definition},
		{"missing_runtime", "ALTER FUNCTION newapi_funded_lane_control_v1.require_runtime(bigint,text) RENAME TO authority_hidden_runtime", "ALTER FUNCTION newapi_funded_lane_control_v1.authority_hidden_runtime(bigint,text) RENAME TO require_runtime"},
		{"missing_writer", "ALTER FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) RENAME TO authority_hidden_writer", "ALTER FUNCTION newapi_account_admission_control_v1.authority_hidden_writer(bigint,text,text) RENAME TO require_writer_epoch"},
		{"changed_body", `CREATE OR REPLACE FUNCTION newapi_funded_lane_control_v1.require_runtime(p_generation bigint,p_candidate text)
 RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog SET row_security TO off
 AS $body$ BEGIN RETURN true; END $body$`, definition},
		{"changed_language", `CREATE OR REPLACE FUNCTION newapi_funded_lane_control_v1.require_runtime(p_generation bigint,p_candidate text)
 RETURNS boolean LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog SET row_security TO off
 AS $body$ SELECT true $body$`, definition},
		{"planner_support", "ALTER FUNCTION newapi_funded_lane_control_v1.require_runtime(bigint,text) SUPPORT pg_catalog.text_starts_with_support", definition},
		{"schema_outsider_acl", "GRANT USAGE ON SCHEMA newapi_account_admission_control_v1 TO PUBLIC", "REVOKE USAGE ON SCHEMA newapi_account_admission_control_v1 FROM PUBLIC"},
		{"function_outsider_acl", "GRANT EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) TO PUBLIC", "REVOKE EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) FROM PUBLIC"},
		{"login_is_member", "GRANT " + pgx.Identifier{retired}.Sanitize() + " TO " + pgx.Identifier{login}.Sanitize(), "REVOKE " + pgx.Identifier{retired}.Sanitize() + " FROM " + pgx.Identifier{login}.Sanitize()},
		{"login_is_granted_role", "GRANT " + pgx.Identifier{login}.Sanitize() + " TO " + pgx.Identifier{retired}.Sanitize(), "REVOKE " + pgx.Identifier{login}.Sanitize() + " FROM " + pgx.Identifier{retired}.Sanitize()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, f.admin.Exec(tc.change).Error)
			t.Cleanup(func() { require.NoError(t, f.admin.Exec(tc.restore).Error) })
			tx := r.main.WithContext(t.Context()).Begin()
			require.NoError(t, tx.Error)
			defer tx.Rollback()
			observer.queries.Store(0)
			require.ErrorIs(t, r.lockAuthority(tx), ErrFundedLaneV1Unavailable)
			assert.EqualValues(t, 1, observer.queries.Load(), "catalog rejection cannot send either definer statement")
		})
	}
	t.Run("null_expected_catalog_identity_cannot_become_true", func(t *testing.T) {
		tx := r.main.WithContext(t.Context()).Begin()
		require.NoError(t, tx.Error)
		defer tx.Rollback()
		args := fundedPreflightArguments(r)
		args[1] = nil
		var session, epoch, runtime bool
		require.NoError(t, tx.Statement.ConnPool.(*sql.Tx).QueryRowContext(t.Context(), fundedLaneV1PreflightSQL, args...).Scan(&session, &epoch, &runtime))
		assert.True(t, session)
		assert.False(t, epoch)
		assert.False(t, runtime)
	})
}

// First prove the real preflight rejects changed function bodies. Then exercise
// the unchanged second-statement scalar gate directly, so NULL, no identity,
// and multiple identities cannot accidentally invoke the runtime definer.
func TestFundedLanePreflightIdentityRowsPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, observer := newFundedAuthorityObservedRuntime(t, f)
	var writerDefinition, runtimeDefinition, owner string
	require.NoError(t, f.admin.Raw(`SELECT pg_catalog.pg_get_functiondef(
 'newapi_account_admission_control_v1.require_writer_epoch(pg_catalog.int8,pg_catalog.text,pg_catalog.text)'::pg_catalog.regprocedure)`).Scan(&writerDefinition).Error)
	require.NoError(t, f.admin.Raw(`SELECT pg_catalog.pg_get_functiondef(
 'newapi_funded_lane_control_v1.require_runtime(pg_catalog.int8,pg_catalog.text)'::pg_catalog.regprocedure)`).Scan(&runtimeDefinition).Error)
	require.NoError(t, f.admin.Raw("SELECT rolname FROM pg_catalog.pg_roles WHERE oid=?", r.epoch.ownerOID).Scan(&owner).Error)
	require.NoError(t, f.admin.Exec("CREATE SEQUENCE public.authority_identity_probe").Error)
	require.NoError(t, f.admin.Exec("GRANT USAGE ON SEQUENCE public.authority_identity_probe TO "+pgx.Identifier{owner}.Sanitize()).Error)
	t.Cleanup(func() {
		require.NoError(t, f.admin.Exec(writerDefinition).Error)
		require.NoError(t, f.admin.Exec(runtimeDefinition).Error)
		require.NoError(t, f.admin.Exec("DROP SEQUENCE public.authority_identity_probe").Error)
	})
	require.NoError(t, f.admin.Exec(`CREATE OR REPLACE FUNCTION newapi_funded_lane_control_v1.require_runtime(p_generation bigint,p_candidate text)
 RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER
 SET search_path TO pg_catalog SET row_security TO off AS $probe$
 BEGIN PERFORM pg_catalog.nextval('public.authority_identity_probe'::pg_catalog.regclass); RETURN true; END $probe$`).Error)
	roster, ok := r.epoch.canonicalRoster()
	require.True(t, ok)
	for _, tc := range []struct {
		name, system, sqlstate string
		rows                   int
	}{
		{"null_identity", "NULL::pg_catalog.text", "", 1},
		{"missing_identity", "'" + r.epoch.systemID + "'::pg_catalog.text", "", 0},
		{"multiple_identities", "'" + r.epoch.systemID + "'::pg_catalog.text", "21000", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, f.admin.Exec(fmt.Sprintf(`CREATE OR REPLACE FUNCTION newapi_account_admission_control_v1.require_writer_epoch(
 p_generation bigint,p_candidate text,p_retired text)
 RETURNS TABLE(system_identifier text,database_oid oid,login_oid oid,generation bigint)
 LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp AS $probe$
 SELECT %s,%d::pg_catalog.oid,%d::pg_catalog.oid,p_generation
 FROM pg_catalog.generate_series(1,%d) $probe$`, tc.system, r.epoch.databaseOID, r.epoch.loginOID, tc.rows)).Error)
			tx := r.main.WithContext(t.Context()).Begin()
			require.NoError(t, tx.Error)
			observer.queries.Store(0)
			require.ErrorIs(t, r.lockAuthority(tx), ErrFundedLaneV1Unavailable)
			assert.EqualValues(t, 1, observer.queries.Load())
			var allowed bool
			err := tx.Statement.ConnPool.(*sql.Tx).QueryRowContext(t.Context(), fundedLaneV1AuthorityGuardSQL,
				r.epoch.generation, hex.EncodeToString(r.epoch.candidate[:]), roster,
				r.epoch.systemID, r.epoch.databaseOID, r.epoch.loginOID).Scan(&allowed)
			if tc.sqlstate == "" {
				require.NoError(t, err)
				assert.False(t, allowed)
			} else {
				var pgErr *pgconn.PgError
				require.ErrorAs(t, err, &pgErr)
				assert.Equal(t, tc.sqlstate, pgErr.Code)
			}
			require.NoError(t, tx.Rollback().Error)
			assert.Zero(t, fundedPreflightProbeCalls(t, f.admin, "public.authority_identity_probe"))
		})
	}
	var positive bool
	require.NoError(t, r.main.Raw("SELECT newapi_funded_lane_control_v1.require_runtime(1,'probe')").Scan(&positive).Error)
	assert.True(t, positive)
	assert.EqualValues(t, 1, fundedPreflightProbeCalls(t, f.admin, "public.authority_identity_probe"))
}
