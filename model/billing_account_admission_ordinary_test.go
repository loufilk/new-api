package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func ordinaryAdmissionPolicy() BillingAccountAdmissionPolicy {
	return BillingAccountAdmissionPolicy{UserID: 7, Enabled: true, MaxPending: 2, MaxReservedQuota: 16, Revision: 3}
}

func ordinaryAdmissionCatalogRead(qualified bool) billingAdmissionWireQuery {
	return billingAdmissionWireQuery{sql: billingAccountAdmissionCatalogSQL,
		columns: []string{"qualified"}, rows: [][]driver.Value{{qualified}}}
}

func ordinaryAdmissionQualifiedPolicyRead(rows ...[]driver.Value) billingAdmissionWireQuery {
	query := billingAdmissionPolicyRead(rows...)
	query.sql = billingAccountAdmissionQualifiedPolicySQL
	return query
}

func ordinaryAdmissionOutstandingAggregateRead(owner BillingFinalization, policy BillingAccountAdmissionPolicy, values ...driver.Value) billingAdmissionWireQuery {
	return billingAdmissionWireQuery{
		sql: billingAccountAdmissionOutstandingAggregateSQL,
		args: []driver.Value{int64(owner.UserID), int64(policy.MaxPending + 1), int64(common.MaxQuota),
			owner.RequestID, owner.Source, owner.State, int64(owner.PreConsumed), int64(owner.SourceHeld)},
		columns: []string{"count", "invalid", "distinct", "current", "reserved"}, rows: [][]driver.Value{values},
	}
}

func ordinaryAdmissionQualifiedOutstandingRead(owner BillingFinalization, policy BillingAccountAdmissionPolicy, policyRow []driver.Value, totals ...driver.Value) billingAdmissionWireQuery {
	read := ordinaryAdmissionQualifiedPolicyRead()
	if policyRow != nil {
		read = ordinaryAdmissionQualifiedPolicyRead(policyRow)
	}
	aggregate := ordinaryAdmissionOutstandingAggregateRead(owner, policy, totals...)
	read.sql, read.args = billingAccountAdmissionQualifiedOutstandingSQL, aggregate.args
	read.columns = append(read.columns, aggregate.columns...)
	for i := range read.rows {
		read.rows[i] = append(read.rows[i], totals...)
	}
	return read
}

// These are fake-PG source regressions, not transaction/locking acceptance.
// They deliberately reuse the existing read-only exact-query fake driver.
func TestOrdinaryBillingAdmissionRequiresExactEnabledPolicy(t *testing.T) {
	owner := billingAdmissionSourceOwner()
	for _, tc := range []struct {
		name string
		row  []driver.Value
	}{
		{"missing", nil},
		{"disabled", []driver.Value{int64(7), false, int64(2), int64(16), int64(3)}},
		{"old revision", []driver.Value{int64(7), true, int64(2), int64(16), int64(2)}},
		{"future revision", []driver.Value{int64(7), true, int64(2), int64(16), int64(4)}},
		{"different pending cap", []driver.Value{int64(7), true, int64(3), int64(16), int64(3)}},
		{"different quota cap", []driver.Value{int64(7), true, int64(2), int64(17), int64(3)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policyRead := ordinaryAdmissionQualifiedOutstandingRead(owner, ordinaryAdmissionPolicy(), tc.row,
				int64(1), int64(0), int64(1), int64(1), int64(owner.PreConsumed))
			_, tx := billingAdmissionFakePG(t, policyRead)
			err := checkOrdinaryBillingAccountAdmissionTx(tx, owner, ordinaryAdmissionPolicy())
			require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
			require.NotErrorIs(t, err, ErrBillingAccountAdmissionLimit)
		})
	}
}

