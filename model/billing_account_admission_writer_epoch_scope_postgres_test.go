package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Fixed pre-optimization guard is the differential oracle. Both functions run
// in the same real PG18.6 database, with identical definer/session identities.
const billingAdmissionWriterEpochUnscopedReferenceBody = `
DECLARE
  g newapi_account_admission_control_v1.writer_epoch%ROWTYPE;
  actual_login pg_catalog.oid;
  actual_db pg_catalog.oid;
BEGIN
  SELECT oid INTO STRICT actual_login FROM pg_catalog.pg_roles WHERE rolname=session_user;
  SELECT d.oid INTO STRICT actual_db FROM pg_catalog.pg_database d WHERE d.datname=pg_catalog.current_database();
  IF p_generation IS NULL OR p_generation <= 0 OR p_candidate IS NULL
     OR p_candidate !~ '^[a-f0-9]{64}$' OR p_retired IS NULL
     OR pg_catalog.octet_length(p_retired) NOT BETWEEN 3 AND 192 THEN
    RAISE EXCEPTION USING ERRCODE='42501', MESSAGE='ordinary_admission_epoch_denied';
  END IF;
  SELECT * INTO STRICT g FROM newapi_account_admission_control_v1.writer_epoch WHERE singleton FOR SHARE;
  IF g.phase IS DISTINCT FROM 'qualified' OR g.generation IS DISTINCT FROM p_generation
     OR g.candidate_sha256 IS DISTINCT FROM p_candidate OR g.retired_login_ids IS DISTINCT FROM p_retired
     OR g.login_oid IS DISTINCT FROM actual_login OR pg_catalog.pg_is_in_recovery()
     OR pg_catalog.current_setting('max_prepared_transactions') <> '0'
     OR EXISTS (SELECT 1 FROM pg_catalog.pg_prepared_xacts p WHERE p.database=pg_catalog.current_database())
     OR (SELECT pg_catalog.count(*) FROM (SELECT 1 FROM pg_catalog.pg_class c
         JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' LIMIT 4097) scope) > 4096 THEN
    RAISE EXCEPTION USING ERRCODE='42501', MESSAGE='ordinary_admission_epoch_denied';
  END IF;
  IF EXISTS (
    SELECT 1 FROM pg_catalog.jsonb_array_elements_text(p_retired::pg_catalog.jsonb) x(v)
    LEFT JOIN pg_catalog.pg_roles r ON r.oid::pg_catalog.int8=x.v::pg_catalog.int8
    WHERE r.oid IS NULL OR r.oid=actual_login OR r.rolname=current_user
       OR r.rolcanlogin OR r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls
       OR pg_catalog.has_database_privilege(r.oid,actual_db,'CONNECT,CREATE,TEMPORARY')
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m WHERE m.member=r.oid OR m.roleid=r.oid)
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_stat_activity a WHERE a.usesysid=r.oid)
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_namespace n
                  WHERE n.nspname IN ('public','newapi_account_admission_control_v1')
                  AND pg_catalog.has_schema_privilege(r.oid,n.oid,'CREATE'))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
                  WHERE n.nspname='public' AND c.relkind IN ('r','p','v','m','f')
                    AND (c.relowner=r.oid OR
                         pg_catalog.has_table_privilege(r.oid,c.oid,'INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER,MAINTAIN') OR
                         pg_catalog.has_any_column_privilege(r.oid,c.oid,'INSERT,UPDATE,REFERENCES')))
  ) THEN
    RAISE EXCEPTION USING ERRCODE='42501', MESSAGE='ordinary_admission_epoch_denied';
  END IF;
  RETURN QUERY SELECT c.system_identifier::pg_catalog.text, actual_db, actual_login, g.generation
  FROM pg_catalog.pg_control_system() c;
END
`

