//go:build projection_exporter_recovery_qa

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/projectiontestpg"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingprojection"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const projectionFaultExitCode = 86

type projectionExporterRecoveryInventory struct {
	SourceSHA               string `json:"source_sha"`
	SourceTree              string `json:"source_tree"`
	Run                     string `json:"synthetic_run"`
	ExpectedPGEventHash     string `json:"expected_pg_event_hash"`
	ExpectedDestinationHash string `json:"expected_destination_hash"`
	PGPort                  int    `json:"pg_port"`
	PGPasswordFile          string `json:"pg_writer_password_file"`
	CHPort                  int    `json:"ch_port"`
	CHPasswordFile          string `json:"ch_writer_password_file"`
	CHCAFile                string `json:"ch_ca_file"`
	CHLeafSHA256            string `json:"ch_leaf_sha256"`
}

var (
	projectionRecoveryGitPin    = regexp.MustCompile(`^[a-f0-9]{40}$`)
	projectionRecoveryDigest    = regexp.MustCompile(`^[a-f0-9]{64}$`)
	projectionRecoveryRun       = regexp.MustCompile(`^[a-z0-9]{8,16}$`)
	projectionRecoveryFile      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	projectionRecoveryRefusal   = errors.New("projection QA pre-ACK barrier refused")
	projectionRecoveryACKUpdate = regexp.MustCompile(`(?i)^\s*UPDATE\s+(?:public\.)?billing_projection_deliveries(?:\s+(?:AS\s+)?[a-z_][a-z0-9_]*)?\s+SET\s+delivered_at\s*=`)
)

// pgx postgres binds these five scalars on the already configured writer pool.
// Do not infer the stage from any INSERT/HTTP/claimed count. It is specifically
// the existing fenced acknowledgment, immediately before GORM executes it.
const projectionRecoveryACKSQL = "UPDATE billing_projection_deliveries AS d " +
	"SET delivered_at=floor(extract(epoch FROM clock_timestamp()))::bigint " +
	"WHERE d.sink_id=$1 AND d.request_id=$2 AND d.payload_hash=$3 AND d.generation=$4 AND d.delivered_at=0 " +
	"AND d.failure_code='' AND d.retry_after=0 " +
	"AND d.lease_until>floor(extract(epoch FROM clock_timestamp()))::bigint " +
	"AND EXISTS(SELECT 1 FROM billing_projection_sinks s WHERE s.sink_id=d.sink_id AND s.destination_hash=$5)"

func matchesProjectionRecoveryACK(sql string, vars []any, sinkID, requestID, payload, destination string, generation int64) bool {
	return strings.Join(strings.Fields(sql), " ") == projectionRecoveryACKSQL &&
		reflect.DeepEqual(vars, []any{sinkID, requestID, payload, generation, destination})
}

type projectionRecoveryACKBarrier struct {
	sinkID, requestID, payload, destination string
	planned, armed                          bool
	onConfirmedBeforeACK                    func()
}

func (b *projectionRecoveryACKBarrier) beforeExec(tx *gorm.DB) {
	sql := tx.Statement.SQL.String()
	// The runtime also updates this table to defer rejected/unconfirmed
	// inserts. Leave these unrelated writes untouched: they are not ACKs.
	// Only an update that sets delivered_at is an ACK candidate.
	if !projectionRecoveryACKUpdate.MatchString(sql) {
		return
	}
	if tx.Error != nil || !matchesProjectionRecoveryACK(sql, tx.Statement.Vars, b.sinkID, b.requestID, b.payload, b.destination, 1) {
		tx.AddError(projectionRecoveryRefusal)
		return
	}
	if tx.DryRun {
		b.planned = true
		return
	}
	if !b.armed || !b.planned || b.onConfirmedBeforeACK == nil {
		tx.AddError(projectionRecoveryRefusal)
		return
	}
	b.onConfirmedBeforeACK()
}

func readProjectionRecoveryFile(t *testing.T, root *os.Root, name string, limit int64) []byte {
	t.Helper()
	if !projectionRecoveryFile.MatchString(name) {
		t.Fatal("invalid private recovery file name")
	}
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() < 1 || info.Size() > limit {
		t.Fatal("private recovery file is not bounded, owner-only and regular")
	}
	f, err := root.Open(name)
	if err != nil {
		t.Fatal("private recovery file open failed")
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || opened.Mode().Perm()&0077 != 0 {
		_ = f.Close()
		t.Fatal("private recovery file identity changed")
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, limit+1))
	closeErr := f.Close()
	if readErr != nil || closeErr != nil || len(raw) < 1 || int64(len(raw)) > limit || int64(len(raw)) != info.Size() {
		t.Fatal("private recovery file read incomplete")
	}
	return raw
}

