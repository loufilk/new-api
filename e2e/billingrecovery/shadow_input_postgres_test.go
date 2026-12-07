//go:build billing_shadow_pg_input

package billingrecovery

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/internal/billingshadow"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errShadowFixtureInput = errors.New("billing shadow requires a complete bounded synthetic PostgreSQL 18.6 temporary fixture")

// Keep the complete modeled shape, including fields deliberately excluded from
// JSON. Match exact Go types and the temporary table's declared PostgreSQL
// types (including varchar typmods), not just types that Scan could coerce.
var shadowFixtureFields = [...]struct {
	goName, column, pgType string
	goType                 reflect.Type
}{
	{"RequestID", "request_id", "character varying(64)", reflect.TypeFor[string]()},
	{"UserID", "user_id", "bigint", reflect.TypeFor[int]()},
	{"Source", "source", "character varying(16)", reflect.TypeFor[string]()},
	{"TokenID", "token_id", "bigint", reflect.TypeFor[int]()},
	{"TokenFingerprint", "token_fingerprint", "character varying(64)", reflect.TypeFor[string]()},
	{"SourceHeld", "source_held", "bigint", reflect.TypeFor[int]()},
	{"TokenHeld", "token_held", "bigint", reflect.TypeFor[int]()},
	{"PreConsumed", "pre_consumed", "bigint", reflect.TypeFor[int]()},
	{"Paid", "paid", "bigint", reflect.TypeFor[int]()},
	{"Bonus", "bonus", "bigint", reflect.TypeFor[int]()},
	{"Reward", "reward", "bigint", reflect.TypeFor[int]()},
	{"SubscriptionID", "subscription_id", "bigint", reflect.TypeFor[int]()},
	{"SubscriptionPeriod", "subscription_period", "bigint", reflect.TypeFor[int64]()},
	{"State", "state", "character varying(24)", reflect.TypeFor[string]()},
	{"ActualQuota", "actual_quota", "bigint", reflect.TypeFor[int]()},
	{"SettlementRecovery", "settlement_recovery", "text", reflect.TypeFor[string]()},
	{"SettlementLogRetryAt", "settlement_log_retry_at", "bigint", reflect.TypeFor[int64]()},
	{"TaskID", "task_id", "bigint", reflect.TypeFor[int64]()},
	{"TaskPublicID", "task_public_id", "character varying(191)", reflect.TypeFor[string]()},
	{"Attempts", "attempts", "bigint", reflect.TypeFor[int]()},
	{"FirstErrorCode", "first_error_code", "character varying(48)", reflect.TypeFor[string]()},
	{"FirstErrorClass", "first_error_class", "character varying(24)", reflect.TypeFor[string]()},
	{"LastErrorCode", "last_error_code", "character varying(48)", reflect.TypeFor[string]()},
	{"LastErrorClass", "last_error_class", "character varying(24)", reflect.TypeFor[string]()},
	{"FirstFailedAt", "first_failed_at", "bigint", reflect.TypeFor[int64]()},
	{"LastAttemptAt", "last_attempt_at", "bigint", reflect.TypeFor[int64]()},
	{"NextRetryAt", "next_retry_at", "bigint", reflect.TypeFor[int64]()},
	{"EscalatedAt", "escalated_at", "bigint", reflect.TypeFor[int64]()},
	{"CreatedAt", "created_at", "bigint", reflect.TypeFor[int64]()},
	{"UpdatedAt", "updated_at", "bigint", reflect.TypeFor[int64]()},
}