func installEpochScopeReference(t *testing.T, f *fundedLaneRuntimePGFixture) (string, string) {
	t.Helper()
	digest := sha256.Sum256([]byte(billingAdmissionWriterEpochUnscopedReferenceBody))
	require.Equal(t, "c951bce354d9d26412eb37bc123e145a7308f0087614e50e4b8029a90108bacc", hex.EncodeToString(digest[:]))
	var owner, runtime, retired string
	for id, name := range map[int64]*string{f.cfg.OwnerOID: &owner, f.cfg.LoginOID: &runtime, f.cfg.RetiredLoginOIDs[0]: &retired} {
		require.NoError(t, f.admin.Raw("SELECT rolname FROM pg_catalog.pg_roles WHERE oid=?", id).Scan(name).Error)
		require.NotEmpty(t, *name)
	}
	require.NoError(t, f.admin.Exec(`CREATE FUNCTION newapi_account_admission_control_v1.require_writer_epoch_reference(p_generation bigint,p_candidate text,p_retired text)
 RETURNS TABLE(system_identifier text,database_oid oid,login_oid oid,generation bigint)
 LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path TO pg_catalog,pg_temp
 AS $reference$`+billingAdmissionWriterEpochUnscopedReferenceBody+`$reference$`).Error)
	require.NoError(t, f.admin.Exec("ALTER FUNCTION newapi_account_admission_control_v1.require_writer_epoch_reference(bigint,text,text) OWNER TO "+pgx.Identifier{owner}.Sanitize()).Error)
	require.NoError(t, f.admin.Exec("REVOKE ALL ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch_reference(bigint,text,text) FROM PUBLIC").Error)
	require.NoError(t, f.admin.Exec("GRANT EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch_reference(bigint,text,text) TO "+pgx.Identifier{runtime}.Sanitize()).Error)
	return pgx.Identifier{retired}.Sanitize(), pgx.Identifier{owner}.Sanitize()
}

func epochScopeGuardSQL(reference bool) string {
	name := "require_writer_epoch"
	if reference {
		name += "_reference"
	}
	return "SELECT system_identifier,database_oid::bigint,login_oid::bigint,generation FROM newapi_account_admission_control_v1." + name + "($1::bigint,$2::text,$3::text)"
}

type epochScopeIdentity struct {
	system                      string
	database, login, generation int64
}

func readEpochScopeIdentity(row *sql.Row) (epochScopeIdentity, error) {
	var got epochScopeIdentity
	err := row.Scan(&got.system, &got.database, &got.login, &got.generation)
	return got, err
}

func assertEpochScopeDecision(t *testing.T, f *fundedLaneRuntimePGFixture, got epochScopeIdentity, err error, denied bool) {
	t.Helper()
	if denied {
		var permission *pgconn.PgError
		require.ErrorAs(t, err, &permission)
		assert.Equal(t, "42501", permission.Code)
		assert.Equal(t, "ordinary_admission_epoch_denied", permission.Message)
		return
	}
	require.NoError(t, err)
	assert.Equal(t, epochScopeIdentity{f.cfg.SystemIdentifier, f.cfg.DatabaseOID, f.cfg.LoginOID, f.cfg.Generation}, got)
}

func assertEpochScopeDifferential(t *testing.T, f *fundedLaneRuntimePGFixture, denied bool) {
	t.Helper()
	roster, ok := f.r.epoch.canonicalRoster()
	require.True(t, ok)
	for _, reference := range []bool{true, false} {
		var got epochScopeIdentity
		err := f.r.main.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
			var err error
			got, err = readEpochScopeIdentity(tx.Statement.ConnPool.(*sql.Tx).QueryRowContext(t.Context(), epochScopeGuardSQL(reference), f.cfg.Generation, f.cfg.CandidateSHA256, roster))
			return err
		})
		assertEpochScopeDecision(t, f, got, err, denied)
	}
	entered := false
	err := f.r.transaction(t.Context(), func(*gorm.DB) error { entered = true; return nil })
	if denied {
		require.ErrorIs(t, err, ErrFundedLaneV1Unavailable)
		assert.False(t, entered, "requalified runtime must stop before any financial callback")
	} else {
		require.NoError(t, err)
		assert.True(t, entered)
	}
}

