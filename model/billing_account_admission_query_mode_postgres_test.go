package model

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type preparedAdmissionProbeTraceKey struct{}

type preparedAdmissionCancelProbeTracer struct {
	cancel    context.CancelFunc
	canaries  atomic.Int32
	completed atomic.Bool
}

func (tracer *preparedAdmissionCancelProbeTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, preparedAdmissionProbeTraceKey{}, data.SQL)
}

func (tracer *preparedAdmissionCancelProbeTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if data.Err != nil {
		return
	}
	switch ctx.Value(preparedAdmissionProbeTraceKey{}) {
	case billingAdmissionPreparedCanarySQL:
		tracer.canaries.Add(1)
	case billingAdmissionPreparedObservationSQL:
		tracer.completed.Store(true)
		tracer.cancel()
	}
}

func preparedAdmissionTestDSN(t *testing.T, runtime *gorm.DB, capacity string) string {
	t.Helper()
	dialector, ok := runtime.Dialector.(*postgres.Dialector)
	require.True(t, ok)
	parsed, err := url.Parse(dialector.DSN)
	require.NoError(t, err)
	query := parsed.Query()
	if capacity != "" {
		query.Set("statement_cache_capacity", capacity)
	}
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

func TestBillingAdmissionPreparedPoolPostgres(t *testing.T) {
	for _, mode := range []string{"native_protocol", "disabled_cache", "global_cache_default", "canary_observation_denied", "canceled_after_observation"} {
		t.Run(mode, func(t *testing.T) {
			admin, original, _ := billingAdmissionQualifiedPGFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			tracer := &preparedAdmissionCancelProbeTracer{cancel: cancel}
			capacity := "512"
			if mode == "disabled_cache" {
				capacity = "0"
			}
			configuration := postgres.Config{DSN: preparedAdmissionTestDSN(t, original, capacity),
				PreferSimpleProtocol: mode != "global_cache_default"}
			if mode == "canceled_after_observation" {
				cfg, err := pgx.ParseConfig(configuration.DSN)
				require.NoError(t, err)
				cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
				cfg.Tracer = tracer
				configuration.Conn = stdlib.OpenDB(*cfg, stdlib.OptionBeforeConnect(billingAdmissionPreparedBeforeConnect))
			}
			db, err := gorm.Open(postgres.New(configuration), &gorm.Config{Logger: logger.Discard})
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			pool.SetMaxOpenConns(1)
			pool.SetMaxIdleConns(1)
			t.Cleanup(func() { require.NoError(t, pool.Close()) })
			previous := DB
			DB = db
			t.Cleanup(func() { DB = previous })
			var pid int
			require.NoError(t, db.Raw("SELECT pg_catalog.pg_backend_pid()").Scan(&pid).Error)
			require.Positive(t, pid)
			if mode == "canary_observation_denied" {
				require.NoError(t, admin.Exec("REVOKE SELECT ON pg_catalog.pg_prepared_statements FROM PUBLIC").Error)
			}
			err = probeBillingAdmissionPreparedPool(ctx, db, pool)
			if mode == "native_protocol" {
				require.NoError(t, err)
				var fromSQL bool
				var calls int64
				require.NoError(t, db.Raw(`SELECT from_sql,generic_plans+custom_plans
 FROM pg_catalog.pg_prepared_statements WHERE statement=?`, billingAdmissionPreparedCanarySQL).Row().Scan(&fromSQL, &calls))
				require.False(t, fromSQL)
				require.GreaterOrEqual(t, calls, int64(2))
				t.Logf("startup_protocol_probe backend_pid=%d from_sql=%v calls=%d", pid, fromSQL, calls)
			} else {
				require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
				require.Zero(t, pool.Stats().OpenConnections, "a failed probe must discard the physical connection")
				require.Eventually(t, func() bool {
					var alive int64
					return admin.Raw("SELECT count(*) FROM pg_catalog.pg_stat_activity WHERE pid=?", pid).Scan(&alive).Error == nil && alive == 0
				}, time.Second, time.Millisecond)
			}
			if mode == "canceled_after_observation" {
				require.EqualValues(t, 2, tracer.canaries.Load())
				require.True(t, tracer.completed.Load(), "both canaries and their real server observation finished before cancellation")
				require.ErrorIs(t, ctx.Err(), context.Canceled)
			}
			require.Nil(t, billingAdmissionRuntimeState.Load())
		})
	}
	t.Run("primary_opener_checks_each_new_connection_config", func(t *testing.T) {
		_, original, _ := billingAdmissionQualifiedPGFixture(t)
		for _, capacity := range []string{"0", "-1"} {
			t.Setenv(billingAdmissionQueryModeEnvironment, billingAdmissionCachedQueryModeName)
			t.Setenv("TEST_PREPARED_MODE_DSN", preparedAdmissionTestDSN(t, original, capacity))
			db, _, err := chooseDB("TEST_PREPARED_MODE_DSN", false)
			require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
			if db != nil {
				pool, poolErr := db.DB()
				require.NoError(t, poolErr)
				require.Zero(t, pool.Stats().OpenConnections)
				require.NoError(t, pool.Close())
			}
		}
		// A zero cache remains valid for the unchanged default simple path.
		t.Setenv(billingAdmissionQueryModeEnvironment, "")
		t.Setenv("TEST_PREPARED_MODE_DSN", preparedAdmissionTestDSN(t, original, "0"))
		db, _, err := chooseDB("TEST_PREPARED_MODE_DSN", false)
		require.NoError(t, err)
		pool, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, pool.Close())
	})
}

