package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

var projectionStatusFixtureName = regexp.MustCompile(`^newapi_projection_fixture_[a-z0-9_]{1,24}$`)

// Parse once and compare actual driver routing to the explicit URL. Do not
// allow dynamic host choices, search_path, services, fallback or startup args.
func projectionStatusFixtureConfig(dsn string) (*pgx.ConnConfig, error) {
	refused := errors.New("status fixture requires an explicit owned loopback database and role before any DDL")
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.User == nil || u.RawQuery != "sslmode=disable" ||
		u.Fragment != "" || u.Opaque != "" || u.RawPath != "" || !net.ParseIP(u.Hostname()).IsLoopback() {
		return nil, refused
	}
	user, name := u.User.Username(), strings.TrimPrefix(u.Path, "/")
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 || !projectionStatusFixtureName.MatchString(name) || !projectionStatusFixtureName.MatchString(user) {
		return nil, refused
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Host != u.Hostname() || uint64(cfg.Port) != port || cfg.Database != name || cfg.User != user || cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 {
		return nil, refused
	}
	cfg.RuntimeParams = map[string]string{"application_name": "newapi_projection_status_fixture", "search_path": "pg_temp,pg_catalog", "statement_timeout": "2500", "lock_timeout": "250"}
	cfg.ConnectTimeout = 3 * time.Second
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	return cfg, nil
}

func TestBillingProjectionDeliveryStatusRejectsUnsafeFixtureDSN(t *testing.T) {
	for _, dsn := range []string{
		"host=127.0.0.1 dbname=newapi_projection_fixture_one sslmode=disable",
		"postgresql://newapi_projection_fixture_user@example.invalid:5432/newapi_projection_fixture_one?sslmode=disable",
		"postgresql://newapi_projection_fixture_user@127.0.0.1/newapi_projection_fixture_one?sslmode=disable",
		"postgresql://postgres@127.0.0.1:5432/newapi_projection_fixture_one?sslmode=disable",
		"postgresql://newapi_projection_fixture_user@127.0.0.1:5432/existing?sslmode=disable",
		"postgresql://newapi_projection_fixture_user@127.0.0.1:5432/newapi_projection_fixture_one?sslmode=disable&host=example.invalid",
		"postgresql://newapi_projection_fixture_user@127.0.0.1:5432/newapi_projection_fixture_one?sslmode=disable&options=-csearch_path%3Dpublic",
	} {
		cfg, err := projectionStatusFixtureConfig(dsn)
		require.Error(t, err)
		require.Nil(t, cfg)
	}
	// Normalize configuration only: this synthetic DSN is never opened.
	cfg, err := projectionStatusFixtureConfig("postgresql://newapi_projection_fixture_user@127.0.0.1:5432/newapi_projection_fixture_one?sslmode=disable")
	require.NoError(t, err)
	require.Equal(t, "pg_temp,pg_catalog", cfg.RuntimeParams["search_path"])
	require.Equal(t, "127.0.0.1", cfg.Host)
	require.Empty(t, cfg.Fallbacks)
}

// Independent command package; importing model does NOT execute model.TestMain.
// Verify the actual server first, then write only session-temporary relations
// on that same pinned session. No persistent schema, cleanup DDL, or app target.
func projectionStatusFixture(t *testing.T) *gorm.DB {
	t.Helper()
	if os.Getenv("TEST_ANALYTICAL_STATUS_OPT_IN") != "isolated-temp-pg" {
		t.Skip("requires an explicit disposable PG opt-in")
	}
	cfg, err := projectionStatusFixtureConfig(os.Getenv("TEST_ANALYTICAL_STATUS_POSTGRES_DSN"))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	pool := stdlib.OpenDB(*cfg)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	conn, err := pool.Conn(ctx)
	if err != nil {
		t.Fatal("status fixture could not reach the explicit loopback target")
	}
	t.Cleanup(func() { _ = conn.Close() })
	var allowed bool
	var serverIP string
	err = conn.QueryRowContext(ctx, `SELECT current_database()=$1 AND current_user=$2 AND session_user=current_user
	 AND pg_get_userbyid(d.datdba)=current_user AND NOT pg_is_in_recovery()
	 AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
	 AND NOT EXISTS(SELECT 1 FROM pg_auth_members WHERE member=r.oid)
	 AND current_setting('server_version_num') IN ('180006','180007')
	 AND NOT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
	  WHERE n.nspname !~ '^pg_' AND n.nspname<>'information_schema'), coalesce(host(inet_server_addr()),'')
	 FROM pg_database d JOIN pg_roles r ON r.rolname=current_user WHERE d.datname=current_database()`, cfg.Database, cfg.User).Scan(&allowed, &serverIP)
	if err != nil || !allowed || !net.ParseIP(serverIP).IsLoopback() {
		t.Fatal("status fixture target rejected before any DDL; use an empty disposable PG 18.6/18.7 database and a dedicated non-privileged owner")
	}
	// Shapes needed by the inspector and producer DTOs, intentionally not the
	// app migrator. The configured search_path never includes a persistent
	// application schema; even fixture inserts can target only these temp rows.
	for _, ddl := range []string{
		`CREATE TEMP TABLE billing_projection_events (
		 request_id varchar(64) PRIMARY KEY,user_id bigint NOT NULL,token_id bigint NOT NULL,source varchar(16) NOT NULL,
		 actual_quota bigint NOT NULL,settled_at bigint NOT NULL,version bigint NOT NULL,payload_hash varchar(64) NOT NULL,
		 delivered_at bigint NOT NULL DEFAULT 0,created_at bigint NOT NULL)`,
		`CREATE TEMP TABLE billing_projection_sinks (sink_id varchar(48) PRIMARY KEY,destination_hash varchar(64) NOT NULL)`,
		`CREATE TEMP TABLE billing_projection_deliveries (
		 sink_id varchar(48) NOT NULL,request_id varchar(64) NOT NULL,payload_hash varchar(64) NOT NULL,
		 generation bigint NOT NULL,lease_until bigint NOT NULL,delivered_at bigint NOT NULL DEFAULT 0,PRIMARY KEY(sink_id,request_id))`,
	} {
		_, err := conn.ExecContext(ctx, ddl)
		require.NoError(t, err)
	}
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn, PreferSimpleProtocol: true}), &gorm.Config{
		DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	return db.WithContext(t.Context())
}