func TestBillingAdmissionWriterEpochPublicScopePostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	retired, _ := installEpochScopeReference(t, f)
	for _, statement := range []string{
		"CREATE TABLE public.epoch_acl_table (id bigint, value bigint, removable bigint)",
		"CREATE TABLE public.epoch_acl_partition (id bigint, value bigint) PARTITION BY RANGE(id)",
		"CREATE TABLE public.epoch_acl_child PARTITION OF public.epoch_acl_partition FOR VALUES FROM(0) TO(100)",
		"CREATE VIEW public.epoch_acl_view AS SELECT id,value FROM public.epoch_acl_table",
		"CREATE MATERIALIZED VIEW public.epoch_acl_materialized AS SELECT id,value FROM public.epoch_acl_table WITH NO DATA",
		"CREATE FOREIGN DATA WRAPPER epoch_acl_fdw NO HANDLER",
		"CREATE SERVER epoch_acl_server FOREIGN DATA WRAPPER epoch_acl_fdw",
		"CREATE FOREIGN TABLE public.epoch_acl_foreign(id bigint,value bigint) SERVER epoch_acl_server",
		"CREATE SCHEMA epoch_acl_outside",
		"CREATE TABLE epoch_acl_outside.excluded(value bigint)",
	} {
		require.NoError(t, f.admin.Exec(statement).Error)
	}
	assertEpochScopeDifferential(t, f, false)
	for _, table := range []string{"epoch_acl_table", "epoch_acl_partition", "epoch_acl_child", "epoch_acl_view", "epoch_acl_materialized", "epoch_acl_foreign"} {
		t.Run(table+"_column_then_table_grants", func(t *testing.T) {
			relation := pgx.Identifier{"public", table}.Sanitize()
			require.NoError(t, f.admin.Exec("GRANT UPDATE(value) ON "+relation+" TO "+retired).Error)
			assertEpochScopeDifferential(t, f, true)
			require.NoError(t, f.admin.Exec("REVOKE UPDATE(value) ON "+relation+" FROM "+retired).Error)
			assertEpochScopeDifferential(t, f, false)
			require.NoError(t, f.admin.Exec("GRANT DELETE ON "+relation+" TO "+retired).Error)
			assertEpochScopeDifferential(t, f, true)
			require.NoError(t, f.admin.Exec("REVOKE DELETE ON "+relation+" FROM "+retired).Error)
			assertEpochScopeDifferential(t, f, false)
		})
	}
	t.Run("public_column_and_grant_option", func(t *testing.T) {
		require.NoError(t, f.admin.Exec("GRANT INSERT(value) ON public.epoch_acl_table TO PUBLIC").Error)
		assertEpochScopeDifferential(t, f, true)
		require.NoError(t, f.admin.Exec("REVOKE INSERT(value) ON public.epoch_acl_table FROM PUBLIC").Error)
		require.NoError(t, f.admin.Exec("GRANT REFERENCES(value) ON public.epoch_acl_table TO "+retired+" WITH GRANT OPTION").Error)
		assertEpochScopeDifferential(t, f, true)
		require.NoError(t, f.admin.Exec("REVOKE REFERENCES(value) ON public.epoch_acl_table FROM "+retired).Error)
		assertEpochScopeDifferential(t, f, false)
	})
	t.Run("all_table_write_masks", func(t *testing.T) {
		for _, privilege := range []string{"INSERT", "UPDATE", "TRUNCATE", "REFERENCES", "TRIGGER", "MAINTAIN"} {
			require.NoError(t, f.admin.Exec("GRANT "+privilege+" ON public.epoch_acl_table TO "+retired).Error)
			assertEpochScopeDifferential(t, f, true)
			require.NoError(t, f.admin.Exec("REVOKE "+privilege+" ON public.epoch_acl_table FROM "+retired).Error)
		}
		assertEpochScopeDifferential(t, f, false)
	})
	t.Run("read_only_and_outside_namespace_grants_remain_allowed", func(t *testing.T) {
		require.NoError(t, f.admin.Exec("GRANT SELECT(value) ON public.epoch_acl_table TO "+retired).Error)
		require.NoError(t, f.admin.Exec("GRANT ALL ON epoch_acl_outside.excluded TO "+retired).Error)
		assertEpochScopeDifferential(t, f, false)
		require.NoError(t, f.admin.Exec("REVOKE SELECT(value) ON public.epoch_acl_table FROM "+retired).Error)
		require.NoError(t, f.admin.Exec("REVOKE ALL ON epoch_acl_outside.excluded FROM "+retired).Error)
	})
	t.Run("dropped_column_acl_and_empty_acl", func(t *testing.T) {
		require.NoError(t, f.admin.Exec("GRANT UPDATE(removable) ON public.epoch_acl_table TO "+retired).Error)
		assertEpochScopeDifferential(t, f, true)
		require.NoError(t, f.admin.Exec("ALTER TABLE public.epoch_acl_table DROP COLUMN removable").Error)
		assertEpochScopeDifferential(t, f, false)
		// A real GRANT followed by REVOKE exercises PostgreSQL's empty/null ACL
		// representation. Production still delegates both to the native function.
		require.NoError(t, f.admin.Exec("GRANT UPDATE(value) ON public.epoch_acl_table TO "+retired).Error)
		require.NoError(t, f.admin.Exec("REVOKE UPDATE(value) ON public.epoch_acl_table FROM "+retired).Error)
		assertEpochScopeDifferential(t, f, false)
	})
	t.Run("owner_cannot_regrant_after_revoking_own_write_rights", func(t *testing.T) {
		var adminName string
		require.NoError(t, f.admin.Raw("SELECT current_user").Scan(&adminName).Error)
		require.NoError(t, f.admin.Exec("ALTER TABLE public.epoch_acl_table OWNER TO "+retired).Error)
		require.NoError(t, f.admin.Exec("REVOKE ALL ON public.epoch_acl_table FROM "+retired).Error)
		assertEpochScopeDifferential(t, f, true)
		require.NoError(t, f.admin.Exec("ALTER TABLE public.epoch_acl_table OWNER TO "+pgx.Identifier{adminName}.Sanitize()).Error)
		assertEpochScopeDifferential(t, f, false)
	})
	t.Run("default_acl_applied_to_new_table", func(t *testing.T) {
		require.NoError(t, f.admin.Exec("ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT UPDATE ON TABLES TO "+retired).Error)
		t.Cleanup(func() {
			require.NoError(t, f.admin.Exec("ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE UPDATE ON TABLES FROM "+retired).Error)
		})
		assertEpochScopeDifferential(t, f, false)
		require.NoError(t, f.admin.Exec("CREATE TABLE public.epoch_acl_default(value bigint)").Error)
		assertEpochScopeDifferential(t, f, true)
		require.NoError(t, f.admin.Exec("REVOKE UPDATE ON public.epoch_acl_default FROM "+retired).Error)
		assertEpochScopeDifferential(t, f, false)
	})
	t.Run("membership_both_directions_and_inherited_column_acl", func(t *testing.T) {
		helperName := fmt.Sprintf("epoch_scope_member_%d", f.cfg.DatabaseOID)
		helper := pgx.Identifier{helperName}.Sanitize()
		require.NoError(t, f.admin.Exec("CREATE ROLE "+helper+" NOLOGIN NOSUPERUSER NOINHERIT").Error)
		t.Cleanup(func() {
			require.NoError(t, f.admin.Exec("DROP OWNED BY "+helper).Error)
			require.NoError(t, f.admin.Exec("DROP ROLE "+helper).Error)
		})
		require.NoError(t, f.admin.Exec("GRANT UPDATE(value) ON public.epoch_acl_table TO "+helper).Error)
		assertEpochScopeDifferential(t, f, false)
		require.NoError(t, f.admin.Exec("GRANT "+helper+" TO "+retired+" WITH INHERIT TRUE").Error)
		assertEpochScopeDifferential(t, f, true)
		require.NoError(t, f.admin.Exec("REVOKE "+helper+" FROM "+retired).Error)
		require.NoError(t, f.admin.Exec("GRANT "+retired+" TO "+helper).Error)
		assertEpochScopeDifferential(t, f, true)
		require.NoError(t, f.admin.Exec("REVOKE "+retired+" FROM "+helper).Error)
		assertEpochScopeDifferential(t, f, false)
	})
	t.Run("role_database_and_schema_fences", func(t *testing.T) {
		for _, flag := range []string{"LOGIN", "SUPERUSER", "CREATEDB", "CREATEROLE", "REPLICATION", "BYPASSRLS"} {
			require.NoError(t, f.admin.Exec("ALTER ROLE "+retired+" "+flag).Error)
			assertEpochScopeDifferential(t, f, true)
			require.NoError(t, f.admin.Exec("ALTER ROLE "+retired+" NO"+flag).Error)
		}
		var database string
		require.NoError(t, f.admin.Raw("SELECT current_database()").Scan(&database).Error)
		for _, privilege := range []string{"CONNECT", "CREATE", "TEMPORARY"} {
			require.NoError(t, f.admin.Exec("GRANT "+privilege+" ON DATABASE "+pgx.Identifier{database}.Sanitize()+" TO "+retired).Error)
			assertEpochScopeDifferential(t, f, true)
			require.NoError(t, f.admin.Exec("REVOKE "+privilege+" ON DATABASE "+pgx.Identifier{database}.Sanitize()+" FROM "+retired).Error)
		}
		for _, schema := range []string{"public", "newapi_account_admission_control_v1"} {
			require.NoError(t, f.admin.Exec("GRANT CREATE ON SCHEMA "+pgx.Identifier{schema}.Sanitize()+" TO "+retired).Error)
			assertEpochScopeDifferential(t, f, true)
			require.NoError(t, f.admin.Exec("REVOKE CREATE ON SCHEMA "+pgx.Identifier{schema}.Sanitize()+" FROM "+retired).Error)
		}
		assertEpochScopeDifferential(t, f, false)
	})
	t.Run("retired_existing_backend_still_denies", func(t *testing.T) {
		var database, retiredName string
		require.NoError(t, f.admin.Raw("SELECT current_database()").Scan(&database).Error)
		require.NoError(t, f.admin.Raw("SELECT rolname FROM pg_catalog.pg_roles WHERE oid=?", f.cfg.RetiredLoginOIDs[0]).Scan(&retiredName).Error)
		require.NoError(t, f.admin.Exec("ALTER ROLE "+retired+" LOGIN").Error)
		require.NoError(t, f.admin.Exec("GRANT CONNECT ON DATABASE "+pgx.Identifier{database}.Sanitize()+" TO "+retired).Error)
		dialect := f.r.main.Dialector.(*postgres.Dialector)
		config, err := pgx.ParseConfig(dialect.Config.DSN)
		require.NoError(t, err)
		config.User = retiredName
		oldPool := stdlib.OpenDB(*config)
		defer oldPool.Close()
		oldConn, err := oldPool.Conn(t.Context())
		require.NoError(t, err)
		require.NoError(t, oldConn.PingContext(t.Context()))
		require.NoError(t, f.admin.Exec("ALTER ROLE "+retired+" NOLOGIN").Error)
		require.NoError(t, f.admin.Exec("REVOKE CONNECT ON DATABASE "+pgx.Identifier{database}.Sanitize()+" FROM "+retired).Error)
		assertEpochScopeDifferential(t, f, true)
		require.NoError(t, oldConn.Close())
		require.NoError(t, oldPool.Close())
		require.Eventually(t, func() bool {
			var n int64
			err := f.admin.Raw("SELECT count(*) FROM pg_catalog.pg_stat_activity WHERE usesysid=?", f.cfg.RetiredLoginOIDs[0]).Scan(&n).Error
			return err == nil && n == 0
		}, time.Second, time.Millisecond)
		assertEpochScopeDifferential(t, f, false)
	})
}

