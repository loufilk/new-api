package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func billingAdmissionSourceOwner() BillingFinalization {
	return BillingFinalization{RequestID: "fixture-a", UserID: 7, Source: "wallet", State: BillingHeld,
		PreConsumed: 9, SourceHeld: 8, Paid: 8}
}

type billingAdmissionWireQuery struct {
	sql     string
	args    []driver.Value
	columns []string
	rows    [][]driver.Value
	err     error
}

type billingAdmissionWireConnector struct {
	t       *testing.T
	queries []billingAdmissionWireQuery
	called  int
}

func (c *billingAdmissionWireConnector) Connect(context.Context) (driver.Conn, error) {
	return &billingAdmissionWireConn{c}, nil
}
func (*billingAdmissionWireConnector) Driver() driver.Driver { return billingAdmissionWireDriver{} }

type billingAdmissionWireDriver struct{}

func (billingAdmissionWireDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("fake connector only; no connection string")
}

type billingAdmissionWireConn struct {
	fixture *billingAdmissionWireConnector
}

func (*billingAdmissionWireConn) Close() error              { return nil }
func (*billingAdmissionWireConn) Begin() (driver.Tx, error) { return billingAdmissionWireTx{}, nil }
func (*billingAdmissionWireConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("fake admission test expects direct parameterized reads")
}
func (c *billingAdmissionWireConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	fixture := c.fixture
	fixture.t.Helper()
	require.Less(fixture.t, fixture.called, len(fixture.queries), "unexpected extra database read")
	expected := fixture.queries[fixture.called]
	fixture.called++
	require.Equal(fixture.t, expected.sql, query, "SQL must be fixed, not composed from inherited filters")
	got := make([]driver.Value, 0, len(args))
	for _, arg := range args {
		got = append(got, arg.Value)
	}
	if len(expected.args) == 0 {
		require.Empty(fixture.t, got)
	} else {
		require.Equal(fixture.t, expected.args, got)
	}
	if expected.err != nil {
		return nil, expected.err
	}
	return &billingAdmissionWireRows{columns: expected.columns, rows: expected.rows}, nil
}

type billingAdmissionWireTx struct{}

func (billingAdmissionWireTx) Commit() error   { return nil }
func (billingAdmissionWireTx) Rollback() error { return nil }

type billingAdmissionWireRows struct {
	columns []string
	rows    [][]driver.Value
}

func (r *billingAdmissionWireRows) Columns() []string { return r.columns }
func (*billingAdmissionWireRows) Close() error        { return nil }
func (r *billingAdmissionWireRows) Next(dst []driver.Value) error {
	if len(r.rows) == 0 {
		return io.EOF
	}
	copy(dst, r.rows[0])
	r.rows = r.rows[1:]
	return nil
}

// No listener, DSN, SQLite or production backend. This fake dialect validates
// exact SQL, bound arguments, transaction/query order and refusal semantics.
// It does not qualify the lock ordering, execution plan or PostgreSQL behavior.
func billingAdmissionFakePG(t *testing.T, queries ...billingAdmissionWireQuery) (*gorm.DB, *gorm.DB) {
	t.Helper()
	fixture := &billingAdmissionWireConnector{t: t, queries: queries}
	pool := sql.OpenDB(fixture)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	tx := db.Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() {
		require.NoError(t, tx.Rollback().Error)
		require.Equal(t, len(queries), fixture.called)
	})
	return db, tx
}

func billingAdmissionPolicyRead(rows ...[]driver.Value) billingAdmissionWireQuery {
	if len(rows) == 0 {
		rows = [][]driver.Value{{nil, nil, nil, nil, nil, false}}
	}
	for i, row := range rows {
		if len(row) == 5 {
			rows[i] = append(append([]driver.Value(nil), row...), false)
		}
	}
	return billingAdmissionWireQuery{
		sql: `SELECT p.user_id, p.enabled, p.max_pending, p.max_reserved_quota, p.revision,
 pg_catalog.row_security_active('public.billing_account_admission_policies'::pg_catalog.regclass)
FROM (SELECT 1) AS anchor
LEFT JOIN public.billing_account_admission_policies AS p ON p.user_id = $1`,
		args: []driver.Value{int64(7)}, columns: []string{"user_id", "enabled", "max_pending", "max_reserved_quota", "revision", "active_rls"}, rows: rows,
	}
}

