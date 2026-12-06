//go:build newapi_billing_exact_hold_rehearsal

package billingrecovery

import (
	"context"
	"database/sql"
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
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var exactSetupFixtureName = regexp.MustCompile("^newapi_exacthold_fixture_[a-z0-9_]{1,24}$")

func exactSetupMust(t *testing.T, stage string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("synthetic exact-hold fixture failed at %s; no database error text is emitted", stage)
	}
}

func openExactSetupFixture(t *testing.T) (*sql.Conn, *gorm.DB) {
	t.Helper()
	if os.Getenv("TEST_EXACT_HOLD_FIXTURE_OPT_IN") != "isolated-temp-pg18.6" {
		t.Skip("requires explicit isolated temporary PG18.6 fixture opt-in")
	}
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		if value != "" && (strings.HasPrefix(key, "PG") || key == "SQL_DSN" || key == "LOG_SQL_DSN" ||
			key == "REDIS_CONN_STRING" || key == "TEST_MODEL_POSTGRES_DSN" || key == "TEST_MODEL_MYSQL_DSN") {
			t.Fatal("synthetic exact-hold fixture refuses inherited PostgreSQL and application DSN overrides")
		}
	}
	dsn := os.Getenv("TEST_EXACT_HOLD_POSTGRES_DSN")
	u, err := url.Parse(dsn)
	if err != nil || u == nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") ||
		u.User == nil || u.RawQuery != "sslmode=disable" || u.Fragment != "" || u.Opaque != "" ||
		u.RawPath != "" || !net.ParseIP(u.Hostname()).IsLoopback() {
		t.Fatal("use a dedicated fixture role/database and an explicit loopback PostgreSQL URL")
	}
	dbName, user := strings.TrimPrefix(u.Path, "/"), u.User.Username()
	password, hasPassword := u.User.Password()
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 || !hasPassword || password == "" ||
		!exactSetupFixtureName.MatchString(dbName) || !exactSetupFixtureName.MatchString(user) {
		t.Fatal("synthetic exact-hold fixture rejected database, role or explicit port")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg == nil || cfg.Host != u.Hostname() || uint64(cfg.Port) != port ||
		cfg.User != user || cfg.Database != dbName || cfg.Password != password || cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 {
		t.Fatal("synthetic exact-hold fixture rejected resolved target")
	}
	cfg.RuntimeParams = map[string]string{
		"application_name":  "newapi_exact_hold_setup",
		"search_path":       "pg_temp,pg_catalog",
		"statement_timeout": "3000",
		"lock_timeout":      "300",
	}
	cfg.ConnectTimeout = 3 * time.Second
	cfg.ValidateConnect = nil
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	pool := stdlib.OpenDB(*cfg)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	conn, err := pool.Conn(ctx)
	exactSetupMust(t, "connect literal loopback", err)
	t.Cleanup(func() { _ = conn.Close() })
	exactSetupVerifyEndpoint(t, ctx, conn, cfg)

	for _, statement := range exactSetupTempDDL {
		_, err := conn.ExecContext(ctx, statement)
		exactSetupMust(t, "create session-local temporary table", err)
	}
	var allowed bool
	err = conn.QueryRowContext(ctx, exactSetupTempProof).Scan(&allowed)
	if err != nil || !allowed {
		t.Fatal("synthetic exact-hold fixture refused unverified temporary schema")
	}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn, PreferSimpleProtocol: true}), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               logger.Discard,
	})
	exactSetupMust(t, "wrap verified pinned session", err)
	if db.Statement.ConnPool != conn {
		t.Fatal("fixture did not retain the verified pinned connection")
	}
	previousDB, previousRedis := model.DB, common.RedisEnabled
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	model.DB, common.RedisEnabled = db, false
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	t.Cleanup(func() {
		model.DB, common.RedisEnabled = previousDB, previousRedis
		common.SetDatabaseTypes(previousMain, previousLog)
	})
	return conn, db
}

func exactSetupVerifyEndpoint(t *testing.T, ctx context.Context, conn *sql.Conn, cfg *pgx.ConnConfig) {
	t.Helper()
	var allowed bool
	err := conn.QueryRowContext(ctx, `SELECT current_database()=$1 AND current_user=$2 AND session_user=current_user
 AND inet_server_addr()=$3::inet AND inet_server_port()=$4
 AND (inet_client_addr() <<= '127.0.0.0/8'::inet OR inet_client_addr()='::1'::inet)
 AND current_setting('server_version_num')='180006' AND NOT pg_is_in_recovery()
 AND d.datdba=r.oid AND r.rolcanlogin AND has_database_privilege(current_user,current_database(),'TEMP')
 AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
 AND NOT EXISTS(SELECT 1 FROM pg_catalog.pg_auth_members WHERE member=r.oid)
 AND pg_my_temp_schema()=0
 AND NOT EXISTS(SELECT 1 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
   WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema')
 FROM pg_catalog.pg_database d JOIN pg_catalog.pg_roles r ON r.rolname=current_user WHERE d.datname=current_database()`, cfg.Database, cfg.User, cfg.Host, int(cfg.Port)).Scan(&allowed)
	if err != nil || !allowed {
		t.Fatal("synthetic exact-hold fixture rejected actual endpoint before any DDL")
	}
}

const exactSetupTempProof = `SELECT current_schemas(true) =
 ARRAY[(SELECT nspname FROM pg_catalog.pg_namespace WHERE oid=pg_my_temp_schema()),'pg_catalog'::name]
 AND (SELECT count(*) FROM pg_catalog.pg_class WHERE relnamespace=pg_my_temp_schema() AND relpersistence='t'
 AND relkind='r' AND relname IN ('users','tokens','channels','billing_finalizations','balance_ledger',
 'balance_ledger_operations','billing_projection_events','bonus_source_accounts','bonus_source_lots','bonus_source_states'))=10`