func TestBillingAdmissionWriterEpochScopePreparedPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	retired, _ := installEpochScopeReference(t, f)
	require.NoError(t, f.admin.Exec("CREATE TABLE public.epoch_prepared_acl(value bigint)").Error)
	roster, ok := f.r.epoch.canonicalRoster()
	require.True(t, ok)
	for _, mode := range []string{"force_generic_plan", "force_custom_plan"} {
		for _, reference := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s_reference_%t", mode, reference), func(t *testing.T) {
				conn, err := f.r.pool.Conn(t.Context())
				require.NoError(t, err)
				defer conn.Close()
				_, err = conn.ExecContext(t.Context(), "SET plan_cache_mode="+mode)
				require.NoError(t, err)
				defer conn.ExecContext(context.Background(), "RESET plan_cache_mode")
				stmt, err := conn.PrepareContext(t.Context(), epochScopeGuardSQL(reference))
				require.NoError(t, err)
				defer stmt.Close()
				for _, grant := range []bool{false, true, false, true, false, true, false} {
					command := "REVOKE UPDATE(value) ON public.epoch_prepared_acl FROM " + retired
					if grant {
						command = "GRANT UPDATE(value) ON public.epoch_prepared_acl TO " + retired
					}
					require.NoError(t, f.admin.Exec(command).Error)
					got, err := readEpochScopeIdentity(stmt.QueryRowContext(t.Context(), f.cfg.Generation, f.cfg.CandidateSHA256, roster))
					assertEpochScopeDecision(t, f, got, err, grant)
				}
				var plans int64
				column := "generic_plans"
				if mode == "force_custom_plan" {
					column = "custom_plans"
				}
				require.NoError(t, conn.QueryRowContext(t.Context(), "SELECT coalesce(sum("+column+"),0)::bigint FROM pg_catalog.pg_prepared_statements WHERE statement LIKE '%require_writer_epoch%'").Scan(&plans))
				assert.GreaterOrEqual(t, plans, int64(7))
			})
		}
	}
}