func billingAdmissionIsolationRead(isolation, readOnly string, activeRLS bool) billingAdmissionWireQuery {
	return billingAdmissionWireQuery{
		sql: `SELECT pg_catalog.current_setting('transaction_isolation'),
 pg_catalog.current_setting('transaction_read_only'),
 pg_catalog.row_security_active('public.billing_finalizations'::pg_catalog.regclass)`,
		columns: []string{"isolation", "read_only", "active_rls"}, rows: [][]driver.Value{{isolation, readOnly, activeRLS}},
	}
}

func billingAdmissionOutstandingRead(limit int64, rows ...[]driver.Value) billingAdmissionWireQuery {
	return billingAdmissionWireQuery{
		sql: `SELECT request_id, user_id, source, state, pre_consumed, source_held
FROM public.billing_finalizations
WHERE user_id = $1 AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'settled'
 AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'refunded'
ORDER BY request_id LIMIT $2`,
		args: []driver.Value{int64(7), limit}, columns: []string{"request_id", "user_id", "source", "state", "pre_consumed", "source_held"}, rows: rows,
	}
}

func TestBillingAccountAdmissionMissingAndDisabledReadOnlyPolicy(t *testing.T) {
	for _, policy := range []billingAdmissionWireQuery{
		billingAdmissionPolicyRead(),
		billingAdmissionPolicyRead([]driver.Value{int64(7), false, int64(0), int64(0), int64(0)}),
	} {
		_, tx := billingAdmissionFakePG(t, policy)
		// Disabled/missing policy preserves even a caller outside selected scope;
		// no isolation query/owner walk and no new baseline behavior.
		owner := billingAdmissionSourceOwner()
		owner.Source, owner.State = "subscription", BillingTaskOwned
		require.NoError(t, checkBillingAccountAdmissionTx(tx, owner))
	}
}

func TestBillingAccountAdmissionBoundariesAndExactObservedCurrent(t *testing.T) {
	owner := billingAdmissionSourceOwner()
	current := []driver.Value{owner.RequestID, int64(owner.UserID), owner.Source, owner.State, int64(owner.PreConsumed), int64(owner.SourceHeld)}
	pending := []driver.Value{"fixture-b", int64(7), "wallet", BillingDeliveryUnknown, int64(2), int64(7)}
	zero := []driver.Value{"fixture-c", int64(7), "wallet", BillingRefundReview, int64(0), int64(0)}
	for _, tc := range []struct {
		name  string
		quota int64
		rows  [][]driver.Value
		want  error
	}{
		{"exact count and quota", 16, [][]driver.Value{current, pending}, nil},
		{"conservative max amount", 15, [][]driver.Value{current, pending}, ErrBillingAccountAdmissionLimit},
		{"count includes zero holds", 16, [][]driver.Value{current, pending, zero}, ErrBillingAccountAdmissionLimit},
		{"missing current", 16, [][]driver.Value{pending}, errBillingAccountAdmissionUnqualified},
		{"mismatched current amount", 16, [][]driver.Value{{owner.RequestID, int64(7), "wallet", BillingHeld, int64(8), int64(8)}}, errBillingAccountAdmissionUnqualified},
		{"mismatched current state", 16, [][]driver.Value{{owner.RequestID, int64(7), "wallet", BillingDeliveryUnknown, int64(9), int64(8)}}, errBillingAccountAdmissionUnqualified},
		{"duplicate row", 16, [][]driver.Value{current, current}, errBillingAccountAdmissionUnqualified},
		{"cross-account row", 16, [][]driver.Value{current, {"fixture-b", int64(8), "wallet", BillingHeld, int64(1), int64(1)}}, errBillingAccountAdmissionUnqualified},
		{"outstanding subscription", 16, [][]driver.Value{current, {"fixture-b", int64(7), "subscription", BillingHeld, int64(1), int64(1)}}, errBillingAccountAdmissionUnqualified},
		{"legacy task remains manual", 16, [][]driver.Value{current, {"fixture-b", int64(7), "wallet", BillingTaskOwned, int64(1), int64(1)}}, errBillingAccountAdmissionUnqualified},
		{"legacy refund remains manual", 16, [][]driver.Value{current, {"fixture-b", int64(7), "wallet", BillingRefundPending, int64(1), int64(1)}}, errBillingAccountAdmissionUnqualified},
		{"unknown state remains manual", 16, [][]driver.Value{current, {"fixture-b", int64(7), "wallet", "future_owner", int64(1), int64(1)}}, errBillingAccountAdmissionUnqualified},
		{"invalid amount", 16, [][]driver.Value{current, {"fixture-b", int64(7), "wallet", BillingHeld, int64(-1), int64(1)}}, errBillingAccountAdmissionUnqualified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, tx := billingAdmissionFakePG(t,
				billingAdmissionPolicyRead([]driver.Value{int64(7), true, int64(2), tc.quota, int64(1)}),
				billingAdmissionIsolationRead("read committed", "off", false), billingAdmissionOutstandingRead(3, tc.rows...),
			)
			// Neither inherited table/selection nor filter/order/limit may rewrite
			// these three reads or hide the admitted owner's peers.
			tx = tx.Table("wrong_relation").Select("wrong_projection").Where("id = ?", 99).Order("wrong_order").Limit(0)
			err := checkBillingAccountAdmissionTx(tx, owner)
			if tc.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.want)
			}
		})
	}
}

