//go:build newapi_channel_counter_pilot

package channelcounterpilot

import (
	"context"
	"database/sql"
	"errors"
	"math"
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
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

const channelCounterFixtureDSN = "TEST_CHANNEL_COUNTER_PG186_DSN"

var (
	channelCounterFixtureName     = regexp.MustCompile("^newapi_cc_fixture_[a-z0-9_]{1,24}$")
	channelCounterFixturePassword = regexp.MustCompile("^newapi_cc_fixture_[a-z0-9_]{16,32}$")
)

func openChannelCounterFixture(t *testing.T) *gorm.DB {
	t.Helper()
	if os.Getenv("TEST_CHANNEL_COUNTER_FIXTURE_OPT_IN") != "isolated-temp-pg18.6" {
		t.Skip("requires an explicitly provisioned disposable PostgreSQL 18.6 fixture")
	}
	// This attestation is not inferred from a localhost socket. The
	// restricted fixture role cannot inspect every preload setting.
	if os.Getenv("TEST_CHANNEL_COUNTER_OPERATOR_PREFLIGHT") != "recorded-disposable-cluster-no-preloads" {
		t.Fatal("channel counter fixture requires a recorded external operator preflight")
	}
	for _, env := range os.Environ() {
		key, value, _ := strings.Cut(env, "=")
		if strings.HasPrefix(key, "PG") || (value != "" && key != channelCounterFixtureDSN &&
			(strings.HasSuffix(key, "_DSN") || strings.HasSuffix(key, "DATABASE_URL") ||
				key == "DB_URL" || key == "REDIS_URL" || key == "REDIS_CONN_STRING")) {
			t.Fatal("channel counter fixture refuses inherited PostgreSQL and service connection overrides")
		}
	}
	dsn := os.Getenv(channelCounterFixtureDSN)
	u, err := url.Parse(dsn)
	if err != nil || u == nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") ||
		u.User == nil || u.RawQuery != "sslmode=disable" || u.Fragment != "" || u.Opaque != "" ||
		u.RawPath != "" || !net.ParseIP(u.Hostname()).IsLoopback() {
		t.Fatal("channel counter fixture requires an explicit literal-loopback PostgreSQL URL with sslmode=disable")
	}
	dbName, user := strings.TrimPrefix(u.Path, "/"), u.User.Username()
	password, hasPassword := u.User.Password()
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 || !hasPassword || !channelCounterFixturePassword.MatchString(password) ||
		!channelCounterFixtureName.MatchString(dbName) || !channelCounterFixtureName.MatchString(user) {
		t.Fatal("channel counter fixture requires a dedicated synthetic database, role, password and explicit port")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg == nil || cfg.Host != u.Hostname() || uint64(cfg.Port) != port ||
		cfg.User != user || cfg.Database != dbName || cfg.Password != password ||
		cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 {
		t.Fatal("channel counter fixture rejected resolved target")
	}
	cfg.ConnectTimeout = 3 * time.Second
	cfg.ValidateConnect = nil
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	cfg.RuntimeParams = map[string]string{
		"application_name":  "newapi_channel_counter_fixture",
		"search_path":       "pg_catalog, pg_temp",
		"statement_timeout": "5000",
		"lock_timeout":      "1000",
	}
	pool := stdlib.OpenDB(*cfg)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	conn, err := pool.Conn(ctx)
	require.True(t, err == nil, "unable to connect to fixture")
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn, PreferSimpleProtocol: true}), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               logger.Default.LogMode(logger.Silent),
		NamingStrategy:       schema.NamingStrategy{TablePrefix: "pg_temp.CounterProbe_"},
	})
	require.True(t, err == nil && db != nil && db.Statement != nil && db.Statement.ConnPool == conn,
		"unable to initialize GORM on the pinned connection")
	origMain, origLog := common.MainDatabaseType(), common.LogDatabaseType()
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	t.Cleanup(func() { common.SetDatabaseTypes(origMain, origLog) })
	tx := db.WithContext(ctx).Begin(&sql.TxOptions{Isolation: sql.LevelReadCommitted})
	require.NoError(t, tx.Error)
	t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })
	// Validate the actual backend inside this same transaction, before DDL.
	var allowed bool
	err = tx.Statement.ConnPool.QueryRowContext(ctx, `
SELECT current_database()=$1 AND session_user=$2 AND current_user=$2
 AND inet_server_addr()=$3::inet AND inet_server_port()=$4
 AND (inet_client_addr() <<= '127.0.0.0/8'::inet OR inet_client_addr()='::1'::inet)
 AND d.datdba=r.oid AND r.rolcanlogin AND has_database_privilege(current_user,current_database(),'TEMP')
 AND pg_my_temp_schema()=0 AND NOT pg_is_in_recovery()
 AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members WHERE member=r.oid)
 AND current_setting('server_version_num')='180006'
 AND current_setting('fsync')='on' AND current_setting('full_page_writes')='on'
 AND current_setting('synchronous_commit')='on'
 AND current_setting('local_preload_libraries')=''
 AND NOT EXISTS (
  SELECT 1 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON c.relnamespace=n.oid
  WHERE left(n.nspname,3)<>'pg_' AND n.nspname<>'information_schema'
 )
 FROM pg_catalog.pg_database d JOIN pg_catalog.pg_roles r ON r.rolname=current_user
 WHERE d.datname=current_database()`, cfg.Database, cfg.User, cfg.Host, int(cfg.Port)).Scan(&allowed)
	require.True(t, err == nil && allowed, "fixture preflight failed; no SQL writes attempted")
	require.NoError(t, tx.Exec(`CREATE TEMP TABLE "CounterProbe_users" (
		id bigint PRIMARY KEY, used_quota bigint, request_count bigint, deleted_at timestamptz
	)`).Error)
	require.NoError(t, tx.Exec(`CREATE TEMP TABLE "CounterProbe_channels" (
		id bigint PRIMARY KEY, used_quota bigint
	)`).Error)
	return tx
}