func TestBillingAdmissionWriterEpochScopeCasePlanPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	retired, owner := installEpochScopeReference(t, f)
	for _, statement := range []string{
		"CREATE TABLE public.epoch_case_target(value bigint)",
		"CREATE SCHEMA epoch_case_outside",
		"CREATE TABLE epoch_case_outside.epoch_case_target(value bigint)",
		"GRANT UPDATE(value) ON epoch_case_outside.epoch_case_target TO " + retired,
	} {
		require.NoError(t, f.admin.Exec(statement).Error)
	}
	assertEpochScopeDifferential(t, f, false)

	// Explain the installed permission statement in its real definer context.
	// The namespace equality must stay inside CASE even if the planner combines
	// it with a join filter; a sibling AND alone does not gate native evaluation.
	var body string
	require.NoError(t, f.admin.Raw("SELECT prosrc FROM pg_catalog.pg_proc WHERE oid='newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text)'::regprocedure").Scan(&body).Error)
	_, permission, ok := strings.Cut(body, "\n  IF EXISTS (")
	require.True(t, ok)
	permission, _, ok = strings.Cut(permission, "\n  ) THEN")
	require.True(t, ok)
	query := strings.NewReplacer("p_retired", "$1", "actual_login", "$2::pg_catalog.oid", "actual_db", "$3::pg_catalog.oid").Replace("SELECT EXISTS (" + permission + "\n)")
	roster, ok := f.r.epoch.canonicalRoster()
	require.True(t, ok)
	adminPool, err := f.admin.DB()
	require.NoError(t, err)
	joinPattern := regexp.MustCompile(`([a-z_][a-z_0-9]*)\.relnamespace = ([a-z_][a-z_0-9]*)\.oid`)
	for _, mode := range []string{"force_generic_plan", "force_custom_plan"} {
		t.Run(mode, func(t *testing.T) {
			conn, err := adminPool.Conn(t.Context())
			require.NoError(t, err)
			defer conn.Close()
			defer conn.ExecContext(context.Background(), "DEALLOCATE epoch_scope_case_plan")
			tx, err := conn.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
			require.NoError(t, err)
			defer tx.Rollback()
			for _, statement := range []string{
				"SET LOCAL ROLE " + owner,
				"SET LOCAL search_path=pg_catalog,pg_temp",
				"SET LOCAL plan_cache_mode=" + mode,
				"PREPARE epoch_scope_case_plan(text,oid,oid) AS " + query,
			} {
				_, err = tx.ExecContext(t.Context(), statement)
				require.NoError(t, err)
			}
			execute := fmt.Sprintf("EXECUTE epoch_scope_case_plan('%s',%d,%d)", roster, f.cfg.LoginOID, f.cfg.DatabaseOID)
			var raw []byte
			require.NoError(t, tx.QueryRowContext(t.Context(), "EXPLAIN (VERBOSE,FORMAT JSON) "+execute).Scan(&raw))
			type planNode struct {
				Filter        string     `json:"Filter"`
				JoinFilter    string     `json:"Join Filter"`
				IndexCond     string     `json:"Index Cond"`
				OneTimeFilter string     `json:"One-Time Filter"`
				Plans         []planNode `json:"Plans"`
			}
			var plans []struct{ Plan planNode }
			require.NoError(t, common.Unmarshal(raw, &plans))
			require.Len(t, plans, 1)
			nativeExpressions := 0
			pending := []planNode{plans[0].Plan}
			for len(pending) > 0 {
				node := pending[0]
				pending = append(pending[1:], node.Plans...)
				for _, expression := range []string{node.Filter, node.JoinFilter, node.IndexCond, node.OneTimeFilter} {
					if !strings.Contains(expression, "has_table_privilege(") && !strings.Contains(expression, "has_any_column_privilege(") {
						continue
					}
					nativeExpressions++
					condition, _, ok := strings.Cut(expression, " THEN ")
					require.True(t, ok, expression)
					_, condition, ok = strings.Cut(condition, "CASE WHEN ")
					require.True(t, ok, expression)
					aliases := joinPattern.FindStringSubmatch(condition)
					require.Len(t, aliases, 3, condition)
					assert.Contains(t, condition, aliases[2]+".nspname = 'public'")
					assert.Contains(t, condition, aliases[1]+".relkind = ANY ('{r,p,v,m,f}'")
				}
			}
			assert.Positive(t, nativeExpressions)
			var denied bool
			require.NoError(t, tx.QueryRowContext(t.Context(), execute).Scan(&denied))
			assert.False(t, denied, "the same-name outside grant must remain outside the public relation scope")
			require.NoError(t, tx.Commit())

			// The extracted SELECT above checks the plan gate. Live permission
			// changes must exercise the complete VOLATILE authorization function,
			// including its SPI commands, under the actual runtime login. Keep one
			// outer transaction per function: each first call after external DDL
			// must observe it without an intervening query refreshing this backend.
			for _, reference := range []bool{true, false} {
				func() {
					liveConn, err := f.r.pool.Conn(t.Context())
					require.NoError(t, err)
					defer liveConn.Close()
					liveTx, err := liveConn.BeginTx(t.Context(), nil)
					require.NoError(t, err)
					defer liveTx.Rollback()
					_, err = liveTx.ExecContext(t.Context(), "SET LOCAL plan_cache_mode="+mode)
					require.NoError(t, err)
					stmt, err := liveTx.PrepareContext(t.Context(), epochScopeGuardSQL(reference))
					require.NoError(t, err)
					defer stmt.Close()
					for _, grant := range []bool{false, true, false, true, false} {
						_, err = liveTx.ExecContext(t.Context(), "SAVEPOINT epoch_case_live")
						require.NoError(t, err)
						statement := "REVOKE UPDATE(value) ON public.epoch_case_target FROM " + retired
						if grant {
							statement = "GRANT UPDATE(value) ON public.epoch_case_target TO " + retired
						}
						require.NoError(t, f.admin.Exec(statement).Error)
						got, err := readEpochScopeIdentity(stmt.QueryRowContext(t.Context(), f.cfg.Generation, f.cfg.CandidateSHA256, roster))
						assertEpochScopeDecision(t, f, got, err, grant)
						_, err = liveTx.ExecContext(t.Context(), "ROLLBACK TO SAVEPOINT epoch_case_live")
						require.NoError(t, err)
						_, err = liveTx.ExecContext(t.Context(), "RELEASE SAVEPOINT epoch_case_live")
						require.NoError(t, err)
					}
					require.NoError(t, liveTx.Commit())
				}()
			}
		})
	}
}