// Install the exact shipped epoch routine only into the existing random owned
// component database. Runtime gets the same EXECUTE-only control interface as
// the real HTTP fixture; no model predicate is stubbed or relaxed.
func installPreparedAdmissionTestEpoch(t *testing.T, admin *gorm.DB, runtimeRole string) billingAdmissionRuntimeConfig {
	t.Helper()
	suffix := strings.TrimPrefix(runtimeRole, "qa_reader_")
	require.Regexp(t, `^[a-f0-9]{24}$`, suffix)
	control, retired := "qa_plan_control_"+suffix, "qa_plan_retired_"+suffix
	for _, role := range []string{control, retired} {
		require.NoError(t, admin.Exec("CREATE ROLE "+role+" NOLOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION").Error)
	}
	t.Cleanup(func() {
		for _, role := range []string{control, retired} {
			require.NoError(t, admin.Exec("DROP OWNED BY "+role+" CASCADE").Error)
			require.NoError(t, admin.Exec("DROP ROLE "+role).Error)
		}
	})
	for _, statement := range []string{
		"CREATE SCHEMA newapi_account_admission_control_v1 AUTHORIZATION " + control,
		"REVOKE ALL ON SCHEMA newapi_account_admission_control_v1 FROM PUBLIC",
		"GRANT USAGE ON SCHEMA newapi_account_admission_control_v1 TO " + runtimeRole,
		`CREATE TABLE newapi_account_admission_control_v1.writer_epoch(singleton boolean PRIMARY KEY CHECK(singleton),phase text NOT NULL,generation bigint NOT NULL,login_oid oid NOT NULL,candidate_sha256 text NOT NULL,retired_login_ids text NOT NULL)`,
		"ALTER TABLE newapi_account_admission_control_v1.writer_epoch OWNER TO " + control,
		"REVOKE EXECUTE ON FUNCTION pg_catalog.pg_control_system() FROM PUBLIC",
		"GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO " + control,
	} {
		require.NoError(t, admin.Exec(statement).Error)
	}
	installer, err := os.ReadFile("../ops/upgrade/billing-account-admission-writer-epoch-install-v1.sql")
	require.NoError(t, err)
	_, body, found := strings.Cut(string(installer), "CREATE FUNCTION newapi_account_admission_control_v1.require_writer_epoch(")
	require.True(t, found)
	body, _, found = strings.Cut(body, "$epochbody$;")
	require.True(t, found)
	require.NoError(t, admin.Exec("CREATE FUNCTION newapi_account_admission_control_v1.require_writer_epoch("+body+"$epochbody$;").Error)
	for _, statement := range []string{
		"ALTER FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) OWNER TO " + control,
		"REVOKE ALL ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) FROM PUBLIC",
		"GRANT EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) TO " + runtimeRole,
	} {
		require.NoError(t, admin.Exec(statement).Error)
	}
	candidate, err := billingAdmissionRunningExecutableDigest()
	require.NoError(t, err)
	cfg := billingAdmissionRuntimeConfig{Version: "ordinary-wallet-v1", Generation: 1,
		CandidateSHA256: hex.EncodeToString(candidate[:]), AllowedUpstreamOrigins: []string{"https://api.openai.com"}}
	require.NoError(t, admin.Raw("SELECT system_identifier::text FROM pg_catalog.pg_control_system()").Scan(&cfg.SystemIdentifier).Error)
	require.NoError(t, admin.Raw("SELECT oid::bigint FROM pg_catalog.pg_database WHERE datname=current_database()").Scan(&cfg.DatabaseOID).Error)
	require.NoError(t, admin.Raw("SELECT oid::bigint FROM pg_catalog.pg_roles WHERE rolname=?", runtimeRole).Scan(&cfg.LoginOID).Error)
	require.NoError(t, admin.Raw("SELECT oid::bigint FROM pg_catalog.pg_roles WHERE rolname=?", control).Scan(&cfg.OwnerOID).Error)
	var retiredOID int64
	require.NoError(t, admin.Raw("SELECT oid::bigint FROM pg_catalog.pg_roles WHERE rolname=?", retired).Scan(&retiredOID).Error)
	cfg.RetiredLoginOIDs = []int64{retiredOID}
	require.NoError(t, admin.Exec(`INSERT INTO newapi_account_admission_control_v1.writer_epoch
 VALUES(true,'qualified',1,?,?,?)`, cfg.LoginOID, cfg.CandidateSHA256, fmt.Sprintf("[%d]", retiredOID)).Error)
	return cfg
}