func TestBillingAccountAdmissionFailsBeforeOutstandingRead(t *testing.T) {
	owner := billingAdmissionSourceOwner()
	valid := billingAdmissionPolicyRead([]driver.Value{int64(7), true, int64(2), int64(16), int64(1)})
	for _, tc := range [][]billingAdmissionWireQuery{
		{valid, billingAdmissionIsolationRead("repeatable read", "off", false)},
		{valid, billingAdmissionIsolationRead("read committed", "on", false)},
		{valid, billingAdmissionIsolationRead("read committed", "off", true)},
		{billingAdmissionPolicyRead([]driver.Value{int64(7), true, int64(4097), int64(16), int64(1)})},
		{billingAdmissionPolicyRead([]driver.Value{int64(7), true, int64(2), int64(common.MaxQuota) + 1, int64(1)})},
		{billingAdmissionPolicyRead([]driver.Value{int64(7), true, int64(2), int64(16), int64(0)})},
		{billingAdmissionPolicyRead([]driver.Value{int64(8), false, int64(2), int64(16), int64(1)})},
		{billingAdmissionPolicyRead([]driver.Value{nil, nil, nil, nil, nil, true})},
		{billingAdmissionPolicyRead([]driver.Value{int64(7), false, int64(2), int64(16), int64(1), true})},
		{billingAdmissionPolicyRead([]driver.Value{int64(7), nil, int64(2), int64(16), int64(1)})},
		{billingAdmissionPolicyRead([]driver.Value{nil, false, nil, nil, nil, false})},
	} {
		_, tx := billingAdmissionFakePG(t, tc...)
		require.ErrorIs(t, checkBillingAccountAdmissionTx(tx, owner), errBillingAccountAdmissionUnqualified)
	}
	db, tx := billingAdmissionFakePG(t)
	require.ErrorIs(t, checkBillingAccountAdmissionTx(db, owner), errBillingAccountAdmissionUnqualified)
	require.ErrorIs(t, checkBillingAccountAdmissionTx(tx.Session(&gorm.Session{DryRun: true}), owner), errBillingAccountAdmissionUnqualified)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, checkBillingAccountAdmissionTx(tx.WithContext(ctx), owner), errBillingAccountAdmissionUnqualified)
}

func TestScopedBillingAccountAdmissionRequiresReadOnlyVisiblePolicyTable(t *testing.T) {
	for _, qualified := range []bool{false, true} {
		queries := []billingAdmissionWireQuery{{sql: billingAccountAdmissionCatalogSQL,
			columns: []string{"qualified"}, rows: [][]driver.Value{{qualified}}}}
		if qualified {
			queries = append(queries, billingAdmissionPolicyRead())
		}
		_, tx := billingAdmissionFakePG(t, queries...)
		err := checkScopedBillingAccountAdmissionTx(tx, billingAdmissionSourceOwner())
		if qualified {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, errBillingAccountAdmissionUnqualified)
			require.NotErrorIs(t, err, ErrBillingAccountAdmissionLimit)
		}
	}
}