func TestBillingAdmissionWriterEpochScopeConcurrentDDLPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	retired, _ := installEpochScopeReference(t, f)
	require.NoError(t, f.admin.Exec("CREATE TABLE public.epoch_concurrent_acl(value bigint)").Error)
	roster, ok := f.r.epoch.canonicalRoster()
	require.True(t, ok)
	for _, reference := range []bool{true, false} {
		for _, grant := range []bool{true, false} {
			t.Run(fmt.Sprintf("reference_%t_grant_%t_after_statement_start", reference, grant), func(t *testing.T) {
				// The caller has started the exact guard statement but is stopped at its
				// original epoch row lock. A separate connection commits GRANT/REVOKE
				// before that lock is released. The permission statement must see it.
				initial := "REVOKE UPDATE(value) ON public.epoch_concurrent_acl FROM " + retired
				mutation := "GRANT UPDATE(value) ON public.epoch_concurrent_acl TO " + retired
				if !grant {
					initial, mutation = mutation, initial
				}
				require.NoError(t, f.admin.Exec(initial).Error)
				blocker := f.admin.Begin()
				require.NoError(t, blocker.Error)
				defer blocker.Rollback()
				require.NoError(t, blocker.Exec("SELECT singleton FROM newapi_account_admission_control_v1.writer_epoch WHERE singleton FOR UPDATE").Error)
				conn, err := f.r.pool.Conn(t.Context())
				require.NoError(t, err)
				defer conn.Close()
				var pid int
				require.NoError(t, conn.QueryRowContext(t.Context(), "SELECT pg_catalog.pg_backend_pid()").Scan(&pid))
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				type answer struct {
					got epochScopeIdentity
					err error
				}
				done := make(chan answer, 1)
				go func() {
					got, e := readEpochScopeIdentity(conn.QueryRowContext(ctx, epochScopeGuardSQL(reference), f.cfg.Generation, f.cfg.CandidateSHA256, roster))
					done <- answer{got, e}
				}()
				require.Eventually(t, func() bool {
					var blocked bool
					err := f.admin.Raw("SELECT wait_event_type='Lock' AND cardinality(pg_catalog.pg_blocking_pids(pid))>0 FROM pg_catalog.pg_stat_activity WHERE pid=?", pid).Scan(&blocked).Error
					return err == nil && blocked
				}, time.Second, time.Millisecond)
				require.NoError(t, f.admin.Exec(mutation).Error)
				require.NoError(t, blocker.Commit().Error)
				result := <-done
				assertEpochScopeDecision(t, f, result.got, result.err, grant)
				require.NoError(t, f.admin.Exec("REVOKE UPDATE(value) ON public.epoch_concurrent_acl FROM "+retired).Error)
			})
		}
	}
	// New relation discovery must also remain live across transactions and a
	// prepared function plan, including a relation moved into the public scope.
	t.Run("new_and_moved_relations_are_not_cached", func(t *testing.T) {
		assertEpochScopeDifferential(t, f, false)
		require.NoError(t, f.admin.Exec("CREATE SCHEMA epoch_late_scope").Error)
		require.NoError(t, f.admin.Exec("CREATE TABLE epoch_late_scope.new_table(value bigint)").Error)
		require.NoError(t, f.admin.Exec("GRANT UPDATE(value) ON epoch_late_scope.new_table TO "+retired).Error)
		assertEpochScopeDifferential(t, f, false)
		require.NoError(t, f.admin.Exec("ALTER TABLE epoch_late_scope.new_table SET SCHEMA public").Error)
		assertEpochScopeDifferential(t, f, true)
		require.NoError(t, f.admin.Exec("REVOKE UPDATE(value) ON public.new_table FROM "+retired).Error)
		assertEpochScopeDifferential(t, f, false)
	})
}