type preparedAdmissionStatement struct {
	name, query     string
	fromSQL         bool
	generic, custom int64
}

func readPreparedAdmissionStatements(t *testing.T, tx *gorm.DB) (int, []preparedAdmissionStatement) {
	t.Helper()
	native, err := billingAccountAdmissionNativeTx(tx)
	require.NoError(t, err)
	var pid int
	require.NoError(t, native.QueryRowContext(tx.Statement.Context, "SELECT pg_catalog.pg_backend_pid()").Scan(&pid))
	require.Positive(t, pid)
	rows, err := native.QueryContext(tx.Statement.Context, `SELECT name,statement,from_sql,generic_plans,custom_plans
 FROM pg_catalog.pg_prepared_statements ORDER BY name`)
	require.NoError(t, err)
	defer rows.Close()
	var result []preparedAdmissionStatement
	for rows.Next() {
		var row preparedAdmissionStatement
		require.NoError(t, rows.Scan(&row.name, &row.query, &row.fromSQL, &row.generic, &row.custom))
		result = append(result, row)
	}
	require.NoError(t, rows.Err())
	return pid, result
}

func preparedAdmissionStatementFor(t *testing.T, statements []preparedAdmissionStatement, query string) preparedAdmissionStatement {
	t.Helper()
	for _, statement := range statements {
		if statement.query == query {
			return statement
		}
	}
	t.Fatalf("fixed SQL was not prepared in the observed physical session")
	return preparedAdmissionStatement{}
}

