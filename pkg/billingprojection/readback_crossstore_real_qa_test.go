//go:build projection_crossstore_readback_qa

package billingprojection_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	projection "github.com/QuantumNous/new-api/pkg/billingprojection"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

type crossStoreProjectionInventory struct {
	SourceSHA                string   `json:"source_sha"`
	SourceTree               string   `json:"source_tree"`
	Phase                    string   `json:"phase_label"`
	SyntheticRun             string   `json:"synthetic_run"`
	RequestIDs               []string `json:"request_ids"`
	ExpectedIdenticalReplays int      `json:"expected_identical_replays"`
	Namespace                string   `json:"namespace"`
	SinkID                   string   `json:"sink_id"`
	ExpectedDestinationHash  string   `json:"expected_destination_hash"`
	PG                       struct {
		Port         int    `json:"port"`
		Database     string `json:"database"`
		Role         string `json:"role"`
		PasswordFile string `json:"password_file"`
	} `json:"pg"`
	CH struct {
		Port         int    `json:"port"`
		Database     string `json:"database"`
		Table        string `json:"table"`
		User         string `json:"user"`
		PasswordFile string `json:"password_file"`
		CAFile       string `json:"ca_file"`
		LeafSHA256   string `json:"leaf_sha256"`
		ServerUUID   string `json:"server_uuid"`
		Version      string `json:"server_version"`
		TableUUID    string `json:"table_uuid"`
		DDLHash      string `json:"create_query_sha256"`
	} `json:"ch"`
}

var (
	crossStoreGitPin   = regexp.MustCompile(`^[a-f0-9]{40}$`)
	crossStoreRun      = regexp.MustCompile(`^[a-z0-9]{8,16}$`)
	crossStoreRole     = regexp.MustCompile(`^newapi_projection_reader_[a-z0-9_]{1,24}$`)
	crossStoreDatabase = regexp.MustCompile(`^newapi_projection_fixture_[a-z0-9_]{1,24}$`)
	crossStoreCHUser   = regexp.MustCompile(`^projection_reader_[a-z0-9_]{1,24}$`)
	crossStoreSidecar  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	crossStoreLeafHex  = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

func readCrossStoreProjectionFile(t *testing.T, root *os.Root, name string, limit int64) []byte {
	t.Helper()
	if !crossStoreSidecar.MatchString(name) {
		t.Fatal("invalid private projection file name")
	}
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() < 1 || info.Size() > limit {
		t.Fatal("private projection file is not a bounded owner-only regular file")
	}
	f, err := root.Open(name)
	if err != nil {
		t.Fatal("private projection file open failed")
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || opened.Mode().Perm()&0077 != 0 {
		_ = f.Close()
		t.Fatal("private projection file identity changed")
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, limit+1))
	closeErr := f.Close()
	if readErr != nil || closeErr != nil || len(raw) < 1 || int64(len(raw)) > limit || int64(len(raw)) != info.Size() {
		t.Fatal("private projection file read incomplete")
	}
	return raw
}

// Reject length/alphabet before decoding into the fixed-size destination.
// encoding/hex.Decode assumes its destination is large enough.
func decodeCrossStoreProjectionLeafPin(text string) ([sha256.Size]byte, bool) {
	var pin [sha256.Size]byte
	if len(text) != hex.EncodedLen(len(pin)) || !crossStoreLeafHex.MatchString(text) {
		return pin, false
	}
	n, err := hex.Decode(pin[:], []byte(text))
	if err != nil || n != len(pin) || pin == ([sha256.Size]byte{}) {
		return [sha256.Size]byte{}, false
	}
	return pin, true
}

func TestCrossStoreLeafPinRejectsNoncanonicalBeforeDecode(t *testing.T) {
	valid := strings.Repeat("ab", sha256.Size)
	pin, ok := decodeCrossStoreProjectionLeafPin(valid)
	if !ok || hex.EncodeToString(pin[:]) != valid {
		t.Fatal("canonical 64-character lowercase leaf pin refused")
	}
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"short", valid[:len(valid)-1]},
		{"long_65", valid + "1"},
		{"long_66", valid + "12"},
		{"long_oversized", strings.Repeat("ab", 4096)},
		{"uppercase", strings.ToUpper(valid)},
		{"nonhex", "g" + valid[1:]},
		{"whitespace", " " + valid[1:]},
		{"all_zero", strings.Repeat("0", hex.EncodedLen(sha256.Size))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pin, ok := decodeCrossStoreProjectionLeafPin(tc.raw)
			if ok || pin != ([sha256.Size]byte{}) {
				t.Fatal("noncanonical CH leaf pin accepted")
			}
		})
	}
}

