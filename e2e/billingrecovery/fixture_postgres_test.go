package billingrecovery

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var recoveryCandidateFixtureName = regexp.MustCompile(`^newapi_recovery_fixture_[a-z0-9_]{1,24}$`)

// The dedicated test accepts only an explicit loopback endpoint and owned
// fixture credentials. Compare the resolved pgx config before opening it.
func recoveryCandidateFixtureConfig(dsn string) (*pgx.ConnConfig, error) {
	refused := errors.New("billing recovery fixture requires an explicit disposable loopback PostgreSQL URL, dedicated role and database, and sslmode=disable")
	if os.Getenv("PGSERVICE") != "" || os.Getenv("PGSERVICEFILE") != "" {
		return nil, refused
	}
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.User == nil || u.RawQuery != "sslmode=disable" ||
		u.Fragment != "" || u.Opaque != "" || u.RawPath != "" || !net.ParseIP(u.Hostname()).IsLoopback() {
		return nil, refused
	}
	user, name := u.User.Username(), strings.TrimPrefix(u.Path, "/")
	password, passwordSet := u.User.Password()
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 || !passwordSet || password == "" || !recoveryCandidateFixtureName.MatchString(name) || !recoveryCandidateFixtureName.MatchString(user) {
		return nil, refused
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Host != u.Hostname() || uint64(cfg.Port) != port || cfg.Database != name || cfg.User != user || cfg.Password != password || cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 {
		return nil, refused
	}
	cfg.RuntimeParams = map[string]string{
		"application_name":  "newapi_billing_recovery_fixture",
		"search_path":       "pg_temp,pg_catalog",
		"statement_timeout": "3000",
		"lock_timeout":      "250",
	}
	cfg.ValidateConnect = nil // target attributes are checked on the pinned session below
	cfg.ConnectTimeout = 3 * time.Second
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	return cfg, nil
}

func TestBillingRecoveryCandidateRejectsUnsafeFixtureDSN(t *testing.T) {
	t.Setenv("PGSERVICE", "")
	t.Setenv("PGSERVICEFILE", "")
	const safe = "postgresql://newapi_recovery_fixture_user:fixture@127.0.0.1:5432/newapi_recovery_fixture_db?sslmode=disable"
	for _, dsn := range []string{
		"host=127.0.0.1 dbname=newapi_recovery_fixture_db sslmode=disable",
		strings.Replace(safe, "127.0.0.1", "db.example.test", 1),
		strings.Replace(safe, ":5432", "", 1),
		strings.Replace(safe, ":fixture@", "@", 1),
		strings.Replace(safe, "newapi_recovery_fixture_user", "postgres", 1),
		strings.Replace(safe, "newapi_recovery_fixture_db", "existing", 1),
		safe + "&host=db.example.test",
		safe + "&port=7432",
		safe + "&service=existing",
		safe + "&options=-csearch_path%3Dpublic",
	} {
		cfg, err := recoveryCandidateFixtureConfig(dsn)
		require.Error(t, err)
		require.Nil(t, cfg)
	}
	t.Setenv("PGHOST", "db.example.test")
	t.Setenv("PGOPTIONS", "-c search_path=public")
	cfg, err := recoveryCandidateFixtureConfig(safe)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", cfg.Host)
	require.Equal(t, "pg_temp,pg_catalog", cfg.RuntimeParams["search_path"])
	require.NotContains(t, cfg.RuntimeParams, "options")
	require.Empty(t, cfg.Fallbacks)
	t.Setenv("PGSERVICE", "production")
	_, err = recoveryCandidateFixtureConfig(safe)
	require.Error(t, err)
}

// This integration test is independent of model.TestMain. Verify the actual
// target before DDL and never touch persistent tables, schemas or Redis.
func recoveryCandidateFixture(t *testing.T) *gorm.DB {
	t.Helper()
	return recoveryCandidateFixtureWithServerVersion(t, "")
}

// A caller with a narrower version contract must prove that exact version on
// the pinned session before CREATE TEMP or fixture writes. The empty version
// keeps the existing recovery fixture's 18.6/18.7 compatibility policy.
func recoveryCandidateFixtureWithServerVersion(t *testing.T, version string) *gorm.DB {
	t.Helper()
	require.True(t, version == "" || version == "180006" || version == "180007", "unsupported fixture version")
	if os.Getenv("TEST_BILLING_RECOVERY_OPT_IN") != "isolated-temp-pg" {
		t.Skip("requires TEST_BILLING_RECOVERY_OPT_IN=isolated-temp-pg and TEST_BILLING_RECOVERY_POSTGRES_DSN")
	}
	cfg, err := recoveryCandidateFixtureConfig(os.Getenv("TEST_BILLING_RECOVERY_POSTGRES_DSN"))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	pool := stdlib.OpenDB(*cfg)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	conn, err := pool.Conn(ctx)
	if err != nil {
		t.Fatal("billing recovery fixture could not reach its explicit loopback target")
	}
	t.Cleanup(func() { _ = conn.Close() })
	var permitted bool
	var serverIP, clientIP string
	err = conn.QueryRowContext(ctx, `SELECT current_database()=$1 AND current_user=$2 AND session_user=current_user
	 AND pg_get_userbyid(d.datdba)=current_user AND NOT pg_is_in_recovery()
	 AND has_database_privilege(current_user,current_database(),'TEMP')
	 AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
	 AND NOT EXISTS(SELECT 1 FROM pg_auth_members WHERE member=r.oid)
	 AND current_setting('server_version_num') IN ('180006','180007')
	 AND ($3::text='' OR current_setting('server_version_num')=$3::text)
	 AND NOT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
	  WHERE n.nspname !~ '^pg_' AND n.nspname<>'information_schema'),
	 COALESCE(host(inet_server_addr()),''),COALESCE(host(inet_client_addr()),'')
	 FROM pg_database d JOIN pg_roles r ON r.rolname=current_user WHERE d.datname=current_database()`, cfg.Database, cfg.User, version).Scan(&permitted, &serverIP, &clientIP)
	if err != nil || !permitted || !net.ParseIP(serverIP).IsLoopback() || !net.ParseIP(clientIP).IsLoopback() {
		t.Fatal("billing recovery fixture rejected before DDL: use the expected PG version in an empty loopback database owned by its dedicated non-privileged role")
	}
	// Only this session's temporary row shape is required for eligibility and
	// stale-candidate checks. Do not run app migrations or test indexes here.
	_, err = conn.ExecContext(ctx, `CREATE TEMP TABLE billing_finalizations (
	 request_id varchar(64) PRIMARY KEY,user_id bigint NOT NULL,source varchar(16) NOT NULL,
	 token_id bigint NOT NULL,token_fingerprint varchar(64) NOT NULL,source_held bigint NOT NULL,
	 token_held bigint NOT NULL,pre_consumed bigint NOT NULL,paid bigint NOT NULL,bonus bigint NOT NULL,
	 reward bigint NOT NULL,subscription_id bigint NOT NULL,subscription_period bigint NOT NULL,
	 state varchar(24) NOT NULL,actual_quota bigint NOT NULL,settlement_recovery text NOT NULL DEFAULT '',
	 settlement_log_retry_at bigint NOT NULL DEFAULT 0,task_id bigint NOT NULL,task_public_id varchar(191) NOT NULL,
	 attempts bigint NOT NULL,first_error_code varchar(48) NOT NULL DEFAULT '',first_error_class varchar(24) NOT NULL DEFAULT '',
	 last_error_code varchar(48) NOT NULL DEFAULT '',last_error_class varchar(24) NOT NULL DEFAULT '',
	 first_failed_at bigint NOT NULL DEFAULT 0,last_attempt_at bigint NOT NULL DEFAULT 0,next_retry_at bigint NOT NULL DEFAULT 0,
	 escalated_at bigint NOT NULL DEFAULT 0,created_at bigint,updated_at bigint)`)
	require.NoError(t, err)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn, PreferSimpleProtocol: true}), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	previousDB, previousRedis := model.DB, common.RedisEnabled
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	model.DB, common.RedisEnabled = db, false
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	t.Cleanup(func() {
		model.DB, common.RedisEnabled = previousDB, previousRedis
		common.SetDatabaseTypes(previousMain, previousLog)
	})
	return db
}