func TestProjectionExporterRealFaultBeforeACKAndReplay(t *testing.T) {
	stage := os.Getenv("NEWAPI_PROJECTION_RECOVERY_PHASE")
	if os.Getenv("NEWAPI_PROJECTION_RECOVERY_APPROVED_ISOLATE") != "single-synthetic-event-direct-owned-loopback" ||
		(stage != "fault" && stage != "replay") ||
		(stage == "fault" && os.Getenv("NEWAPI_PROJECTION_RECOVERY_ALLOW_FAULT_EXIT") != "exact-pre-ack-exit-86") ||
		(stage == "replay" && (os.Getenv("NEWAPI_PROJECTION_RECOVERY_ALLOW_FAULT_EXIT") != "" ||
			os.Getenv("NEWAPI_PROJECTION_RECOVERY_BEFORE_REPLAY_WITNESS") != "independent-capture-one-raw-no-duplicates")) {

		t.Fatal("explicit owned-fixture recovery phase approval required; no connections")
	}
	if os.Getenv("BILLING_EXPORT_PG_DSN") != "" || os.Getenv("DATABASE_URL") != "" {
		t.Fatal("inherited production-style database configuration refused")
	}
	path := os.Getenv("NEWAPI_PROJECTION_RECOVERY_INVENTORY")
	if !filepath.IsAbs(path) || path != filepath.Clean(path) {
		t.Fatal("canonical absolute private recovery inventory required")
	}
	dir, base := filepath.Dir(path), filepath.Base(path)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		t.Fatal("owner-only recovery inventory directory required")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal("private recovery inventory directory unavailable")
	}
	defer root.Close()
	var inv projectionExporterRecoveryInventory
	jsonData := json.NewDecoder(bytes.NewReader(readProjectionRecoveryFile(t, root, base, 32<<10)))
	jsonData.DisallowUnknownFields()
	if jsonData.Decode(&inv) != nil || jsonData.Decode(new(any)) != io.EOF ||
		!projectionRecoveryGitPin.MatchString(inv.SourceSHA) || !projectionRecoveryGitPin.MatchString(inv.SourceTree) ||
		inv.SourceSHA != os.Getenv("NEWAPI_PROJECTION_RECOVERY_SOURCE_SHA") || inv.SourceTree != os.Getenv("NEWAPI_PROJECTION_RECOVERY_SOURCE_TREE") ||
		!projectionRecoveryRun.MatchString(inv.Run) || !projectionRecoveryDigest.MatchString(inv.ExpectedPGEventHash) ||
		!projectionRecoveryDigest.MatchString(inv.ExpectedDestinationHash) || inv.PGPort < 1 || inv.PGPort > 65535 ||
		inv.CHPort < 1 || inv.CHPort > 65535 || inv.PGPort == inv.CHPort ||
		inv.PGPasswordFile == inv.CHPasswordFile || inv.PGPasswordFile == inv.CHCAFile || inv.CHPasswordFile == inv.CHCAFile ||
		inv.PGPasswordFile == base || inv.CHPasswordFile == base || inv.CHCAFile == base {
		t.Fatal("private source pin or isolated synthetic inventory invalid")
	}
	pgPassword := readProjectionRecoveryFile(t, root, inv.PGPasswordFile, 128)
	chPassword := readProjectionRecoveryFile(t, root, inv.CHPasswordFile, 1024)
	if bytes.Equal(pgPassword, chPassword) || bytes.ContainsAny(pgPassword, "\r\n\x00") || bytes.ContainsAny(chPassword, "\r\n\x00") {
		t.Fatal("separate valid writer credentials required")
	}
	trust, err := parsePinnedWriterTrust(readProjectionRecoveryFile(t, root, inv.CHCAFile, pinnedWriterMaxCABytes), inv.CHLeafSHA256)
	if err != nil {
		t.Fatal("independently approved CH writer trust invalid")
	}
	namespace, sinkID := "projectionqa_"+inv.Run, "projectionqa-"+inv.Run
	requestID := sinkID + "-001"
	sink, err := billingprojection.New(billingprojection.Config{
		Endpoint:        "https://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(inv.CHPort)) + "/",
		AllowedHostname: "127.0.0.1", Database: "newapi_analytics", Table: "billing_events",
		Namespace: namespace, Username: "projection_writer_" + inv.Run, Password: string(chPassword),
		Timeout: 10 * time.Second, WriterTLS: trust,
	})
	if err != nil || sink.DestinationHash() != inv.ExpectedDestinationHash {
		t.Fatal("pinned CH writer destination refused before connection")
	}
	pgDB, pgRole := "newapi_projection_fixture_"+inv.Run, "newapi_projection_fixture_export_"+inv.Run
	dsn := url.URL{Scheme: "postgres", User: url.UserPassword(pgRole, string(pgPassword)),
		Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(inv.PGPort)), Path: "/" + pgDB, RawQuery: "sslmode=disable"}
	// Share the exact-config test-only loopback gate, but do not use its
	// owner-only DDL path. This is a nonowner exporter writer login.
	cfg, err := projectiontestpg.Config(dsn.String())
	if err != nil {
		t.Fatal("checked PG recovery configuration refused before connection")
	}
	cfg.RuntimeParams["search_path"] = "pg_catalog,public"
	pool := stdlib.OpenDB(*cfg)
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(0)
	ctx, cancel := context.WithTimeout(t.Context(), 190*time.Second)
	defer cancel()
	conn, err := pool.Conn(ctx)
	if err != nil {
		t.Fatal("isolated PG exporter writer unavailable")
	}
	defer conn.Close()
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("isolated exporter test session unavailable")
	}

	// Run the identity check on the same physical connection used for the
	// fixture. It verifies selected guardrails, not the complete effective ACL.
	var isolated bool
	const checkPG = `SELECT pg_catalog.current_database()=$1 AND current_user=$2 AND session_user=current_user
 AND pg_catalog.inet_server_addr()='127.0.0.1'::inet AND pg_catalog.inet_server_port()=$3
 AND pg_catalog.inet_client_addr()='127.0.0.1'::inet AND pg_catalog.current_setting('server_version_num')='180006'
 AND pg_catalog.current_setting('transaction_read_only')='off'
 AND pg_catalog.current_setting('fsync')='on' AND pg_catalog.current_setting('full_page_writes')='on'
 AND pg_catalog.current_setting('synchronous_commit')='on'
 AND NOT pg_catalog.pg_is_in_recovery() AND d.datdba<>r.oid
 AND NOT (r.rolsuper OR r.rolbypassrls OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m WHERE m.member=r.oid)
 AND NOT pg_catalog.has_schema_privilege('public','CREATE')
 AND NOT pg_catalog.has_table_privilege('public.billing_projection_events','INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER,REFERENCES')
 AND NOT pg_catalog.has_any_column_privilege('public.billing_projection_events','INSERT,UPDATE,REFERENCES')
 FROM pg_catalog.pg_database d JOIN pg_catalog.pg_roles r ON r.rolname=current_user
 WHERE d.datname=pg_catalog.current_database()`
	if err := conn.QueryRowContext(ctx, checkPG, pgDB, pgRole, inv.PGPort).Scan(&isolated); err != nil || !isolated {
		t.Fatal("PG recovery identity/durability preflight refused")
	}

	// The independently prepared fixture must contain only the requested
	// original event; freeze the synthetic producer and other exporters first.
	readSource := func() model.BillingProjectionEvent {
		t.Helper()
		var events []model.BillingProjectionEvent
		if db.WithContext(ctx).Limit(2).Find(&events).Error != nil || len(events) != 1 ||
			events[0].RequestID != requestID || events[0].PayloadHash != inv.ExpectedPGEventHash {
			t.Fatal("exact single original synthetic projection event required")
		}
		return events[0]
	}
	readDelivery := func() []model.BillingProjectionDelivery {
		t.Helper()
		var rows []model.BillingProjectionDelivery
		if db.WithContext(ctx).Limit(2).Find(&rows).Error != nil || len(rows) > 1 ||
			(len(rows) == 1 && (rows[0].SinkID != sinkID || rows[0].RequestID != requestID || rows[0].PayloadHash != inv.ExpectedPGEventHash)) {
			t.Fatal("delivery state belongs to different or unexpected fixture")
		}
		return rows
	}
	source := readSource()
	rows := readDelivery()
	if stage == "fault" {
		if len(rows) != 0 {
			t.Fatal("fault must start with no prior synthetic delivery")
		}
		barrier := projectionRecoveryACKBarrier{
			sinkID: sinkID, requestID: requestID, payload: source.PayloadHash, destination: sink.DestinationHash(),
			onConfirmedBeforeACK: func() {
				// The real exporter invokes ACK only after the pinned CH client
				// positively confirmed its INSERT. The ACK is never sent.
				// Direct stdout write survives abrupt exit; no defers run.
				if _, err := fmt.Fprintln(os.Stdout, "projection_fault_stage=confirmed_insert_before_pg_ack generation=1 expected_exit=86"); err != nil {
					os.Exit(87)
				}
				os.Exit(projectionFaultExitCode)
			},
		}
		if err := db.Callback().Raw().Before("gorm:raw").Register("projectionqa:before-real-exporter-ack", barrier.beforeExec); err != nil {
			t.Fatal("exact ACK barrier callback unavailable")
		}
		if _, err := model.AcknowledgeBillingProjectionDelivery(ctx, db.Session(&gorm.Session{DryRun: true}),
			sinkID, sink.DestinationHash(), model.BillingProjectionClaim{Event: source, Generation: 1}); err != nil || !barrier.planned {
			t.Fatal("exact ACK barrier DryRun probe failed before any export")
		}
		barrier.armed = true
		step, stop := context.WithTimeout(ctx, 25*time.Second)
		defer stop()
		_, _ = exportBatch(step, db, sink, sinkID, 1, namespace)
		t.Fatal("exporter returned without the exact pre-ACK process exit; fault not proven")
	}

	if len(rows) != 1 {
		t.Fatal("replay requires the inspected prior delivery")
	}
	interrupted := rows[0]
	if interrupted.Generation != 1 || interrupted.LeaseUntil <= 0 || interrupted.DeliveredAt != 0 ||
		interrupted.FailureCode != "" || interrupted.RetryAfter != 0 || interrupted.FailureCount != 0 {
		t.Fatal("replay requires an otherwise clean original unacknowledged generation")
	}
	// Never lower lease_until. Use only the server clock and unchanged row.
	for {
		var now int64
		if err := conn.QueryRowContext(ctx, "SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now); err != nil {
			t.Fatal("PG lease expiry could not be observed")
		}
		if now >= interrupted.LeaseUntil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("original lease did not expire within isolate budget")
		case <-time.After(time.Second):
		}
	}
	current := readDelivery()
	if len(current) != 1 || current[0] != interrupted || readSource() != source {
		t.Fatal("prior delivery or original event changed before replay")
	}
	step, stop := context.WithTimeout(ctx, 25*time.Second)
	result, err := exportBatch(step, db, sink, sinkID, 1, namespace)
	stop()
	if err != nil || result != (exportResult{Claimed: 1, Acknowledged: 1}) {
		t.Fatal("real exporter replay did not confirm the original event")
	}
	after := readDelivery()
	if len(after) != 1 || after[0].Generation != interrupted.Generation+1 || after[0].DeliveredAt <= 0 ||
		after[0].LeaseUntil <= interrupted.LeaseUntil || after[0].FailureCode != "" || after[0].FailureCount != 0 ||
		after[0].RetryAfter != 0 || readSource() != source {
		t.Fatal("actual replay generation/ACK or immutable source evidence differs")
	}
	step, stop = context.WithTimeout(ctx, 10*time.Second)
	empty, err := exportBatch(step, db, sink, sinkID, 1, namespace)
	stop()
	if err != nil || empty != (exportResult{}) {
		t.Fatal("acknowledged original synthetic event was not drained")
	}
	t.Log("replay_path_complete=true original_ids=1 original_generation=1 recovery_generation=2 pg_ack=true empty_followup=true independent_clickhouse_readback_required=true")
}