func TestProjectionCrossStoreSyntheticCaptureOnly(t *testing.T) {
	if os.Getenv("NEWAPI_PROJECTION_CROSSSTORE_APPROVED_ISOLATE") != "capture-only-pg18.6-no-acl-claim" {
		t.Fatal("explicit isolated cross-store capture approval missing; no connections")
	}
	for _, variable := range os.Environ() {
		name, value, _ := strings.Cut(variable, "=")
		if value != "" && (strings.HasPrefix(name, "PG") || name == "DATABASE_URL" || name == "SQL_DSN" || name == "LOG_SQL_DSN" || name == "BILLING_EXPORT_PG_DSN") {
			t.Fatal("inherited PostgreSQL connection setting refused")
		}
	}
	path := os.Getenv("NEWAPI_PROJECTION_CROSSSTORE_INVENTORY")
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		t.Fatal("canonical absolute private inventory path required")
	}
	dir, base := filepath.Dir(path), filepath.Base(path)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		t.Fatal("inventory requires owner-only directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal("private inventory directory cannot be opened")
	}
	defer root.Close()
	var inv crossStoreProjectionInventory
	d := json.NewDecoder(bytes.NewReader(readCrossStoreProjectionFile(t, root, base, 64<<10)))
	d.DisallowUnknownFields()
	if d.Decode(&inv) != nil || d.Decode(new(any)) != io.EOF ||
		!crossStoreGitPin.MatchString(inv.SourceSHA) || !crossStoreGitPin.MatchString(inv.SourceTree) ||
		inv.SourceSHA != os.Getenv("NEWAPI_PROJECTION_CROSSSTORE_SOURCE_SHA") ||
		inv.SourceTree != os.Getenv("NEWAPI_PROJECTION_CROSSSTORE_SOURCE_TREE") {
		t.Fatal("private inventory or pinned source/tree invalid")
	}
	if !crossStoreRun.MatchString(inv.SyntheticRun) || len(inv.RequestIDs) < 1 || len(inv.RequestIDs) > projection.VerifyMaxRequestIDs ||
		inv.ExpectedIdenticalReplays < 0 || inv.ExpectedIdenticalReplays > projection.VerifyMaxCHRows-len(inv.RequestIDs) ||
		(inv.Phase != "normal" && inv.Phase != "before_replay" && inv.Phase != "after_replay") ||
		!crossStoreDatabase.MatchString(inv.PG.Database) || !crossStoreRole.MatchString(inv.PG.Role) ||
		!crossStoreCHUser.MatchString(inv.CH.User) || inv.PG.Port < 1 || inv.PG.Port > 65535 ||
		inv.CH.Port < 1 || inv.CH.Port > 65535 || inv.PG.Port == inv.CH.Port ||
		inv.PG.PasswordFile == inv.CH.PasswordFile || inv.PG.PasswordFile == inv.CH.CAFile ||
		inv.CH.PasswordFile == inv.CH.CAFile || inv.PG.PasswordFile == base || inv.CH.PasswordFile == base || inv.CH.CAFile == base {
		t.Fatal("separate synthetic identities, cohort, and loopback ports required")
	}
	for _, id := range inv.RequestIDs {
		if !strings.HasPrefix(id, "projectionqa-"+inv.SyntheticRun+"-") {
			t.Fatal("request ID is not in approved synthetic run")
		}
	}

	pgPass := readCrossStoreProjectionFile(t, root, inv.PG.PasswordFile, 1024)
	chPass := readCrossStoreProjectionFile(t, root, inv.CH.PasswordFile, 1024)
	if bytes.Equal(pgPass, chPass) || bytes.ContainsAny(pgPass, "\r\n\x00") || bytes.ContainsAny(chPass, "\r\n\x00") {
		t.Fatal("different valid PG and CH passwords required")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(readCrossStoreProjectionFile(t, root, inv.CH.CAFile, 64<<10)) {
		t.Fatal("invalid independently provisioned CH roots")
	}
	pin, ok := decodeCrossStoreProjectionLeafPin(inv.CH.LeafSHA256)
	if !ok {
		t.Fatal("invalid CH leaf pin")
	}

	targetConfig := projection.Config{
		Endpoint:        "https://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(inv.CH.Port)) + "/",
		AllowedHostname: "127.0.0.1", Database: inv.CH.Database, Table: inv.CH.Table,
		Namespace: inv.Namespace, Timeout: 10 * time.Second,
	}
	target, err := projection.CanonicalClickHouseTarget(targetConfig)
	if err != nil || target.DestinationHash() != inv.ExpectedDestinationHash {
		t.Fatal("CH target differs from independently approved binding")
	}
	cohort, err := projection.NewVerifyCohort(projection.VerifyOptions{
		Binding:    projection.VerifyBinding{SinkID: inv.SinkID, Namespace: target.Namespace(), DestinationHash: target.DestinationHash()},
		RequestIDs: inv.RequestIDs,
	})
	if err != nil {
		t.Fatal("synthetic cohort invalid")
	}
	ch, err := projection.NewClickHouseReadback(projection.ClickHouseReadbackOptions{
		Enabled: true, Target: targetConfig, SinkID: inv.SinkID, Username: inv.CH.User, Password: string(chPass),
		Roots: roots, LeafSHA256: pin, ServerUUID: inv.CH.ServerUUID, ServerVersion: inv.CH.Version,
		TableUUID: inv.CH.TableUUID, CreateQuerySHA256: inv.CH.DDLHash,
	})
	if err != nil {
		t.Fatal("CH capture configuration refused before connection")
	}

	// Plaintext is restricted to literal localhost for this synthetic fixture.
	// It deliberately cannot serve as PG TLS qualification.
	dsnURL := url.URL{
		Scheme: "postgres", User: url.UserPassword(inv.PG.Role, string(pgPass)),
		Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(inv.PG.Port)), Path: "/" + inv.PG.Database, RawQuery: "sslmode=disable",
	}
	cfg, err := pgx.ParseConfig(dsnURL.String())
	if err != nil || cfg == nil || cfg.Host != "127.0.0.1" || int(cfg.Port) != inv.PG.Port ||
		cfg.User != inv.PG.Role || cfg.Database != inv.PG.Database || cfg.Password != string(pgPass) ||
		cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 || len(cfg.RuntimeParams) != 0 {
		t.Fatal("materialized isolated PG config differs")
	}
	cfg.ConnectTimeout = 3 * time.Second
	cfg.RuntimeParams = map[string]string{
		"application_name": "newapi_projection_readback_capture_qa", "search_path": "pg_catalog,public",
		"default_transaction_read_only": "on", "statement_timeout": "4000", "lock_timeout": "1000",
	}
	pool := stdlib.OpenDB(*cfg)
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(0)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := pool.Conn(ctx)
	if err != nil {
		t.Fatal("isolated PG reader unavailable")
	}
	defer conn.Close()

	// Actual guard against wrong local database/account. The limited grants
	// checks below do not replace independent full ACL/negative-canary tests.
	var isolated bool
	const checkPG = `SELECT pg_catalog.current_database()=$1 AND current_user=$2 AND session_user=current_user
 AND pg_catalog.inet_server_addr()='127.0.0.1'::inet AND pg_catalog.inet_server_port()=$3
 AND pg_catalog.inet_client_addr()='127.0.0.1'::inet
 AND pg_catalog.current_setting('server_version_num')='180006'
 AND pg_catalog.current_setting('transaction_read_only')='on'
 AND pg_catalog.current_setting('fsync')='on' AND pg_catalog.current_setting('full_page_writes')='on'
 AND pg_catalog.current_setting('synchronous_commit')='on'
 AND NOT pg_catalog.pg_is_in_recovery() AND db.datdba<>r.oid
 AND NOT (r.rolsuper OR r.rolbypassrls OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m WHERE m.member=r.oid)
 AND NOT pg_catalog.has_schema_privilege('public','CREATE')
 AND NOT pg_catalog.has_table_privilege('public.billing_projection_events','INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER,REFERENCES')
 AND NOT pg_catalog.has_any_column_privilege('public.billing_projection_events','INSERT,UPDATE,REFERENCES')
 AND NOT pg_catalog.has_table_privilege('public.billing_projection_sinks','INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER,REFERENCES')
 AND NOT pg_catalog.has_any_column_privilege('public.billing_projection_sinks','INSERT,UPDATE,REFERENCES')
 FROM pg_catalog.pg_database db JOIN pg_catalog.pg_roles r ON r.rolname=current_user
 WHERE db.datname=pg_catalog.current_database()`
	if err := conn.QueryRowContext(ctx, checkPG, inv.PG.Database, inv.PG.Role, inv.PG.Port).Scan(&isolated); err != nil || !isolated {
		t.Fatal("isolated PG identity/preflight refused")
	}
	pg, err := model.NewBillingProjectionPostgresReadback(conn, inv.PG.Database, inv.PG.Role, target)
	if err != nil {
		t.Fatal("committed PG reader configuration refused")
	}
	pgSource, err := pg.ReadCommittedProjectionSample(ctx, cohort)
	closeErr := conn.Close()
	if err != nil || closeErr != nil {
		t.Fatal("committed PG source incomplete; CH not read")
	}
	rawCapture, err := ch.CaptureRawProjectionSample(ctx, cohort)
	if err != nil {
		t.Fatal("independent CH capture incomplete")
	}
	matches, replays, err := projection.MatchProjectionCaptureForCrossStoreQA(cohort, pgSource, rawCapture)
	if err != nil || matches != len(inv.RequestIDs) || replays != inv.ExpectedIdenticalReplays {
		t.Fatal("cross-store capture tuple or replay count differs")
	}
	t.Logf("capture_only=true live_pg_compared=true pg_tls_qualified=false acl_qualified=false recovery_boundary_qualified=false phase_label=%s exact_ids=%d identical_ch_replays=%d", inv.Phase, matches, replays)
}