func TestOrdinaryBillingAdmissionExactPolicyAndMeasuredCap(t *testing.T) {
	owner := billingAdmissionSourceOwner()
	for _, amount := range []int64{7, 8} {
		_, tx := billingAdmissionFakePG(t,
			ordinaryAdmissionQualifiedOutstandingRead(owner, ordinaryAdmissionPolicy(),
				[]driver.Value{int64(7), true, int64(2), int64(16), int64(3)},
				int64(2), int64(0), int64(2), int64(1), int64(owner.PreConsumed)+amount),
		)
		err := checkOrdinaryBillingAccountAdmissionTx(tx, owner, ordinaryAdmissionPolicy())
		if amount == 7 {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, ErrBillingAccountAdmissionLimit)
			require.NotErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
		}
	}
}

func TestOrdinaryBillingAdmissionFailedVisibilityCannotBecomePolicyAbsence(t *testing.T) {
	query := ordinaryAdmissionQualifiedOutstandingRead(billingAdmissionSourceOwner(), ordinaryAdmissionPolicy(), nil,
		int64(0), int64(0), int64(0), int64(0), int64(0))
	query.rows = nil // The combined qualification WHERE predicate was false.
	_, tx := billingAdmissionFakePG(t, query)
	require.ErrorIs(t, checkOrdinaryBillingAccountAdmissionTx(tx, billingAdmissionSourceOwner(), ordinaryAdmissionPolicy()), ErrBillingAccountAdmissionUnavailable)
}

func TestOrdinaryBillingAdmissionCombinedObservationRejectsMalformedProof(t *testing.T) {
	owner, policy := billingAdmissionSourceOwner(), ordinaryAdmissionPolicy()
	row := []driver.Value{int64(7), true, int64(2), int64(16), int64(3)}
	for _, tc := range []struct {
		name   string
		values []driver.Value
	}{
		{"no current", []driver.Value{int64(1), int64(0), int64(1), int64(0), int64(9)}},
		{"duplicate current", []driver.Value{int64(2), int64(0), int64(2), int64(2), int64(18)}},
		{"duplicate peer", []driver.Value{int64(2), int64(0), int64(1), int64(1), int64(16)}},
		{"bad row outranks cap", []driver.Value{int64(3), int64(1), int64(3), int64(1), int64(100)}},
		{"beyond bounded window", []driver.Value{int64(4), int64(0), int64(4), int64(1), int64(36)}},
		{"current below held proof", []driver.Value{int64(1), int64(0), int64(1), int64(1), int64(8)}},
		{"aggregate overflow", []driver.Value{int64(1), int64(0), int64(1), int64(1), int64(common.MaxQuota) + 1}},
		{"NULL count", []driver.Value{nil, int64(0), int64(1), int64(1), int64(9)}},
		{"NULL invalid count", []driver.Value{int64(1), nil, int64(1), int64(1), int64(9)}},
		{"NULL current", []driver.Value{int64(1), int64(0), int64(1), nil, int64(9)}},
		{"NULL aggregate", []driver.Value{int64(1), int64(0), int64(1), int64(1), nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, tx := billingAdmissionFakePG(t, ordinaryAdmissionQualifiedOutstandingRead(owner, policy, row, tc.values...))
			// Inherited query clauses cannot remove the catalog/RLS/current-owner
			// checks from this one native, parameterized statement.
			tx = tx.Table("shadow").Select("wrong").Where("id = ?", 9).Limit(0)
			err := checkOrdinaryBillingAccountAdmissionTx(tx, owner, policy)
			require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
			require.NotErrorIs(t, err, ErrBillingAccountAdmissionLimit)
		})
	}
	for _, policyRow := range [][]driver.Value{
		{int64(7), true, int64(2), int64(16), int64(3), true},
		{int64(8), true, int64(2), int64(16), int64(3)},
		{int64(7), nil, int64(2), int64(16), int64(3)},
		{nil, false, nil, nil, nil},
	} {
		_, tx := billingAdmissionFakePG(t, ordinaryAdmissionQualifiedOutstandingRead(owner, policy, policyRow,
			int64(1), int64(0), int64(1), int64(1), int64(9)))
		require.ErrorIs(t, checkOrdinaryBillingAccountAdmissionTx(tx, owner, policy), ErrBillingAccountAdmissionUnavailable)
	}
}