// readShadowFixture is test-only and has no runtime caller or durable export.
// The returned snapshot proves input coverage/copy fidelity, not a correct
// debit, archive eligibility, concurrent writers, or lost-COMMIT recovery.
func readShadowFixture(ctx context.Context, conn *sql.Conn, userID int, ids []string) (*billingshadow.Snapshot, error) {
	if ctx == nil || ctx.Err() != nil || userID <= 0 || len(ids) == 0 || len(ids) > billingshadow.MaxSnapshotRows {
		return nil, errShadowFixtureInput
	}
	for i, id := range ids {
		if !strings.HasPrefix(id, "shadow-fixture-") || len(id) > 64 || !utf8.ValidString(id) || strings.ContainsRune(id, '\x00') || (i > 0 && ids[i-1] >= id) {
			return nil, errShadowFixtureInput
		}
	}
	if conn == nil {
		return nil, errShadowFixtureInput
	}
	kind := reflect.TypeFor[model.BillingFinalization]()
	if kind.NumField() != len(shadowFixtureFields) {
		return nil, errShadowFixtureInput
	}
	columns, sizes, declaration := make([]string, 0, kind.NumField()), make([]string, 0, kind.NumField()), make([]string, 0, kind.NumField())
	for i, field := range shadowFixtureFields {
		modelField := kind.Field(i)
		if modelField.Name != field.goName || modelField.Type != field.goType {
			return nil, errShadowFixtureInput
		}
		columns = append(columns, field.column)
		declaration = append(declaration, field.column+":"+field.pgType)
		switch field.goType.Kind() {
		case reflect.String:
			sizes = append(sizes, "octet_length("+field.column+")::bigint")
		case reflect.Int, reflect.Int64:
			sizes = append(sizes, "CASE WHEN "+field.column+" IS NULL THEN NULL ELSE 8::bigint END")
		default:
			return nil, errShadowFixtureInput
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, errShadowFixtureInput
	}
	defer tx.Rollback()
	var permitted bool
	var serverIP, clientIP string
	err = tx.QueryRowContext(ctx, `SELECT current_setting('server_version_num')='180006'
  AND current_setting('transaction_read_only')='on'
  AND current_setting('transaction_isolation')='repeatable read'
  AND current_database() ~ '^newapi_recovery_fixture_[a-z0-9_]{1,24}$'
  AND current_user ~ '^newapi_recovery_fixture_[a-z0-9_]{1,24}$'
  AND session_user=current_user AND pg_get_userbyid(d.datdba)=current_user
  AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
  AND NOT EXISTS(SELECT 1 FROM pg_auth_members WHERE member=r.oid)
  AND NOT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
   WHERE n.nspname !~ '^pg_' AND n.nspname<>'information_schema')
  AND EXISTS(SELECT 1 FROM pg_class c WHERE c.oid=to_regclass('pg_temp.billing_finalizations')
   AND c.relnamespace=pg_my_temp_schema() AND c.relpersistence='t'
   AND c.relkind='r' AND c.relowner=r.oid AND NOT c.relrowsecurity)
  AND NOT pg_is_in_recovery(),
  COALESCE(host(inet_server_addr()),''),COALESCE(host(inet_client_addr()),'')
  FROM pg_database d JOIN pg_roles r ON r.rolname=current_user WHERE d.datname=current_database()`).Scan(&permitted, &serverIP, &clientIP)
	if err != nil || !permitted || !net.ParseIP(serverIP).IsLoopback() || !net.ParseIP(clientIP).IsLoopback() {
		return nil, errShadowFixtureInput
	}
	var actualColumns string
	err = tx.QueryRowContext(ctx, `SELECT string_agg(attname||':'||pg_catalog.format_type(atttypid,atttypmod),',' ORDER BY attnum)
  FROM pg_attribute WHERE attrelid=to_regclass('pg_temp.billing_finalizations')
  AND attnum>0 AND NOT attisdropped`).Scan(&actualColumns)
	if err != nil || actualColumns != strings.Join(declaration, ",") {
		return nil, errShadowFixtureInput
	}
	// Bound uncompressed scalar bytes before fetching any recovery payload.
	// NULL is never coalesced into a model scalar: any NULL sum is refused here.
	var count, nullRows, largest, total int64
	err = tx.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER(WHERE bytes IS NULL),
  COALESCE(max(bytes),0),COALESCE(sum(bytes),0) FROM
  (SELECT `+strings.Join(sizes, "+")+` AS bytes FROM ONLY pg_temp.billing_finalizations
   WHERE user_id=$1 AND request_id COLLATE pg_catalog."C"=ANY($2::text[]) LIMIT $3) bounded`, userID, ids, len(ids)+1).Scan(&count, &nullRows, &largest, &total)
	if err != nil || count != int64(len(ids)) || nullRows != 0 || largest > billingshadow.MaxOwnerBytes || total > billingshadow.MaxSnapshotBytes {
		return nil, errShadowFixtureInput
	}
	owners := make([]model.BillingFinalization, 0, len(ids))
	after := ""
	for len(owners) < len(ids) {
		rows, err := tx.QueryContext(ctx, `SELECT `+strings.Join(columns, ",")+` FROM ONLY pg_temp.billing_finalizations
   WHERE user_id=$1 AND request_id COLLATE pg_catalog."C"=ANY($2::text[])
     AND request_id COLLATE pg_catalog."C">$3::text
   ORDER BY request_id COLLATE pg_catalog."C" LIMIT $4`, userID, ids, after, billingshadow.MaxPageRows)
		if err != nil {
			return nil, errShadowFixtureInput
		}
		scanned := 0
		for rows.Next() {
			var owner model.BillingFinalization
			value := reflect.ValueOf(&owner).Elem()
			destinations := make([]any, len(shadowFixtureFields))
			for i := range destinations {
				destinations[i] = value.Field(i).Addr().Interface()
			}
			if rows.Scan(destinations...) != nil || len(owners) >= len(ids) || owner.RequestID != ids[len(owners)] || owner.UserID != userID {
				rows.Close()
				return nil, errShadowFixtureInput
			}
			owners = append(owners, owner)
			after = owner.RequestID
			scanned++
		}
		readErr, closeErr := rows.Err(), rows.Close()
		if readErr != nil || closeErr != nil || scanned == 0 {
			return nil, errShadowFixtureInput
		}
	}
	snapshot, err := model.NewBillingTerminalShadowSnapshot(owners)
	if err != nil {
		return nil, errShadowFixtureInput
	}
	// The transaction is intentionally read-only. Commit failure invalidates the
	// result; callers never get a partial snapshot or retry with a new snapshot.
	if tx.Commit() != nil {
		return nil, errShadowFixtureInput
	}
	return snapshot, nil
}

func TestBillingShadowFixtureRejectsUnscopedInput(t *testing.T) {
	for _, ids := range [][]string{nil, make([]string, billingshadow.MaxSnapshotRows+1), {"real-request"}, {"shadow-fixture-b", "shadow-fixture-a"}, {"shadow-fixture-a", "shadow-fixture-a"}} {
		snapshot, err := readShadowFixture(t.Context(), nil, 23, ids)
		require.ErrorIs(t, err, errShadowFixtureInput)
		assert.Nil(t, snapshot)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	snapshot, err := readShadowFixture(ctx, nil, 23, []string{"shadow-fixture-a"})
	require.ErrorIs(t, err, errShadowFixtureInput)
	assert.Nil(t, snapshot)
}

func TestBillingShadowPostgresFrozenInput(t *testing.T) {
	db := recoveryCandidateFixtureWithServerVersion(t, "180006")
	conn, ok := db.Statement.ConnPool.(*sql.Conn)
	require.True(t, ok, "fixture must retain its verified single PostgreSQL session")
	fixtures := make([]model.BillingFinalization, billingshadow.MaxPageRows+1)
	ids := make([]string, len(fixtures))
	for i := range fixtures {
		ids[i] = fmt.Sprintf("shadow-fixture-%04d", i)
		state := model.BillingSettled
		if i == 0 {
			state = model.BillingDeliveryUnknown
		}
		if i == 1 {
			state = model.BillingRefunded
		}
		fixtures[i] = model.BillingFinalization{RequestID: ids[i], UserID: 23, Source: "wallet", TokenID: 37,
			TokenFingerprint: strings.Repeat("a", 64), SourceHeld: 100, TokenHeld: 99, PreConsumed: 101,
			Paid: 79, Bonus: 11, Reward: 10, State: state, ActualQuota: 60,
			SettlementRecovery: "synthetic recovery evidence", SettlementLogRetryAt: 21,
			TaskID: 117, TaskPublicID: "synthetic-task", Attempts: 3,
			FirstErrorCode: "synthetic-initial", FirstErrorClass: "initial",
			LastErrorCode: "synthetic-latest", LastErrorClass: "latest",
			FirstFailedAt: 11, LastAttemptAt: 12, NextRetryAt: 16, EscalatedAt: 17,
			CreatedAt: 1, UpdatedAt: 2}
	}
	require.NoError(t, db.Create(&fixtures).Error)
	expected, err := model.NewBillingTerminalShadowSnapshot(fixtures)
	require.NoError(t, err)
	actual, err := readShadowFixture(t.Context(), conn, 23, ids)
	require.NoError(t, err)
	require.NotNil(t, actual)
	assert.True(t, expected.Start() == actual.Start(), "all original scalar fields must survive the database read")
	var pages []billingshadow.Page
	cursor := actual.Start()
	for !actual.Done(cursor) {
		page, err := actual.CopyPage(cursor, billingshadow.MaxPageRows)
		require.NoError(t, err)
		require.NoError(t, actual.VerifyPage(page))
		pages = append(pages, page)
		cursor = page.Next()
	}
	require.NoError(t, actual.VerifyTraversal(pages))
	require.Len(t, pages, 2)
	assert.Equal(t, billingshadow.Counts{Scanned: 128, Settled: 126, Refunded: 1, Nonterminal: 1}, pages[0].Counts())
	assert.Equal(t, billingshadow.Counts{Scanned: 1, Settled: 1}, pages[1].Counts())
	// Hidden JSON fields participate; they are not logged or exported.
	require.NoError(t, db.Exec("UPDATE pg_temp.billing_finalizations SET settlement_recovery='changed synthetic evidence' WHERE request_id=?", ids[0]).Error)
	changed, err := readShadowFixture(t.Context(), conn, 23, ids)
	require.NoError(t, err)
	assert.False(t, actual.Start() == changed.Start(), "nonterminal hidden evidence must invalidate prior cursor")
	// Frozen in-memory data still verifies after subsequent fixture mutation.
	require.NoError(t, actual.VerifyTraversal(pages))
	for _, bad := range [][]string{append(append([]string{}, ids...), "shadow-fixture-missing"), ids[:1]} {
		if len(bad) == 1 { // A requested ID belonging to a different user is missing, not an empty successful scan.
			failed, err := readShadowFixture(t.Context(), conn, 24, bad)
			require.ErrorIs(t, err, errShadowFixtureInput)
			assert.Nil(t, failed)
		} else {
			failed, err := readShadowFixture(t.Context(), conn, 23, bad)
			require.ErrorIs(t, err, errShadowFixtureInput)
			assert.Nil(t, failed)
		}
	}
	require.NoError(t, db.Exec("UPDATE pg_temp.billing_finalizations SET created_at=NULL WHERE request_id=?", ids[0]).Error)
	failed, err := readShadowFixture(t.Context(), conn, 23, ids)
	require.ErrorIs(t, err, errShadowFixtureInput)
	assert.Nil(t, failed)
	require.NoError(t, db.Exec("UPDATE pg_temp.billing_finalizations SET created_at=1,settlement_recovery=? WHERE request_id=?", strings.Repeat("x", billingshadow.MaxOwnerBytes), ids[0]).Error)
	failed, err = readShadowFixture(t.Context(), conn, 23, ids)
	require.ErrorIs(t, err, errShadowFixtureInput)
	assert.Nil(t, failed)
	// Every row remains below the individual bound, but the aggregate is not.
	for i := len(fixtures); i < 132; i++ {
		row := fixtures[0]
		row.RequestID = fmt.Sprintf("shadow-fixture-%04d", i)
		ids = append(ids, row.RequestID)
		require.NoError(t, db.Create(&row).Error)
	}
	require.NoError(t, db.Exec("UPDATE pg_temp.billing_finalizations SET settlement_recovery=?", strings.Repeat("x", 64000)).Error)
	failed, err = readShadowFixture(t.Context(), conn, 23, ids)
	require.ErrorIs(t, err, errShadowFixtureInput)
	assert.Nil(t, failed)
	// Future owner columns cannot silently disappear from a partial projection.
	require.NoError(t, db.Exec("UPDATE pg_temp.billing_finalizations SET settlement_recovery='synthetic'").Error)
	require.NoError(t, db.Exec("ALTER TABLE pg_temp.billing_finalizations ALTER COLUMN token_fingerprint TYPE varchar(65)").Error)
	failed, err = readShadowFixture(t.Context(), conn, 23, ids)
	require.ErrorIs(t, err, errShadowFixtureInput)
	assert.Nil(t, failed)
	require.NoError(t, db.Exec("ALTER TABLE pg_temp.billing_finalizations ALTER COLUMN token_fingerprint TYPE varchar(64)").Error)
	require.NoError(t, db.Exec("ALTER TABLE pg_temp.billing_finalizations ADD COLUMN fixture_future_evidence text").Error)
	failed, err = readShadowFixture(t.Context(), conn, 23, ids)
	require.ErrorIs(t, err, errShadowFixtureInput)
	assert.Nil(t, failed)
}
