//go:build writer_fence_qa

package isolatedwriterfence

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Fixture templates, not application migrations.
//
//go:embed setup.sql
var setupSQL string

//go:embed cutover.sql
var cutoverSQL string

var fixtureDB = regexp.MustCompile(`^newapi_writer_fence_[a-f0-9]{16}$`)
var fixtureSystemID = regexp.MustCompile(`^[0-9]{16,20}$`)

type executor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func state(err error) string {
	var e *pgconn.PgError
	if errors.As(err, &e) {
		return e.Code
	}
	if err == nil {
		return "none"
	}
	return "transport_or_context"
}
func exec(t *testing.T, ctx context.Context, c executor, sql string) {
	t.Helper()
	if _, err := c.Exec(ctx, sql); err != nil {
		t.Fatalf("synthetic statement failed: SQLSTATE=%s", state(err))
	}
}
func deny(t *testing.T, ctx context.Context, c executor, sql string, codes ...string) {
	t.Helper()
	_, err := c.Exec(ctx, sql)
	if err == nil {
		t.Fatal("retired writer unexpectedly executed mutation")
	}
	for _, code := range codes {
		if state(err) == code {
			return
		}
	}
	t.Fatalf("unexpected denial: SQLSTATE=%s", state(err))
}

// The guard-specific cases must reach our trigger, not merely fail an ACL check.
func denyGeneration(t *testing.T, ctx context.Context, c executor, sql string) {
	t.Helper()
	_, err := c.Exec(ctx, sql)
	var e *pgconn.PgError
	if !errors.As(err, &e) || e.Code != "42501" || e.Message != "isolated_writer_generation_denied" {
		t.Fatalf("generation guard did not issue expected refusal: SQLSTATE=%s", state(err))
	}
}
func committedGeneration(t *testing.T, ctx context.Context, c *pgx.Conn, sql string) {
	t.Helper()
	var generation int64
	if err := c.QueryRow(ctx, sql).Scan(&generation); err != nil || generation != 2 {
		t.Fatal("transition/replay result not confirmed as expected generation; quarantine")
	}
}
func connect(t *testing.T, ctx context.Context, cfg *pgx.ConnConfig) *pgx.Conn {
	t.Helper()
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("synthetic connection failed: SQLSTATE=%s", state(err))
	}
	t.Cleanup(func() {
		x, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = c.Close(x)
	})
	return c
}
func explicitConfig(t *testing.T) (*pgx.ConnConfig, string) {
	t.Helper()
	if os.Getenv("NEWAPI_WRITER_FENCE_QA") != "1" {
		t.Skip("isolated fence is explicitly opt-in")
	}
	if runtime.GOOS != "linux" || os.Getenv("NEWAPI_WRITER_FENCE_EXCLUSIVE_CLUSTER_ACK") != "disposable-empty-exclusive-cluster" {
		t.Fatal("explicit exclusive disposable Linux cluster required")
	}
	for _, s := range os.Environ() {
		name, _, _ := strings.Cut(s, "=")
		if strings.HasPrefix(name, "PG") {
			t.Fatal("inherited PostgreSQL settings forbidden")
		}
	}
	raw := os.Getenv("NEWAPI_WRITER_FENCE_DSN")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "postgresql" || u.User == nil || u.Fragment != "" || u.Opaque != "" {
		t.Fatal("explicit synthetic URL required")
	}
	pass, ok := u.User.Password()
	host := u.Hostname()
	db := strings.TrimPrefix(u.Path, "/")
	if u.User.Username() != "newapi_writer_fence_bootstrap" || !ok || pass == "" || len(pass) > 128 || (host != "127.0.0.1" && host != "::1") || u.Port() == "" || u.RawPath != "" || !fixtureDB.MatchString(db) || u.Path != "/"+db {
		t.Fatal("explicit synthetic identity/address/database required")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q) != 1 || len(q["sslmode"]) != 1 || q.Get("sslmode") != "disable" {
		t.Fatal("only explicit loopback sslmode=disable accepted")
	}
	id := os.Getenv("NEWAPI_WRITER_FENCE_SYSTEM_ID")
	if !fixtureSystemID.MatchString(id) {
		t.Fatal("independent disposable system identifier required")
	}
	cfg, err := pgx.ParseConfig(raw)
	if err != nil || cfg.Host != host || cfg.Database != db || cfg.User != u.User.Username() || cfg.Password != pass || cfg.Port == 0 || len(cfg.Fallbacks) != 0 || cfg.TLSConfig != nil || len(cfg.RuntimeParams) != 0 {
		t.Fatal("driver config differs from explicit URL")
	}
	cfg.ConnectTimeout = 3 * time.Second
	cfg.RuntimeParams = map[string]string{"application_name": "isolated_writer_fence_qa", "search_path": "pg_catalog"}
	return cfg, id
}
func preDDL(t *testing.T, ctx context.Context, tx pgx.Tx, cfg *pgx.ConnConfig, id string) {
	t.Helper()
	exec(t, ctx, tx, "SET LOCAL search_path=pg_catalog; SET LOCAL statement_timeout='5s'; SET LOCAL lock_timeout='1s'; SET LOCAL idle_in_transaction_session_timeout='8s'")
	var version, prepared, serverPort int
	var observed, db, login, current, server, client, platform string
	var recovery, elevated bool
	err := tx.QueryRow(ctx, `SELECT current_setting('server_version_num')::int,current_setting('max_prepared_transactions')::int,
 (pg_control_system()).system_identifier::text,current_database(),session_user,current_user,pg_catalog.host(pg_catalog.inet_server_addr()),
 pg_catalog.host(pg_catalog.inet_client_addr()),pg_catalog.inet_server_port(),version(),pg_is_in_recovery(),(SELECT rolsuper FROM pg_roles WHERE rolname=session_user)`).Scan(&version, &prepared, &observed, &db, &login, &current, &server, &client, &serverPort, &platform, &recovery, &elevated)
	if err != nil || version != 180006 || prepared != 0 || serverPort != int(cfg.Port) || observed != id || db != cfg.Database || login != cfg.User || current != login || !elevated || recovery || !strings.Contains(strings.ToLower(platform), "linux") || net.ParseIP(server) == nil || !net.ParseIP(server).IsLoopback() || net.ParseIP(client) == nil || !net.ParseIP(client).IsLoopback() {
		t.Fatal("exact isolated PG18.6 cluster/session guard failed")
	}
	var violations int
	err = tx.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM pg_roles WHERE rolname !~ '^pg_' AND rolname NOT IN ('postgres','newapi_writer_fence_bootstrap'))+
 (SELECT count(*) FROM pg_auth_members m JOIN pg_roles granted ON granted.oid=m.roleid JOIN pg_roles member_role ON member_role.oid=m.member WHERE granted.rolname !~ '^pg_' OR member_role.rolname !~ '^pg_')+
 (SELECT count(*) FROM pg_database WHERE NOT datistemplate AND datname NOT IN ('postgres',current_database()))+
 (SELECT count(*) FROM pg_namespace WHERE nspname !~ '^pg_' AND nspname NOT IN ('public','information_schema'))+
 (SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public')+
 (SELECT count(*) FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname='public')+
 (SELECT count(*) FROM pg_default_acl)+(SELECT count(*) FROM pg_event_trigger)+(SELECT count(*) FROM pg_prepared_xacts)+
 (SELECT count(*) FROM pg_settings WHERE name IN ('shared_preload_libraries','session_preload_libraries','local_preload_libraries') AND setting<>'')+
 (SELECT count(*) FROM pg_extension WHERE extname<>'plpgsql')+
 (SELECT count(*) FROM pg_stat_activity WHERE backend_type='client backend' AND pid<>pg_backend_pid())`).Scan(&violations)
	if err != nil || violations != 0 {
		t.Fatal("nonempty or nonexclusive fixture cluster; no DDL permitted")
	}
	var owned bool
	err = tx.QueryRow(ctx, `SELECT datdba=(SELECT oid FROM pg_roles WHERE rolname=session_user) FROM pg_database WHERE datname=current_database()`).Scan(&owned)
	if err != nil || !owned {
		t.Fatal("bootstrap must own dedicated synthetic database")
	}
}
func password(t *testing.T) string {
	t.Helper()
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal("synthetic credential generation failed")
	}
	return hex.EncodeToString(b[:])
}
func rollback(tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = tx.Rollback(ctx)
}

func TestIsolatedWriterFenceSessionGeneration(t *testing.T) {
	cfg, id := explicitConfig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	admin := connect(t, ctx, cfg)
	tx, err := admin.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		t.Fatal("guard transaction unavailable")
	}
	defer rollback(tx)
	// Same pinned session and transaction: nothing before this call creates roles,
	// changes privileges, or installs a fixture object.
	preDDL(t, ctx, tx, cfg, id)
	// Suppress plaintext fixture credentials in server statement/error/sampling
	// logs before creating roles. This guard is for a dedicated cluster only;
	// it cannot cover third-party packet/audit extensions, which are forbidden.
	exec(t, ctx, tx, "SET LOCAL debug_print_parse=off; SET LOCAL debug_print_rewritten=off; SET LOCAL debug_print_plan=off; SET LOCAL log_statement='none'; SET LOCAL log_min_error_statement='panic'; SET LOCAL log_min_duration_statement='-1'; SET LOCAL log_min_duration_sample='-1'; SET LOCAL log_transaction_sample_rate=0; SET LOCAL log_parameter_max_length=0; SET LOCAL log_parameter_max_length_on_error=0")
	oldPass, newPass := password(t), password(t)
	exec(t, ctx, tx, strings.NewReplacer("__OLD_PASSWORD__", "'"+oldPass+"'", "__NEW_PASSWORD__", "'"+newPass+"'").Replace(setupSQL))
	exec(t, ctx, tx, cutoverSQL)
	db := pgx.Identifier{cfg.Database}.Sanitize()
	exec(t, ctx, tx, "REVOKE ALL ON DATABASE "+db+" FROM PUBLIC; GRANT CONNECT ON DATABASE "+db+" TO iwf_old,iwf_new")
	if err = tx.Commit(ctx); err != nil {
		t.Fatalf("installation unknown; quarantine cluster: SQLSTATE=%s", state(err))
	}
	oldCfg, newCfg := cfg.Copy(), cfg.Copy()
	oldCfg.User, oldCfg.Password = "iwf_old", oldPass
	newCfg.User, newCfg.Password = "iwf_new", newPass
	old := connect(t, ctx, oldCfg)
	oldSnapshot := connect(t, ctx, oldCfg)
	next := connect(t, ctx, newCfg)
	denyGeneration(t, ctx, next, "INSERT INTO iwf_data.wallet_entries VALUES(99,1)")
	oldTx, err := old.Begin(ctx)
	if err != nil {
		t.Fatal("old transaction unavailable")
	}
	defer rollback(oldTx)
	exec(t, ctx, oldTx, "INSERT INTO iwf_data.wallet_entries VALUES(1,5)")
	exec(t, ctx, oldTx, "INSERT INTO iwf_data.usage_entries VALUES(1,5)")
	exec(t, ctx, admin, "SET lock_timeout='100ms'; SET statement_timeout='2s'")
	transition := "SELECT iwf_private.advance_gate('cutover-1',1,2,'iwf_new'::regrole::oid)"
	deny(t, ctx, admin, transition, "55P03")
	var generation int64
	if err = admin.QueryRow(ctx, "SELECT generation FROM iwf_private.gate WHERE singleton").Scan(&generation); err != nil || generation != 1 {
		t.Fatal("failed transition changed gate")
	}
	if err = oldTx.Commit(ctx); err != nil {
		t.Fatal("old admitted transaction outcome unknown; quarantine")
	}
	rr, err := oldSnapshot.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal("RR unavailable")
	}
	defer rollback(rr)
	var n int
	if err = rr.QueryRow(ctx, "SELECT count(*) FROM iwf_data.wallet_entries").Scan(&n); err != nil || n != 1 {
		t.Fatal("old RR snapshot unavailable")
	}
	committedGeneration(t, ctx, admin, transition)
	deny(t, ctx, rr, "INSERT INTO iwf_data.wallet_entries VALUES(2,8)", "40001")
	rollback(rr)
	for _, table := range []string{"wallet_entries", "usage_entries"} {
		for _, q := range []string{"INSERT INTO iwf_data." + table + " VALUES(2,8)", "UPDATE iwf_data." + table + " SET amount=9 WHERE id=1", "DELETE FROM iwf_data." + table + " WHERE id=1", "TRUNCATE iwf_data." + table} {
			denyGeneration(t, ctx, old, q)
		}
	}
	exec(t, ctx, old, "SET ROLE iwf_dml")
	denyGeneration(t, ctx, old, "INSERT INTO iwf_data.wallet_entries VALUES(2,8)")
	denyGeneration(t, ctx, old, "SELECT iwf_data.definer_insert(2)")
	exec(t, ctx, old, "RESET ROLE")
	reconnected := connect(t, ctx, oldCfg)
	denyGeneration(t, ctx, reconnected, "INSERT INTO iwf_data.wallet_entries VALUES(2,8)")
	for _, q := range []string{"SET ROLE iwf_owner", "SET SESSION AUTHORIZATION iwf_new", "UPDATE iwf_private.gate SET generation=1", "ALTER TABLE iwf_data.wallet_entries DISABLE TRIGGER iwf_guard", "SET session_replication_role=replica", "UPDATE iwf_private.receipts SET next_generation=1"} {
		deny(t, ctx, old, q, "42501")
	}
	exec(t, ctx, next, "INSERT INTO iwf_data.wallet_entries VALUES(2,8)")
	exec(t, ctx, next, "INSERT INTO iwf_data.usage_entries VALUES(2,8)")
	committedGeneration(t, ctx, admin, transition)
	deny(t, ctx, admin, "SELECT iwf_private.advance_gate('cutover-1',1,2,'iwf_old'::regrole::oid)", "22023")
	deny(t, ctx, admin, "SELECT iwf_private.advance_gate('backwards',2,1,'iwf_old'::regrole::oid)", "22023")
	for _, call := range []string{
		"iwf_private.advance_gate('cutover-1',NULL,2,'iwf_new'::regrole::oid)",
		"iwf_private.advance_gate('cutover-1',1,NULL,'iwf_new'::regrole::oid)",
		"iwf_private.advance_gate('cutover-1',1,2,NULL)",
		"iwf_private.advance_gate(NULL,1,2,'iwf_new'::regrole::oid)",
		"iwf_private.advance_gate('',1,2,'iwf_new'::regrole::oid)",
	} {
		deny(t, ctx, admin, "SELECT "+call, "22023")
	}

	for _, table := range []string{"wallet_entries", "usage_entries"} {
		var total int64
		if err = admin.QueryRow(ctx, "SELECT count(*),sum(amount) FROM iwf_data."+table).Scan(&n, &total); err != nil || n != 2 || total != 13 {
			t.Fatal("synthetic relation changed outside admitted writes")
		}
	}
	if err = admin.QueryRow(ctx, "SELECT count(*) FROM iwf_private.receipts").Scan(&n); err != nil || n != 1 {
		t.Fatal("receipt not unique")
	}
	if err = admin.QueryRow(ctx, "SELECT generation FROM iwf_private.gate WHERE singleton").Scan(&generation); err != nil || generation != 2 {
		t.Fatal("final generation changed")
	}
	// No destructive cleanup, retry, or rollback of the generation. Close only
	// connections; dispose of the separately authorized throwaway cluster later.
}