func TestProjectionExporterRecoveryACKBarrierDoesNotMatchForeignEvidence(t *testing.T) {
	const sink, id, payload, dest = "fixture", "fixture-id", "fixture-payload", "fixture-destination"
	valid := []any{sink, id, payload, int64(1), dest}
	if !matchesProjectionRecoveryACK(projectionRecoveryACKSQL, valid, sink, id, payload, dest, 1) {
		t.Fatal("exact compiled guard refused")
	}
	for _, v := range [][]any{
		{sink, "other", payload, int64(1), dest},
		{sink, id, payload, int64(2), dest},
		{sink, id, "other", int64(1), dest},
		{sink, id, payload, int64(1), "other"},
	} {
		if matchesProjectionRecoveryACK(projectionRecoveryACKSQL, v, sink, id, payload, dest, 1) {
			t.Fatal("foreign ACK arguments accepted")
		}
	}
	if matchesProjectionRecoveryACK(strings.Replace(projectionRecoveryACKSQL, "AND d.delivered_at=0", "", 1), valid, sink, id, payload, dest, 1) {
		t.Fatal("changed ACK guard accepted")
	}
}

type projectionRecoveryNoConnection struct{}

func (projectionRecoveryNoConnection) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("no connections permitted in ACK barrier source regression")
}
func (projectionRecoveryNoConnection) Driver() driver.Driver { return projectionRecoveryNoConnection{} }
func (projectionRecoveryNoConnection) Open(string) (driver.Conn, error) {
	return nil, errors.New("no connections permitted in ACK barrier source regression")
}

