package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingprojection"
	"github.com/stretchr/testify/require"
)

// SOURCE ONLY, UNRUN. This connector does not open a socket. The model package's
// existing TestMain nevertheless requires separately approved isolated PG setup.
type projectionReadbackScript struct {
	t              *testing.T
	identity       []driver.Value
	sinks          [][]driver.Value
	events         [][]driver.Value
	ids            []string
	begins         int
	commits        int
	rollbacks      int
	queries        int
	settings       int
	openRows       int
	beginErr       error
	commitErr      error
	settingErr     error
	queryErr       error
	iterateErr     error
	closeErr       error
	cancelOnRead   context.CancelFunc
	cancelOnCommit context.CancelFunc
	requestCtx     context.Context
}

type projectionReadbackConnector struct{ script *projectionReadbackScript }

func (c projectionReadbackConnector) Connect(context.Context) (driver.Conn, error) {
	return projectionReadbackConn{c.script}, nil
}
func (c projectionReadbackConnector) Driver() driver.Driver { return projectionReadbackDriver{} }

type projectionReadbackDriver struct{}

func (projectionReadbackDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("test connector must be explicit")
}

type projectionReadbackConn struct{ script *projectionReadbackScript }

func (projectionReadbackConn) Close() error { return nil }
func (projectionReadbackConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (projectionReadbackConn) Begin() (driver.Tx, error) {
	return nil, errors.New("unqualified begin")
}
func (c projectionReadbackConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	s := c.script
	s.begins++
	require.Equal(s.t, driver.IsolationLevel(sql.LevelRepeatableRead), opts.Isolation)
	require.True(s.t, opts.ReadOnly)
	deadline, ok := ctx.Deadline()
	require.True(s.t, ok)
	require.LessOrEqual(s.t, time.Until(deadline), 5*time.Second)
	s.requestCtx = ctx
	if s.beginErr != nil {
		return nil, s.beginErr
	}
	return projectionReadbackTx{s}, nil
}
func (c projectionReadbackConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	s := c.script
	require.Empty(s.t, args)
	allowed := []string{"SET LOCAL statement_timeout = '4s'", "SET LOCAL lock_timeout = '1s'", "SET LOCAL idle_in_transaction_session_timeout = '5s'"}
	require.Less(s.t, s.settings, len(allowed))
	require.Equal(s.t, allowed[s.settings], query)
	s.settings++
	return driver.RowsAffected(0), s.settingErr
}
func (c projectionReadbackConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	s := c.script
	s.queries++
	if s.queryErr != nil {
		return nil, s.queryErr
	}
	var values [][]driver.Value
	columns := 0
	var readErr, closeErr error
	switch s.queries {
	case 1:
		require.Contains(s.t, query, "pg_catalog.pg_roles")
		require.Empty(s.t, args)
		values, columns = [][]driver.Value{s.identity}, 10
	case 2:
		require.Equal(s.t, `SELECT sink_id, destination_hash FROM public.billing_projection_sinks WHERE sink_id = $1 LIMIT 2`, query)
		require.Len(s.t, args, 1)
		require.Equal(s.t, "fixture-sink", args[0].Value)
		values, columns = s.sinks, 2
	case 3:
		require.Contains(s.t, query, "FROM public.billing_projection_events WHERE request_id IN (")
		require.Contains(s.t, query, "token_id")
		require.Contains(s.t, query, "payload_hash")
		require.Len(s.t, args, len(s.ids)+1)
		for i, id := range s.ids {
			require.NotContains(s.t, query, id)
			require.Equal(s.t, id, args[i].Value)
		}
		require.Equal(s.t, int64(len(s.ids)+1), args[len(s.ids)].Value)
		require.True(s.t, strings.HasSuffix(query, fmt.Sprintf("ORDER BY request_id LIMIT $%d", len(s.ids)+1)))
		values, columns, readErr, closeErr = s.events, 8, s.iterateErr, s.closeErr
		if s.cancelOnRead != nil {
			s.cancelOnRead()
		}
	default:
		s.t.Fatal("unexpected follow-up query, retry or snapshot fill")
	}
	s.openRows++
	return &projectionReadbackRows{script: s, rows: values, columns: columns, iterateErr: readErr, closeErr: closeErr}, nil
}

type projectionReadbackTx struct{ script *projectionReadbackScript }

func (tx projectionReadbackTx) Commit() error {
	s := tx.script
	s.commits++
	require.Zero(s.t, s.openRows, "all source rows must close before commit")
	if s.cancelOnCommit != nil {
		s.cancelOnCommit()
	}
	return s.commitErr
}
func (tx projectionReadbackTx) Rollback() error { tx.script.rollbacks++; return nil }

type projectionReadbackRows struct {
	script     *projectionReadbackScript
	rows       [][]driver.Value
	columns    int
	position   int
	closed     bool
	iterateErr error
	closeErr   error
}

func (r *projectionReadbackRows) Columns() []string { return make([]string, r.columns) }
func (r *projectionReadbackRows) Close() error {
	if !r.closed {
		r.closed = true
		r.script.openRows--
	}
	return r.closeErr
}
func (r *projectionReadbackRows) Next(dest []driver.Value) error {
	if r.position == len(r.rows) {
		if r.iterateErr != nil {
			return r.iterateErr
		}
		return io.EOF
	}
	copy(dest, r.rows[r.position])
	r.position++
	return nil
}

func projectionReadbackFixture(t *testing.T) (*BillingProjectionPostgresReadback, billingprojection.VerifyCohort, *projectionReadbackScript) {
	t.Helper()
	_, target, bound, ids, events := projectionVerificationSourceFixture(t)
	slices.Sort(ids)
	script := &projectionReadbackScript{t: t, ids: ids,
		identity: []driver.Value{"fixture_db", "fixture_reader", "fixture_reader", "repeatable read", "on", false, false, false, false, false},
		sinks:    [][]driver.Value{{bound.SinkID, bound.DestinationHash}},
	}
	for _, e := range events {
		script.events = append(script.events, []driver.Value{e.RequestID, int64(e.UserID), int64(e.TokenID), e.Source, e.ActualQuota, e.SettledAt, int64(e.Version), e.PayloadHash})
	}
	db := sql.OpenDB(projectionReadbackConnector{script})
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	conn, err := db.Conn(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	reader, err := NewBillingProjectionPostgresReadback(conn, "fixture_db", "fixture_reader", target)
	require.NoError(t, err)
	cohort, err := billingprojection.NewVerifyCohort(billingprojection.VerifyOptions{Binding: billingprojection.VerifyBinding{
		SinkID: bound.SinkID, Namespace: target.Namespace(), DestinationHash: target.DestinationHash()}, RequestIDs: ids})
	require.NoError(t, err)
	return reader, cohort, script
}

func TestProjectionPostgresReadbackExactSnapshotSource(t *testing.T) {
	reader, cohort, script := projectionReadbackFixture(t)
	require.Zero(t, script.begins, "constructor must not query")
	got, err := reader.ReadCommittedProjectionSample(context.Background(), cohort)
	require.NoError(t, err)
	require.Equal(t, 1, script.begins)
	require.Equal(t, 1, script.commits)
	require.Zero(t, script.rollbacks)
	require.Zero(t, script.openRows)
	require.Equal(t, 3, script.queries)
	require.Equal(t, 3, script.settings)
	require.Equal(t, billingprojection.VerifyReadExhausted, got.State)
	require.Equal(t, cohort, got.Observed)
	require.Len(t, got.Rows, 2)
	for i, row := range got.Rows {
		require.Equal(t, cohort.RequestIDs()[i], row.RequestID)
		originalHash := row.PayloadHash
		require.NoError(t, row.Seal())
		require.Equal(t, originalHash, row.PayloadHash)
		for _, private := range script.events {
			require.NotEqual(t, private[7], row.PayloadHash)
		}
	}
	require.Equal(t, "PostgreSQL projection readback (redacted)", fmt.Sprintf("%+v", *reader))
	require.NotContains(t, fmt.Sprintf("%#v", *reader), "fixture_reader")
}

func TestProjectionPostgresReadbackRefusesPartialOrUnqualifiedSource(t *testing.T) {
	privateErr := errors.New("secret DSN and private source values")
	cases := []struct {
		name string
		edit func(*projectionReadbackScript)
	}{
		{"begin", func(s *projectionReadbackScript) { s.beginErr = privateErr }},
		{"settings", func(s *projectionReadbackScript) { s.settingErr = privateErr }},
		{"query_disconnect", func(s *projectionReadbackScript) { s.queryErr = privateErr }},
		{"database", func(s *projectionReadbackScript) { s.identity[0] = "other_db" }},
		{"current_role", func(s *projectionReadbackScript) { s.identity[1] = "other_reader" }},
		{"set_role_session", func(s *projectionReadbackScript) { s.identity[2] = "other_reader" }},
		{"isolation", func(s *projectionReadbackScript) { s.identity[3] = "read committed" }},
		{"readwrite", func(s *projectionReadbackScript) { s.identity[4] = "off" }},
		{"superuser", func(s *projectionReadbackScript) { s.identity[5] = true }},
		{"bypass_rls", func(s *projectionReadbackScript) { s.identity[6] = true }},
		{"create_role", func(s *projectionReadbackScript) { s.identity[7] = true }},
		{"create_database", func(s *projectionReadbackScript) { s.identity[8] = true }},
		{"replication", func(s *projectionReadbackScript) { s.identity[9] = true }},
		{"sink_missing", func(s *projectionReadbackScript) { s.sinks = nil }},
		{"sink_duplicate", func(s *projectionReadbackScript) { s.sinks = append(s.sinks, s.sinks[0]) }},
		{"sink_changed", func(s *projectionReadbackScript) { s.sinks[0][1] = strings.Repeat("a", 64) }},
		{"event_missing", func(s *projectionReadbackScript) { s.events = s.events[:1] }},
		{"event_extra", func(s *projectionReadbackScript) { s.events = append(s.events, s.events[0]) }},
		{"event_duplicate", func(s *projectionReadbackScript) { s.events[1] = slices.Clone(s.events[0]) }},
		{"event_scan", func(s *projectionReadbackScript) { s.events[0][4] = "secret invalid amount" }},
		{"private_key_hash", func(s *projectionReadbackScript) { s.events[0][2] = int64(101) }},
		{"max_quota", func(s *projectionReadbackScript) {
			e := BillingProjectionEvent{RequestID: s.events[0][0].(string), UserID: int(s.events[0][1].(int64)), TokenID: int(s.events[0][2].(int64)),
				Source: s.events[0][3].(string), ActualQuota: int64(common.MaxQuota) + 1, SettledAt: s.events[0][5].(int64), Version: 1}
			s.events[0][4], s.events[0][7] = e.ActualQuota, billingProjectionHash(e)
		}},
		{"iteration_after_last", func(s *projectionReadbackScript) { s.iterateErr = privateErr }},
		{"close_after_last", func(s *projectionReadbackScript) { s.closeErr = privateErr }},
		{"commit_ambiguous", func(s *projectionReadbackScript) { s.commitErr = privateErr }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reader, cohort, script := projectionReadbackFixture(t)
			tc.edit(script)
			got, err := reader.ReadCommittedProjectionSample(context.Background(), cohort)
			require.ErrorIs(t, err, ErrProjectionReadbackSource)
			require.Equal(t, billingprojection.VerifyPGRead{}, got)
			require.NotContains(t, err.Error(), "secret")
			require.Zero(t, script.openRows)
			require.Equal(t, 1, script.begins)
			if script.beginErr == nil && script.commitErr == nil {
				require.Equal(t, 1, script.rollbacks)
				require.Zero(t, script.commits)
			}
		})
	}
}

func TestProjectionPostgresReadbackCancellationAndScopeSource(t *testing.T) {
	reader, cohort, script := projectionReadbackFixture(t)
	for _, invalid := range []billingprojection.VerifyCohort{{}} {
		got, err := reader.ReadCommittedProjectionSample(context.Background(), invalid)
		require.ErrorIs(t, err, ErrProjectionReadbackSource)
		require.Equal(t, billingprojection.VerifyPGRead{}, got)
	}
	require.Zero(t, script.begins)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := reader.ReadCommittedProjectionSample(ctx, cohort)
	require.ErrorIs(t, err, ErrProjectionReadbackSource)
	require.Equal(t, billingprojection.VerifyPGRead{}, got)
	require.Zero(t, script.queries)
}

func TestProjectionPostgresReadbackMidReadCancellationSource(t *testing.T) {
	reader, cohort, script := projectionReadbackFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	script.cancelOnRead = cancel
	got, err := reader.ReadCommittedProjectionSample(ctx, cohort)
	require.ErrorIs(t, err, ErrProjectionReadbackSource)
	require.Equal(t, billingprojection.VerifyPGRead{}, got)
	require.Zero(t, script.commits)
	// Context cancellation may asynchronously roll back in database/sql. This
	// test does not claim transaction closure from a failed read. No CH may run.
}

func TestProjectionPostgresReadbackCancelDuringSuccessfulDriverCommitSource(t *testing.T) {
	reader, cohort, script := projectionReadbackFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	script.cancelOnCommit = cancel
	got, err := reader.ReadCommittedProjectionSample(ctx, cohort)
	require.ErrorIs(t, err, ErrProjectionReadbackSource)
	require.Equal(t, billingprojection.VerifyPGRead{}, got)
	require.Equal(t, 1, script.commits)
	require.Zero(t, script.openRows)
}

func TestProjectionPostgresReadbackBoundedSelectionSource(t *testing.T) {
	for _, n := range []int{1, 128} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			reader, original, script := projectionReadbackFixture(t)
			script.ids, script.events = nil, nil
			for i := range n {
				e := BillingProjectionEvent{RequestID: fmt.Sprintf("bounded-%03d", i), UserID: 1, TokenID: 2, Source: "wallet", ActualQuota: 3, SettledAt: 4, Version: 1}
				e.PayloadHash = billingProjectionHash(e)
				script.ids = append(script.ids, e.RequestID)
				script.events = append(script.events, []driver.Value{e.RequestID, int64(e.UserID), int64(e.TokenID), e.Source, e.ActualQuota, e.SettledAt, int64(e.Version), e.PayloadHash})
			}
			cohort, err := billingprojection.NewVerifyCohort(billingprojection.VerifyOptions{Binding: original.Binding(), RequestIDs: script.ids})
			require.NoError(t, err)
			got, err := reader.ReadCommittedProjectionSample(context.Background(), cohort)
			require.NoError(t, err)
			require.Len(t, got.Rows, n)
			require.Equal(t, 1, script.commits)
		})
	}
	reader, cohort, script := projectionReadbackFixture(t)
	for _, ids := range [][]string{nil, {"duplicate", "duplicate"}, {"bad id"}, make([]string, 129)} {
		invalid, err := billingprojection.NewVerifyCohort(billingprojection.VerifyOptions{Binding: cohort.Binding(), RequestIDs: ids})
		require.Error(t, err)
		got, readErr := reader.ReadCommittedProjectionSample(context.Background(), invalid)
		require.ErrorIs(t, readErr, ErrProjectionReadbackSource)
		require.Equal(t, billingprojection.VerifyPGRead{}, got)
	}
	require.Zero(t, script.begins)
}

