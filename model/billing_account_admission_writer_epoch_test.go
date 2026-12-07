package model

import (
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func accountAdmissionSourceEpochExpectation() billingAdmissionWriterEpochExpectation {
	return billingAdmissionWriterEpochExpectation{
		systemID: "731031921313", databaseOID: 4001, loginOID: 4002, ownerOID: 4003,
		generation: 4, candidate: [32]byte{1}, retiredOID: []int64{4011, 4012},
	}
}

func TestBillingAdmissionWriterEpochExpectsCanonicalRetiredRoster(t *testing.T) {
	expected := accountAdmissionSourceEpochExpectation()
	roster, ok := expected.canonicalRoster()
	require.True(t, ok)
	require.Equal(t, "[4011,4012]", roster)
	for _, tc := range [][]int64{nil, {0}, {4012, 4011}, {4011, 4011}, {4002}, {4003}, {1 << 32}} {
		e := expected
		e.retiredOID = tc
		roster, ok := e.canonicalRoster()
		require.False(t, ok)
		require.Empty(t, roster)
	}
	expected.systemID = "0001"
	require.ErrorIs(t, lockBillingAdmissionWriterEpochTx(nil, nil, nil, expected), ErrBillingAccountAdmissionUnavailable)
}

func TestBillingAdmissionWriterEpochExactSameTransactionObservation(t *testing.T) {
	expected := accountAdmissionSourceEpochExpectation()
	session := billingAdmissionWireQuery{sql: ordinaryBillingAdmissionSessionSQL,
		columns: []string{"qualified"}, rows: [][]driver.Value{{true}}}
	catalog := billingAdmissionWireQuery{sql: billingAdmissionWriterEpochCatalogSQL,
		args:    []driver.Value{expected.loginOID, expected.ownerOID, expected.databaseOID, billingAdmissionWriterEpochGuardBody},
		columns: []string{"qualified"}, rows: [][]driver.Value{{true}}}
	call := billingAdmissionWireQuery{sql: billingAdmissionWriterEpochCallSQL,
		args:    []driver.Value{expected.generation, "0100000000000000000000000000000000000000000000000000000000000000", "[4011,4012]"},
		columns: []string{"system_identifier", "database_oid", "login_oid", "generation"},
		rows:    [][]driver.Value{{expected.systemID, expected.databaseOID, expected.loginOID, expected.generation}}}
	t.Run("matching fixed observation", func(t *testing.T) {
		db, tx := billingAdmissionFakePG(t, session, catalog, call)
		withOrdinaryAdmissionTestMain(t, db)
		require.NoError(t, lockBillingAdmissionWriterEpochTx(tx, db, ordinaryBillingAdmissionMainPool(db), expected))
	})
	t.Run("catalog unqualified never calls definer", func(t *testing.T) {
		bad := catalog
		bad.rows = [][]driver.Value{{false}}
		db, tx := billingAdmissionFakePG(t, session, bad)
		withOrdinaryAdmissionTestMain(t, db)
		require.ErrorIs(t, lockBillingAdmissionWriterEpochTx(tx, db, ordinaryBillingAdmissionMainPool(db), expected),
			ErrBillingAccountAdmissionUnavailable)
	})
	t.Run("remaining old writer or guard refusal cannot be absence", func(t *testing.T) {
		bad := call
		bad.err = errors.New("synthetic role/fence refusal")
		db, tx := billingAdmissionFakePG(t, session, catalog, bad)
		withOrdinaryAdmissionTestMain(t, db)
		require.ErrorIs(t, lockBillingAdmissionWriterEpochTx(tx, db, ordinaryBillingAdmissionMainPool(db), expected),
			ErrBillingAccountAdmissionUnavailable)
	})
	t.Run("wrong generation returned", func(t *testing.T) {
		bad := call
		bad.rows = [][]driver.Value{{expected.systemID, expected.databaseOID, expected.loginOID, expected.generation + 1}}
		db, tx := billingAdmissionFakePG(t, session, catalog, bad)
		withOrdinaryAdmissionTestMain(t, db)
		require.ErrorIs(t, lockBillingAdmissionWriterEpochTx(tx, db, ordinaryBillingAdmissionMainPool(db), expected),
			ErrBillingAccountAdmissionUnavailable)
	})
}
