package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type billingAdmissionObserverConnector struct {
	wire *billingAdmissionWireConnector
}

func (c billingAdmissionObserverConnector) Driver() driver.Driver {
	return c.wire.Driver()
}

func (c billingAdmissionObserverConnector) Connect(context.Context) (driver.Conn, error) {
	return &billingAdmissionObserverConn{billingAdmissionWireConn{fixture: c.wire}}, nil
}

type billingAdmissionObserverConn struct {
	billingAdmissionWireConn
}

func (c *billingAdmissionObserverConn) BeginTx(_ context.Context, opts driver.TxOptions) (driver.Tx, error) {
	require.Equal(c.fixture.t, driver.IsolationLevel(sql.LevelRepeatableRead), opts.Isolation)
	require.True(c.fixture.t, opts.ReadOnly)
	return billingAdmissionWireTx{}, nil
}

func billingAdmissionObserverTestDB(t *testing.T, queries ...billingAdmissionWireQuery) {
	t.Helper()
	wire := &billingAdmissionWireConnector{t: t, queries: queries}
	pool := sql.OpenDB(billingAdmissionObserverConnector{wire: wire})
	t.Cleanup(func() {
		require.NoError(t, pool.Close())
		require.Equal(t, len(queries), wire.called)
	})
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	withOrdinaryAdmissionTestMain(t, db)
}

func billingAdmissionObservationSession(qualified bool) billingAdmissionWireQuery {
	return billingAdmissionWireQuery{sql: ordinaryBillingAdmissionPolicyObserverSessionSQL,
		columns: []string{"qualified"}, rows: [][]driver.Value{{qualified}}}
}

func TestBillingAdmissionReadOnlyObserverReportsFactsNotDecisions(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  []driver.Value
		want billingAccountAdmissionPolicyObservation
	}{
		{"absent", nil, billingAccountAdmissionPolicyObservation{State: billingAdmissionPolicyAbsent}},
		{"disabled", []driver.Value{int64(7), false, int64(2), int64(16), int64(3)},
			billingAccountAdmissionPolicyObservation{State: billingAdmissionPolicyDisabled, Revision: 3}},
		{"enabled recorded", []driver.Value{int64(7), true, int64(2), int64(16), int64(4)},
			billingAccountAdmissionPolicyObservation{State: billingAdmissionPolicyEnabledRecorded, Revision: 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := billingAdmissionPolicyRead()
			if tc.row != nil {
				query = billingAdmissionPolicyRead(tc.row)
			}
			billingAdmissionObserverTestDB(t, billingAdmissionObservationSession(true), ordinaryAdmissionCatalogRead(true), query)
			got, err := observeBillingAccountAdmissionPolicy(t.Context(), 7)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestBillingAdmissionReadOnlyObserverDistinguishesUnavailable(t *testing.T) {
	missing := billingAdmissionPolicyRead()
	missing.err = errors.New("synthetic missing relation")
	for _, tc := range []struct {
		name    string
		queries []billingAdmissionWireQuery
	}{
		{"shadow session", []billingAdmissionWireQuery{billingAdmissionObservationSession(false)}},
		{"unqualified catalog", []billingAdmissionWireQuery{billingAdmissionObservationSession(true), ordinaryAdmissionCatalogRead(false)}},
		{"read error", []billingAdmissionWireQuery{billingAdmissionObservationSession(true), ordinaryAdmissionCatalogRead(true), missing}},
		{"masked absent", []billingAdmissionWireQuery{billingAdmissionObservationSession(true), ordinaryAdmissionCatalogRead(true),
			billingAdmissionPolicyRead([]driver.Value{nil, nil, nil, nil, nil, true})}},
		{"malformed disabled", []billingAdmissionWireQuery{billingAdmissionObservationSession(true), ordinaryAdmissionCatalogRead(true),
			billingAdmissionPolicyRead([]driver.Value{int64(7), false, int64(2), int64(16), int64(0)})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			billingAdmissionObserverTestDB(t, tc.queries...)
			got, err := observeBillingAccountAdmissionPolicy(t.Context(), 7)
			require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
			require.Zero(t, got)
		})
	}
}