func TestProjectionExporterRecoveryBarrierLeavesRealDeferralAlone(t *testing.T) {
	pool := sql.OpenDB(projectionRecoveryNoConnection{})
	defer pool.Close()
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}),
		&gorm.Config{DisableAutomaticPing: true, DryRun: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("inert projection PostgreSQL dialect unavailable")
	}
	ev := model.BillingProjectionEvent{
		RequestID: "projectionqa-fixture01-001", UserID: 7, TokenID: 9, Source: "wallet",
		ActualQuota: 11, SettledAt: 1764547501, CreatedAt: 1764547501, Version: 1,
	}
	raw, err := common.Marshal([]any{ev.Version, ev.RequestID, ev.UserID, ev.TokenID, ev.Source, ev.ActualQuota, ev.SettledAt})
	if err != nil {
		t.Fatal("synthetic source digest input unavailable")
	}
	sum := sha256.Sum256(raw)
	ev.PayloadHash = hex.EncodeToString(sum[:])
	barrier := projectionRecoveryACKBarrier{
		sinkID: "projectionqa-fixture01", requestID: ev.RequestID, payload: ev.PayloadHash, destination: strings.Repeat("a", 64),
		onConfirmedBeforeACK: func() { t.Fatal("DryRun can never reach the process exit boundary") },
	}
	if err := db.Callback().Raw().Before("gorm:raw").Register("projectionqa:source-regression-ack", barrier.beforeExec); err != nil {
		t.Fatal("inert ACK barrier registration failed")
	}
	var observedSQL string
	var observedVars []any
	if err := db.Callback().Raw().After("gorm:raw").Register("projectionqa:source-regression-observe", func(tx *gorm.DB) {
		observedSQL = strings.Join(strings.Fields(tx.Statement.SQL.String()), " ")
		observedVars = append([]any(nil), tx.Statement.Vars...)
	}); err != nil {
		t.Fatal("inert deferral observation registration failed")
	}
	claim := model.BillingProjectionClaim{Event: ev, Generation: 1}
	for _, failure := range []string{model.ProjectionFailureWireRejected, model.ProjectionFailureInsertUnconfirmed} {
		observedSQL, observedVars = "", nil
		ok, err := model.DeferBillingProjectionDelivery(t.Context(), db, barrier.sinkID, barrier.destination, claim, failure)
		if ok || err != nil || barrier.planned || barrier.armed ||
			!strings.HasPrefix(observedSQL, "UPDATE billing_projection_deliveries AS d SET failure_code=$1,failure_count=") ||
			projectionRecoveryACKUpdate.MatchString(observedSQL) ||
			!reflect.DeepEqual(observedVars, []any{failure, barrier.sinkID, ev.RequestID, ev.PayloadHash, int64(1), barrier.destination}) {
			t.Fatal("actual deferral SQL was blocked, modified, or misclassified")
		}
	}
	foreign := claim
	foreign.Generation = 2
	ok, err := model.AcknowledgeBillingProjectionDelivery(t.Context(), db, barrier.sinkID, barrier.destination, foreign)
	if ok || !errors.Is(err, projectionRecoveryRefusal) || barrier.planned {
		t.Fatal("an unexpected real ACK was not refused")
	}
	ok, err = model.AcknowledgeBillingProjectionDelivery(t.Context(), db, barrier.sinkID, barrier.destination, claim)
	if ok || err != nil || !barrier.planned || !projectionRecoveryACKUpdate.MatchString(observedSQL) {
		t.Fatal("exact real ACK did not arm the DryRun plan")
	}
}