func TestOrdinaryBillingAdmissionNoPolicyOrSourceBypass(t *testing.T) {
	owner := billingAdmissionSourceOwner()
	for _, mutate := range []func(*BillingAccountAdmissionPolicy){
		func(p *BillingAccountAdmissionPolicy) { p.Enabled = false },
		func(p *BillingAccountAdmissionPolicy) { p.UserID++ },
		func(p *BillingAccountAdmissionPolicy) { p.Revision = 0 },
		func(p *BillingAccountAdmissionPolicy) { p.MaxPending = 0 },
		func(p *BillingAccountAdmissionPolicy) { p.MaxReservedQuota = 0 },
	} {
		policy := ordinaryAdmissionPolicy()
		mutate(&policy)
		_, tx := billingAdmissionFakePG(t)
		require.ErrorIs(t, checkOrdinaryBillingAccountAdmissionTx(tx, owner, policy), ErrBillingAccountAdmissionUnavailable)
	}
	_, tx := billingAdmissionFakePG(t)
	owner.Source = "subscription"
	require.ErrorIs(t, checkOrdinaryBillingAccountAdmissionTx(tx, owner, ordinaryAdmissionPolicy()), ErrBillingAccountAdmissionUnavailable)
}

func TestOrdinaryBillingAdmissionSelectedEntryRejectsBeforeCallback(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*BillingFinalization, *BillingAccountAdmissionPolicy, *int)
	}{
		{"disabled policy", func(_ *BillingFinalization, p *BillingAccountAdmissionPolicy, _ *int) { p.Enabled = false }},
		{"foreign policy", func(_ *BillingFinalization, p *BillingAccountAdmissionPolicy, _ *int) { p.UserID++ }},
		{"subscription", func(a *BillingFinalization, _ *BillingAccountAdmissionPolicy, _ *int) { a.Source = "subscription" }},
		{"custom source", func(a *BillingFinalization, _ *BillingAccountAdmissionPolicy, _ *int) { a.Source = "custom" }},
		{"missing original key", func(a *BillingFinalization, _ *BillingAccountAdmissionPolicy, _ *int) { a.TokenID = 0 }},
		{"missing fingerprint", func(a *BillingFinalization, _ *BillingAccountAdmissionPolicy, _ *int) { a.TokenFingerprint = "" }},
		{"trust zero", func(_ *BillingFinalization, _ *BillingAccountAdmissionPolicy, target *int) { *target = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authorization := BillingFinalization{RequestID: "ordinary-admission", UserID: 7, Source: "wallet", TokenID: 3, TokenFingerprint: BillingTokenFingerprint("synthetic-key")}
			policy, target := ordinaryAdmissionPolicy(), 9
			tc.edit(&authorization, &policy, &target)
			called := false
			_, attempt, err := ReserveBillingFinalizationWithAccountAdmission(context.Background(), authorization, nil, target, policy,
				func(*gorm.DB, *BillingFinalization) error { called = true; return nil })
			require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
			require.False(t, called)
			require.False(t, attempt.Applied)
			require.False(t, attempt.FreshInitialPrepared)
		})
	}
}

func withOrdinaryAdmissionTestMain(t *testing.T, db *gorm.DB) {
	t.Helper()
	previousType, previousDB := common.MainDatabaseType(), DB
	t.Cleanup(func() {
		common.SetMainDatabaseType(previousType)
		DB = previousDB
	})
	common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
	DB = db
}