func TestBillingAdmissionPreparedFreshnessPostgres(t *testing.T) {
	admin, original, role := selectedWalletGatePGFixture(t)
	t.Setenv(billingAdmissionQueryModeEnvironment, billingAdmissionCachedQueryModeName)
	t.Setenv("TEST_PREPARED_MODE_DSN", preparedAdmissionTestDSN(t, original, "512"))
	db, kind, err := chooseDB("TEST_PREPARED_MODE_DSN", false)
	require.NoError(t, err)
	require.Equal(t, common.DatabaseTypePostgreSQL, kind)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	DB = db
	t.Cleanup(func() { DB = original })
	cfg := installPreparedAdmissionTestEpoch(t, admin, role)
	encoded, err := common.Marshal(cfg)
	require.NoError(t, err)
	expectedEpoch, _, err := parseBillingAdmissionRuntimeConfig(string(encoded))
	require.NoError(t, err)
	user := User{Username: "prepared-plan-owner", AffCode: "prepared-plan-owner", Quota: 1000, QuotaPaid: 1000, Status: common.UserStatusEnabled}
	require.NoError(t, admin.Create(&user).Error)
	key := Token{UserId: user.Id, Key: "synthetic-prepared-owner-key", RemainQuota: 1000, Status: common.TokenStatusEnabled, ExpiredTime: -1}
	require.NoError(t, admin.Create(&key).Error)
	policy := BillingAccountAdmissionPolicy{UserID: user.Id, Enabled: true, MaxPending: 2, MaxReservedQuota: 200, Revision: 3}
	require.NoError(t, admin.Exec("INSERT INTO public.billing_account_admission_policies VALUES(?,true,2,200,3)", user.Id).Error)
	owner, attempt, err := selectedWalletGateReserve(t.Context(), BillingFinalization{RequestID: "prepared-owner-计费", UserID: user.Id,
		Source: "wallet", TokenID: key.Id, TokenFingerprint: BillingTokenFingerprint(key.Key)}, policy, 100, nil)
	require.NoError(t, err)
	require.True(t, attempt.Applied)

	observe := func(t *testing.T, tx *gorm.DB) error {
		t.Helper()
		if err := lockBillingAdmissionWriterEpochTx(tx, db, pool, expectedEpoch); err != nil {
			return err
		}
		var current User
		if err := lockForUpdate(tx).First(&current, user.Id).Error; err != nil {
			return err
		}
		row, err := readBillingAccountAdmissionQualifiedPolicyTx(tx, user.Id)
		if err != nil {
			return err
		}
		got, valid := row.validatedPolicy()
		require.True(t, valid)
		require.Equal(t, policy, got)
		if err := checkBillingAccountAdmissionQualifiedOutstandingTx(tx, owner, policy); err != nil {
			return err
		}
		empty, err := measuredWalletRefundEmptyBonusTx(tx, &current)
		if err != nil {
			return err
		}
		require.True(t, empty)
		return nil
	}
	var initialPID int
	require.NoError(t, db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		if err := observe(t, tx); err != nil {
			return err
		}
		var statements []preparedAdmissionStatement
		initialPID, statements = readPreparedAdmissionStatements(t, tx)
		require.Empty(t, statements, "before immutable runtime activation every financial query remains simple")
		return nil
	}))
	require.NoError(t, ConfigureBillingAccountAdmissionRuntime(string(encoded)))
	t.Cleanup(func() { billingAdmissionRuntimeState.Store(nil) })
	require.Equal(t, billingAdmissionCachedQueries, billingAdmissionRuntimeState.Load().queryMode)
	warm := func(t *testing.T) (int, []preparedAdmissionStatement) {
		t.Helper()
		var pid int
		var statements []preparedAdmissionStatement
		for range 6 {
			require.NoError(t, db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
				if err := observe(t, tx); err != nil {
					return err
				}
				pid, statements = readPreparedAdmissionStatements(t, tx)
				return nil
			}))
		}
		for _, query := range []string{billingAccountAdmissionQualifiedOutstandingSQL, billingAccountAdmissionQualifiedPolicySQL,
			ordinaryBillingAdmissionSessionSQL, measuredWalletRefundEmptyBonusSQL,
			billingAdmissionWriterEpochCatalogSQL, billingAdmissionWriterEpochCallSQL} {
			found := false
			for _, statement := range statements {
				if statement.query == query {
					found = true
					require.False(t, statement.fromSQL)
					require.GreaterOrEqual(t, statement.generic+statement.custom, int64(6))
					if query == ordinaryBillingAdmissionSessionSQL {
						require.GreaterOrEqual(t, statement.generic, int64(6), "zero-argument QueryRow must actually prepare and execute")
					}
					t.Logf("prepared backend_pid=%d name=%s from_sql=%v generic=%d custom=%d", pid, statement.name, statement.fromSQL, statement.generic, statement.custom)
				}
			}
			require.True(t, found, "every selected SQL must be observed in the physical session")
		}
		return pid, statements
	}
	pid, _ := warm(t)
	require.Equal(t, initialPID, pid)

	for _, tc := range []struct {
		name   string
		before string
		after  string
	}{
		{"policy_revision", "UPDATE public.billing_account_admission_policies SET revision=4", "UPDATE public.billing_account_admission_policies SET revision=3"},
		{"policy_disabled", "UPDATE public.billing_account_admission_policies SET enabled=false", "UPDATE public.billing_account_admission_policies SET enabled=true"},
		{"permission_granted", "GRANT UPDATE ON public.billing_account_admission_policies TO " + role, "REVOKE UPDATE ON public.billing_account_admission_policies FROM " + role},
		{"permission_revoked", "REVOKE SELECT ON public.billing_account_admission_policies FROM " + role, "GRANT SELECT ON public.billing_account_admission_policies TO " + role},
		{"policy_rls", "ALTER TABLE public.billing_account_admission_policies ENABLE ROW LEVEL SECURITY", "ALTER TABLE public.billing_account_admission_policies DISABLE ROW LEVEL SECURITY"},
		{"owner_rls", "ALTER TABLE public.billing_finalizations ENABLE ROW LEVEL SECURITY", "ALTER TABLE public.billing_finalizations DISABLE ROW LEVEL SECURITY"},
		{"policy_ddl", "ALTER TABLE public.billing_account_admission_policies ADD COLUMN unexpected bigint", "ALTER TABLE public.billing_account_admission_policies DROP COLUMN unexpected"},
		{"owner_settled", "UPDATE public.billing_finalizations SET state='settled'", "UPDATE public.billing_finalizations SET state='held_v2'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			beforePID, _ := warm(t)
			require.NoError(t, admin.Exec(tc.before).Error)
			t.Cleanup(func() { require.NoError(t, admin.Exec(tc.after).Error) })
			err := db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
				currentPID, _ := readPreparedAdmissionStatements(t, tx)
				require.Equal(t, beforePID, currentPID, "the same already prepared physical session must observe the change")
				if err := lockForUpdate(tx).Select("id").First(&User{}, user.Id).Error; err != nil {
					return err
				}
				return checkBillingAccountAdmissionQualifiedOutstandingTx(tx, owner, policy)
			})
			require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
			require.NotErrorIs(t, err, ErrBillingAccountAdmissionLimit)
		})
	}
	t.Run("new_open_owner_is_not_a_cached_count", func(t *testing.T) {
		warm(t)
		peer := owner
		peer.RequestID, peer.PreConsumed, peer.SourceHeld, peer.TokenHeld, peer.Paid = "prepared-new-peer", 101, 101, 101, 101
		require.NoError(t, admin.Create(&peer).Error)
		t.Cleanup(func() {
			require.NoError(t, admin.Exec("DELETE FROM public.billing_finalizations WHERE request_id=?", peer.RequestID).Error)
		})
		err := db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
			if err := lockForUpdate(tx).Select("id").First(&User{}, user.Id).Error; err != nil {
				return err
			}
			return checkBillingAccountAdmissionQualifiedOutstandingTx(tx, owner, policy)
		})
		require.ErrorIs(t, err, ErrBillingAccountAdmissionLimit)
	})
	t.Run("temporary_shadow_after_prepare", func(t *testing.T) {
		warm(t)
		var database string
		require.NoError(t, admin.Raw("SELECT current_database()").Scan(&database).Error)
		require.NoError(t, admin.Exec("GRANT TEMPORARY ON DATABASE "+database+" TO "+role).Error)
		t.Cleanup(func() {
			// A session's temporary namespace can survive rollback even after
			// its table is gone. Retire that deliberately contaminated session.
			pool.SetMaxIdleConns(0)
			pool.SetMaxIdleConns(1)
			require.NoError(t, admin.Exec("REVOKE TEMPORARY ON DATABASE "+database+" FROM "+role).Error)
		})
		err := db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("CREATE TEMP TABLE users(id bigint)").Error; err != nil {
				return err
			}
			return qualifyOrdinaryBillingAdmissionWriterTx(tx, db, pool)
		})
		require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
	})
	t.Run("new_physical_connection_stays_simple_by_default", func(t *testing.T) {
		previousPID, _ := warm(t)
		pool.SetMaxIdleConns(0)
		pool.SetMaxIdleConns(1)
		connection, err := pool.Conn(t.Context())
		require.NoError(t, err)
		require.NoError(t, connection.Raw(func(raw any) error {
			native, ok := raw.(*stdlib.Conn)
			require.True(t, ok)
			configuration := native.Conn().Config()
			require.Equal(t, pgx.QueryExecModeSimpleProtocol, configuration.DefaultQueryExecMode)
			require.Equal(t, 512, configuration.StatementCacheCapacity)
			return nil
		}))
		require.NoError(t, connection.Close())
		require.NoError(t, db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
			newPID, statements := readPreparedAdmissionStatements(t, tx)
			require.NotEqual(t, previousPID, newPID)
			require.Empty(t, statements, "a new connection starts cold, with no global prepared mode")
			return nil
		}))
		newPID, _ := warm(t)
		require.NotEqual(t, previousPID, newPID)
	})
	t.Run("prepared_epoch_execute_revocation_is_fresh", func(t *testing.T) {
		beforePID, beforeStatements := warm(t)
		beforeCall := preparedAdmissionStatementFor(t, beforeStatements, billingAdmissionWriterEpochCallSQL)
		require.NoError(t, admin.Exec("REVOKE EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) FROM "+role).Error)
		t.Cleanup(func() {
			require.NoError(t, admin.Exec("GRANT EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) TO "+role).Error)
		})
		err := db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
			pid, _ := readPreparedAdmissionStatements(t, tx)
			require.Equal(t, beforePID, pid)
			return billingAdmissionRuntimeState.Load().lock(tx)
		})
		require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
		// PostgreSQL must also enforce EXECUTE when invoking the already
		// prepared SECURITY DEFINER call directly with its original bindings.
		err = db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
			pid, statements := readPreparedAdmissionStatements(t, tx)
			require.Equal(t, beforePID, pid)
			require.Equal(t, beforeCall.name, preparedAdmissionStatementFor(t, statements, billingAdmissionWriterEpochCallSQL).name)
			native, err := billingAccountAdmissionNativeTx(tx)
			if err != nil {
				return err
			}
			roster, valid := expectedEpoch.canonicalRoster()
			require.True(t, valid)
			args, err := billingAdmissionQueryArguments(tx, native, billingAdmissionWriterEpochCallSQL,
				expectedEpoch.generation, hex.EncodeToString(expectedEpoch.candidate[:]), roster)
			if err != nil {
				return err
			}
			var systemID string
			var databaseOID, loginOID, generation int64
			return native.QueryRowContext(t.Context(), billingAdmissionWriterEpochCallSQL, args...).Scan(&systemID, &databaseOID, &loginOID, &generation)
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "permission denied")
	})
	t.Run("epoch_change_refuses_new_authority_but_preserves_measured_debt", func(t *testing.T) {
		beforePID, beforeStatements := warm(t)
		beforeOutstanding := preparedAdmissionStatementFor(t, beforeStatements, billingAccountAdmissionQualifiedOutstandingSQL)
		recovery := BillingSettlementRecovery{Version: 1, AccountOrder: []string{string(AccountPaid)}}
		require.NoError(t, RequestRecoverableBillingSettlement(t.Context(), owner, 70, recovery))
		require.NoError(t, admin.Exec("UPDATE newapi_account_admission_control_v1.writer_epoch SET generation=2 WHERE singleton").Error)
		err := db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error { return billingAdmissionRuntimeState.Load().lock(tx) })
		require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
		require.NoError(t, admin.Exec("REVOKE EXECUTE ON FUNCTION newapi_account_admission_control_v1.require_writer_epoch(bigint,text,text) FROM "+role).Error)
		result, err := SettleMeasuredWalletRefund(t.Context(), owner, 70, recovery)
		require.NoError(t, err)
		require.True(t, result.Applied)
		var after User
		var originalKey Token
		var stored BillingFinalization
		require.NoError(t, admin.First(&after, user.Id).Error)
		require.NoError(t, admin.First(&originalKey, key.Id).Error)
		require.NoError(t, admin.First(&stored, "request_id=?", owner.RequestID).Error)
		assert.Equal(t, 930, after.Quota)
		assert.Equal(t, 930, originalKey.RemainQuota)
		assert.Equal(t, 70, after.UsedQuota)
		assert.Equal(t, 1, after.RequestCount)
		assert.Equal(t, BillingSettled, stored.State)
		var events int64
		require.NoError(t, admin.Model(&BillingProjectionEvent{}).Where("request_id=?", owner.RequestID).Count(&events).Error)
		assert.EqualValues(t, 1, events)
		users, _, _ := selectedWalletGateCounts(&selectedWalletTransactions, owner.UserID)
		assert.Zero(t, users)
		require.NoError(t, db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
			pid, statements := readPreparedAdmissionStatements(t, tx)
			require.Equal(t, beforePID, pid)
			require.Equal(t, beforeOutstanding.name, preparedAdmissionStatementFor(t, statements, billingAccountAdmissionQualifiedOutstandingSQL).name)
			if err := lockForUpdate(tx).Select("id").First(&User{}, user.Id).Error; err != nil {
				return err
			}
			native, err := billingAccountAdmissionNativeTx(tx)
			if err != nil {
				return err
			}
			args, err := billingAdmissionQueryArguments(tx, native, billingAccountAdmissionQualifiedOutstandingSQL,
				billingAccountAdmissionOutstandingArguments(owner, policy)...)
			if err != nil {
				return err
			}
			var totals billingAccountAdmissionOutstandingTotals
			row, err := scanBillingAccountAdmissionPolicyRow(t.Context(), native.QueryRowContext(t.Context(), billingAccountAdmissionQualifiedOutstandingSQL, args...), user.Id, totals.scanTargets()...)
			if err != nil {
				return err
			}
			observed, valid := row.validatedPolicy()
			require.True(t, valid)
			require.Equal(t, policy, observed)
			require.Equal(t, billingAccountAdmissionOutstandingTotals{}, totals, "natural committed settlement leaves no open owner or held amount in the same cached plan")
			pid, statements = readPreparedAdmissionStatements(t, tx)
			afterOutstanding := preparedAdmissionStatementFor(t, statements, billingAccountAdmissionQualifiedOutstandingSQL)
			require.Equal(t, beforeOutstanding.name, afterOutstanding.name)
			require.Equal(t, beforeOutstanding.generic+beforeOutstanding.custom+1, afterOutstanding.generic+afterOutstanding.custom)
			t.Logf("natural_settlement_cached_readback backend_pid=%d statement=%s count=0 current=0 held=0 calls_before=%d calls_after=%d", pid, afterOutstanding.name,
				beforeOutstanding.generic+beforeOutstanding.custom, afterOutstanding.generic+afterOutstanding.custom)
			return nil
		}))
	})
}