// SOURCE ONLY / UNRUN. Uses session-local rows and no ClickHouse sink/worker.
func TestBillingProjectionDeliveryStatusReadOnlySnapshot(t *testing.T) {
	db := projectionStatusFixture(t)
	const sink = "inspect-fixture"
	hash := strings.Repeat("a", 64)
	ctx := t.Context()
	_, err := model.InspectBillingProjectionDelivery(ctx, db, sink, 2)
	require.Error(t, err, "an unbound sink is not a zero-backlog sink")
	require.NoError(t, model.BindBillingProjectionSink(ctx, db, sink, hash))
	empty, err := model.InspectBillingProjectionDelivery(ctx, db, sink, 2)
	require.NoError(t, err)
	require.Zero(t, empty.SourceEvents)
	require.Nil(t, empty.OldestVisibleSourceCreatedAt)
	require.Nil(t, empty.OldestUnacknowledgedCreatedAt)
	require.Nil(t, empty.OldestUnacknowledgedAgeSeconds)

	seed := func(id string, createdAt int64, malformed bool) model.BillingProjectionEvent {
		e := model.BillingProjectionEvent{RequestID: id, UserID: 7, TokenID: 9, Source: "wallet", ActualQuota: 14,
			SettledAt: createdAt, CreatedAt: createdAt, DeliveredAt: 99, Version: 1}
		raw, err := common.Marshal([]any{e.Version, e.RequestID, e.UserID, e.TokenID, e.Source, e.ActualQuota, e.SettledAt})
		require.NoError(t, err)
		sum := sha256.Sum256(raw)
		e.PayloadHash = hex.EncodeToString(sum[:])
		if malformed {
			e.PayloadHash = "malformed"
		}
		require.NoError(t, db.Create(&e).Error)
		return e
	}
	acked := seed("acked", 11, false)
	seed("misshaped", 13, true)
	seed("space not allowed", 15, false) // valid PG hash, invalid exporter wire request ID
	active := seed("active", 17, false)
	expired := seed("expired", 19, false)
	invalid := seed("invalid", 21, false)
	foreign := seed("other-sink", 23, false)
	require.NoError(t, model.BindBillingProjectionSink(ctx, db, "another", hash))
	require.NoError(t, db.Create(&[]model.BillingProjectionDelivery{
		{SinkID: sink, RequestID: acked.RequestID, PayloadHash: acked.PayloadHash, Generation: 1, LeaseUntil: 1, DeliveredAt: 100},
		{SinkID: sink, RequestID: active.RequestID, PayloadHash: active.PayloadHash, Generation: 1, LeaseUntil: 4_000_000_000},
		{SinkID: sink, RequestID: expired.RequestID, PayloadHash: hash, Generation: 2, LeaseUntil: 1},
		{SinkID: sink, RequestID: invalid.RequestID, PayloadHash: invalid.PayloadHash, Generation: 1, LeaseUntil: 1, DeliveredAt: -1},
		{SinkID: "another", RequestID: foreign.RequestID, PayloadHash: foreign.PayloadHash, Generation: 1, LeaseUntil: 1, DeliveredAt: 100},
	}).Error)

	var oldEvents, currentEvents []model.BillingProjectionEvent
	var oldCursors, currentCursors []model.BillingProjectionDelivery
	require.NoError(t, db.Order("request_id").Find(&oldEvents).Error)
	require.NoError(t, db.Order("sink_id,request_id").Find(&oldCursors).Error)
	status, err := model.InspectBillingProjectionDelivery(ctx, db, sink, 2)
	require.NoError(t, err)
	require.EqualValues(t, 7, status.SourceEvents)
	require.EqualValues(t, 3, status.NeverClaimed, "other-sink ACK and PG-local DeliveredAt do not count")
	require.EqualValues(t, 1, status.Acknowledged)
	require.EqualValues(t, 1, status.ActiveLease)
	require.EqualValues(t, 1, status.ExpiredLease)
	require.EqualValues(t, 1, status.InvalidCursorState)
	require.EqualValues(t, 1, status.UnacknowledgedCursorAnomalies)
	require.NotNil(t, status.OldestVisibleSourceCreatedAt)
	require.EqualValues(t, 11, *status.OldestVisibleSourceCreatedAt)
	require.NotNil(t, status.OldestUnacknowledgedCreatedAt)
	require.EqualValues(t, 13, *status.OldestUnacknowledgedCreatedAt)
	require.NotNil(t, status.OldestUnacknowledgedAgeSeconds)
	require.Equal(t, status.ObservedAtUnix-13, *status.OldestUnacknowledgedAgeSeconds)
	require.Equal(t, 2, status.EligibleSampleExamined)
	require.Equal(t, 2, status.EligibleSampleIssues)
	require.Equal(t, 1, status.FirstSampleIssuePosition)
	require.Equal(t, "invalid_source_event", status.FirstSampleIssue)

	status, err = model.InspectBillingProjectionDelivery(ctx, db, sink, 32)
	require.NoError(t, err)
	require.Equal(t, 4, status.EligibleSampleExamined)
	require.Equal(t, 3, status.EligibleSampleIssues, "the wider sample also sees the expired conflicting cursor")
	require.NoError(t, db.Order("request_id").Find(&currentEvents).Error)
	require.NoError(t, db.Order("sink_id,request_id").Find(&currentCursors).Error)
	require.Equal(t, oldEvents, currentEvents)
	require.Equal(t, oldCursors, currentCursors)
}
