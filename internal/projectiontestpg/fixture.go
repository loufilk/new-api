// Package projectiontestpg is opt-in test support only. It has no application
// caller, environment fallback, listener or connection side effect at import.
// It shares the explicit URL/parsed-config and same-transaction pre-DDL pattern
// used by e2e/billingrecovery/exact_hold_setup_guard_test.go.
package projectiontestpg

import (
	"database/sql"
	"errors"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"
)

const OptInEnv = "TEST_PROJECTION_PG_QA"
const OptInValue = "isolated-pg18.6"

var fixtureName = regexp.MustCompile(`^newapi_projection_fixture_[a-z0-9_]{1,24}$`)
var ErrRefused = errors.New("projection fixture requires explicitly authorized isolated PG18.6 with exact loopback endpoint, dedicated role/database and no inherited overrides")

// Config never opens a connection or changes the process environment. It reads
// and validates the actual environment before parsing to disallow service files. Query allowlisting precedes pgx parsing; checked config, NOT the
// raw DSN, must be passed to stdlib.OpenDB. Errors never include the DSN.
func Config(raw string) (*pgx.ConnConfig, error) {
	approved := false
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		if key == OptInEnv {
			approved = value == OptInValue
		}
		if value != "" && (strings.HasPrefix(key, "PG") || key == "SQL_DSN" || key == "LOG_SQL_DSN" || key == "REDIS_CONN_STRING" || key == "TEST_MODEL_MYSQL_DSN" || key == "TEST_LANE_OUTER_COMMIT") {
			return nil, ErrRefused
		}
	}
	if !approved {
		return nil, ErrRefused
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.User == nil || u.RawQuery != "sslmode=disable" || u.Fragment != "" || u.Opaque != "" || u.RawPath != "" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") {
		return nil, ErrRefused
	}
	database, user := strings.TrimPrefix(u.Path, "/"), u.User.Username()
	password, hasPassword := u.User.Password()
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 || !hasPassword || password == "" || len(password) > 128 || !fixtureName.MatchString(database) || !fixtureName.MatchString(user) || u.Path != "/"+database {
		return nil, ErrRefused
	}
	cfg, err := pgx.ParseConfig(raw)
	if err != nil || cfg == nil || cfg.Host != u.Hostname() || uint64(cfg.Port) != port || cfg.Database != database || cfg.User != user || cfg.Password != password || cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 || len(cfg.RuntimeParams) != 0 {
		return nil, ErrRefused
	}
	cfg.RuntimeParams = map[string]string{"application_name": "newapi_projection_fixture", "search_path": "public", "statement_timeout": "5000", "lock_timeout": "1000"}
	cfg.ConnectTimeout = 3 * time.Second
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	return cfg, nil
}

// PreDDL must run inside the SAME pinned native PostgreSQL transaction as the
// fixture CREATE/AutoMigrate. It grants nothing. Existing privileges needed for
// the separate minimum-role fixture must be separately approved in this owned
// disposable cluster; this function is not permission to elevate a role.
func PreDDL(tx *gorm.DB, cfg *pgx.ConnConfig, requireEmpty bool) error {
	if tx == nil || tx.Statement == nil || cfg == nil || tx.Dialector == nil || tx.Dialector.Name() != "postgres" || tx.DryRun {
		return ErrRefused
	}
	if _, ok := tx.Statement.ConnPool.(*sql.Tx); !ok {
		return ErrRefused
	}
	var allowed bool
	err := tx.Raw(`SELECT current_database()=? AND current_user=? AND session_user=current_user
 AND inet_server_addr()=?::inet AND inet_server_port()=?
 AND (inet_client_addr()<<='127.0.0.0/8'::inet OR inet_client_addr()='::1'::inet)
 AND d.datdba=r.oid AND NOT pg_is_in_recovery() AND current_setting('server_version_num')='180006'
 AND current_setting('fsync')='on' AND current_setting('full_page_writes')='on' AND current_setting('synchronous_commit')='on'
 AND (NOT ? OR NOT EXISTS(SELECT 1 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname !~ '^pg_' AND n.nspname<>'information_schema'))
 FROM pg_catalog.pg_database d JOIN pg_catalog.pg_roles r ON r.rolname=current_user WHERE d.datname=current_database()`, cfg.Database, cfg.User, cfg.Host, int(cfg.Port), requireEmpty).Scan(&allowed).Error
	if err != nil || !allowed {
		return ErrRefused
	}
	return nil
}