func TestProjectionPostgresReadbackTargetAndConstructionSource(t *testing.T) {
	reader, cohort, script := projectionReadbackFixture(t)
	badBinding := cohort.Binding()
	badBinding.Namespace = "other_namespace"
	other, err := billingprojection.NewVerifyCohort(billingprojection.VerifyOptions{Binding: badBinding, RequestIDs: cohort.RequestIDs()})
	require.NoError(t, err)
	got, err := reader.ReadCommittedProjectionSample(context.Background(), other)
	require.ErrorIs(t, err, ErrProjectionReadbackSource)
	require.Equal(t, billingprojection.VerifyPGRead{}, got)
	got, err = reader.ReadCommittedProjectionSample(nil, cohort)
	require.ErrorIs(t, err, ErrProjectionReadbackSource)
	require.Equal(t, billingprojection.VerifyPGRead{}, got)
	for _, invalid := range []struct {
		conn           *sql.Conn
		database, role string
		target         billingprojection.ClickHouseTarget
	}{
		{nil, "fixture_db", "fixture_reader", reader.target},
		{reader.conn, "bad/database", "fixture_reader", reader.target},
		{reader.conn, "fixture_db", "bad role", reader.target},
		{reader.conn, "fixture_db", "fixture_reader", billingprojection.ClickHouseTarget{}},
	} {
		made, err := NewBillingProjectionPostgresReadback(invalid.conn, invalid.database, invalid.role, invalid.target)
		require.ErrorIs(t, err, ErrProjectionReadbackSource)
		require.Nil(t, made)
	}
	require.Zero(t, script.begins)
}