func TestOrdinaryBillingAdmissionBindsMainOpenerAndDefaultModelNames(t *testing.T) {
	pool := &sql.DB{}
	root := &gorm.DB{
		Config:    &gorm.Config{ConnPool: pool, Dialector: postgres.New(postgres.Config{}), NamingStrategy: schema.NamingStrategy{}},
		Statement: &gorm.Statement{ConnPool: pool, Context: context.Background()},
	}
	withOrdinaryAdmissionTestMain(t, root)
	require.Same(t, pool, ordinaryBillingAdmissionOpenerPool(root, root))
	for _, naming := range []schema.NamingStrategy{
		{TablePrefix: "other_"}, {SingularTable: true}, {NoLowerCase: true},
		{NameReplacer: strings.NewReplacer("Billing", "Other")},
	} {
		root.NamingStrategy = naming
		require.Nil(t, ordinaryBillingAdmissionOpenerPool(root, root))
	}
	root.NamingStrategy = schema.NamingStrategy{}
	foreignConfig := *root.Config
	foreignConfig.ConnPool = &sql.DB{}
	foreignOpener := &gorm.DB{Config: &foreignConfig, Statement: root.Statement}
	require.Nil(t, ordinaryBillingAdmissionOpenerPool(root, foreignOpener))
	foreignRoot := &gorm.DB{Config: root.Config, Statement: root.Statement}
	require.Nil(t, ordinaryBillingAdmissionOpenerPool(foreignRoot, root))

	root.Statement.ConnPool = &sql.Tx{}
	require.Nil(t, ordinaryBillingAdmissionOpenerPool(root, root), "cannot acknowledge a savepoint")
	root.Statement.ConnPool = pool
	require.ErrorIs(t, qualifyOrdinaryBillingAdmissionWriterTx(root, root, pool), ErrBillingAccountAdmissionUnavailable)
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	require.Nil(t, ordinaryBillingAdmissionOpenerPool(root, root), "require real PostgreSQL locking mode")
}

func TestOrdinaryBillingAdmissionShadowedSessionRefusedBeforeOwnerMutation(t *testing.T) {
	// The fake rejects any unexpected query/write. A real PG18.6 fixture must
	// separately create conflicting temp/non-public tables and show false.
	db, _ := billingAdmissionFakePG(t, billingAdmissionWireQuery{
		sql: ordinaryBillingAdmissionSessionSQL, columns: []string{"qualified"}, rows: [][]driver.Value{{false}},
	})
	withOrdinaryAdmissionTestMain(t, db)
	auth := BillingFinalization{RequestID: "ordinary-shadowed-session", UserID: 7, Source: "wallet", TokenID: 3, TokenFingerprint: BillingTokenFingerprint("synthetic-key")}
	called := false
	_, attempt, err := ReserveBillingFinalizationWithAccountAdmission(t.Context(), auth, nil, 9, ordinaryAdmissionPolicy(),
		func(*gorm.DB, *BillingFinalization) error {
			called = true
			return nil
		})
	require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
	require.NotErrorIs(t, err, ErrBillingAccountAdmissionLimit)
	require.False(t, called)
	require.False(t, attempt.Applied)
	require.False(t, attempt.FreshInitialPrepared)
}

func TestOrdinaryBillingAdmissionCannotCombineLegacyReadback(t *testing.T) {
	// Internal defense in depth: the public selected API already has no
	// inspect argument. Mixed mode must fail even with valid policy and input.
	auth := BillingFinalization{RequestID: "ordinary-no-inspect", UserID: 7, Source: "wallet", TokenID: 3, TokenFingerprint: BillingTokenFingerprint("synthetic-key")}
	policy := ordinaryAdmissionPolicy()
	applyCalled := false
	apply := func(*gorm.DB, *BillingFinalization) error {
		applyCalled = true
		return nil
	}
	inspectCalled := false
	inspect := func(*gorm.DB, BillingFinalization) error {
		inspectCalled = true
		return nil
	}
	for _, read := range []func(*gorm.DB, BillingFinalization) error{nil, inspect} {
		_, attempt, err := reserveBillingFinalizationWithAdmission(t.Context(), auth, nil, 9, apply, nil, &policy, nil, read)
		require.ErrorIs(t, err, ErrBillingAccountAdmissionUnavailable)
		require.False(t, attempt.Applied)
		require.False(t, attempt.FreshInitialPrepared)
	}
	require.False(t, applyCalled)
	require.False(t, inspectCalled)
}