func TestCompactChannelCounterDifferentialPG186(t *testing.T) {
	tx := openChannelCounterFixture(t)
	stop := errors.New("rollback synthetic comparison arm")
	value := func(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: true} }
	for _, tc := range []struct {
		name               string
		channel, delta     int
		before, after      sql.NullInt64
		deleted            bool
		trigger            string
		wantError, wantSQL string
		compactOnlySQL     string
	}{
		{name: "positive", channel: 1, delta: 5, before: value(9), after: value(14)},
		{name: "negative", channel: 1, delta: -5, before: value(9), after: value(4)},
		{name: "max-bound", channel: 1, delta: 1, before: value(math.MaxInt64 - 1), after: value(math.MaxInt64)},
		{name: "min-bound", channel: 1, delta: -1, before: value(math.MinInt64 + 1), after: value(math.MinInt64)},
		{name: "max-overflow", channel: 1, delta: 1, before: value(math.MaxInt64), after: value(math.MaxInt64), wantError: "task channel accounting adjustment would overflow"},
		{name: "min-overflow", channel: 1, delta: -1, before: value(math.MinInt64), after: value(math.MinInt64), wantError: "task channel accounting adjustment would overflow"},
		{name: "SQL-null-positive", channel: 1, delta: 7},
		{name: "SQL-null-negative", channel: 1, delta: -7},
		{name: "deleted-prior", channel: 1, delta: 7, before: value(9), deleted: true},
		{name: "zero-actual-no-channel", channel: 1, delta: 0, before: value(9), after: value(9), trigger: "statement"},
		{name: "invalid-channel-no-op", channel: -1, delta: 7, before: value(9), after: value(9), trigger: "statement"},
		{name: "row-update-suppressed", channel: 1, delta: 1, before: value(9), after: value(9), trigger: "suppress", wantError: "task channel accounting update affected 0 rows"},
		{name: "row-trigger-error", channel: 1, delta: 1, before: value(9), after: value(9), trigger: "row", wantSQL: "P0001"},
		{name: "excluded-statement-trigger-on-missing", channel: 1, delta: 7, before: value(9), deleted: true, trigger: "statement", compactOnlySQL: "P0001"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, compact := range []bool{false, true} {
				// Separate equivalent initial states; never reattempt the old
				// path if the candidate fails in one arm.
				armErr := tx.Transaction(func(arm *gorm.DB) error {
					require.NoError(t, arm.Exec(`INSERT INTO pg_temp."CounterProbe_users" VALUES (1,10,2,NULL)`).Error)
					require.NoError(t, arm.Exec(`INSERT INTO pg_temp."CounterProbe_channels" VALUES (1,?)`, tc.before).Error)
					if tc.deleted {
						require.NoError(t, arm.Exec(`DELETE FROM pg_temp."CounterProbe_channels" WHERE id=1`).Error)
					}
					if tc.trigger != "" {
						level, body := "ROW", "RAISE EXCEPTION 'fixture channel rejection';"
						switch tc.trigger {
						case "statement":
							level = "STATEMENT"
						case "suppress":
							body = "RETURN NULL;"
						}
						require.NoError(t, arm.Exec("CREATE FUNCTION pg_temp.cc_probe() RETURNS trigger LANGUAGE plpgsql AS $body$ BEGIN "+body+" END; $body$").Error)
						require.NoError(t, arm.Exec(`CREATE TRIGGER cc_probe BEFORE UPDATE ON pg_temp."CounterProbe_channels" FOR EACH `+level+" EXECUTE FUNCTION pg_temp.cc_probe()").Error)
					}
					err := arm.Transaction(func(op *gorm.DB) error {
						if !compact {
							return model.ApplyTaskUsageDeltaTx(op, 1, tc.channel, tc.delta, 1)
						}
						if err := model.ApplyTaskUsageDeltaTx(op, 1, 0, tc.delta, 1); err != nil {
							return err
						}
						return model.ApplyCompactChannelCounterFixtureTx(op, tc.channel, tc.delta)
					})
					wantSQL := tc.wantSQL
					if compact && tc.compactOnlySQL != "" {
						wantSQL = tc.compactOnlySQL
					}
					switch {
					case wantSQL != "":
						var pgErr *pgconn.PgError
						require.True(t, errors.As(err, &pgErr))
						require.Equal(t, wantSQL, pgErr.Code)
					case tc.wantError != "":
						require.EqualError(t, err, tc.wantError)
					default:
						require.NoError(t, err)
					}
					wantUsed, wantCount := 10+tc.delta, 3
					if err != nil {
						wantUsed, wantCount = 10, 2
					}
					var used, count int
					require.NoError(t, arm.Raw(`SELECT used_quota,request_count FROM pg_temp."CounterProbe_users" WHERE id=1`).Row().Scan(&used, &count))
					require.Equal(t, wantUsed, used)
					require.Equal(t, wantCount, count)
					var quota sql.NullInt64
					err = arm.Raw(`SELECT used_quota FROM pg_temp."CounterProbe_channels" WHERE id=1`).Row().Scan(&quota)
					if tc.deleted {
						require.ErrorIs(t, err, sql.ErrNoRows)
					} else {
						require.NoError(t, err)
						require.Equal(t, tc.after, quota)
					}
					return stop
				})
				require.ErrorIs(t, armErr, stop)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, model.ApplyCompactChannelCounterFixtureTx(tx.WithContext(ctx), 1, 1), context.Canceled)
}
