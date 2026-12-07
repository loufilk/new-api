package model

import (
	"context"
	"database/sql"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// billingAccountAdmissionPolicyObservationState describes a committed policy
// row observation, never request admission, nonmembership, or an epoch.
type billingAccountAdmissionPolicyObservationState uint8

const (
	billingAdmissionPolicyUnobserved billingAccountAdmissionPolicyObservationState = iota
	billingAdmissionPolicyAbsent
	billingAdmissionPolicyDisabled
	billingAdmissionPolicyEnabledRecorded
)

// billingAccountAdmissionPolicyObservation intentionally omits any policy
// usable by the reservation session. EnabledRecorded does not permit dispatch;
// Absent and Disabled do not authorize unguarded billing after enrollment.
type billingAccountAdmissionPolicyObservation struct {
	State    billingAccountAdmissionPolicyObservationState
	Revision int64
}

type billingAdmissionPolicyRow struct {
	state          billingAccountAdmissionPolicyObservationState
	userID         int
	pending, quota int64
	revision       int64
}

// One anchored read and one parser are shared by the staged writer and the
// independent observer. Keep legacy missing/disabled behavior in the caller,
// not in this parser. A nullable view, wrong account, or invisible row is not
// evidence of absence.
func scanBillingAccountAdmissionPolicyRow(ctx context.Context, row *sql.Row, userID int, additional ...any) (billingAdmissionPolicyRow, error) {
	var user, pending, quota, revision sql.NullInt64
	var enabled sql.NullBool
	var rls bool
	// A selected writer may append aggregate columns from the same statement.
	// Keep the policy's original six-column NULL/identity/RLS interpretation in
	// this one parser; aggregate values cannot turn an absent row into authority.
	destinations := append([]any{&user, &enabled, &pending, &quota, &revision, &rls}, additional...)
	if ctx == nil || ctx.Err() != nil || userID <= 0 || row == nil ||
		row.Scan(destinations...) != nil || rls || ctx.Err() != nil {
		return billingAdmissionPolicyRow{}, ErrBillingAccountAdmissionUnavailable
	}
	if !user.Valid {
		if enabled.Valid || pending.Valid || quota.Valid || revision.Valid {
			return billingAdmissionPolicyRow{}, ErrBillingAccountAdmissionUnavailable
		}
		return billingAdmissionPolicyRow{state: billingAdmissionPolicyAbsent}, nil
	}
	if user.Int64 != int64(userID) || !enabled.Valid || !pending.Valid || !quota.Valid || !revision.Valid {
		return billingAdmissionPolicyRow{}, ErrBillingAccountAdmissionUnavailable
	}
	state := billingAdmissionPolicyDisabled
	if enabled.Bool {
		state = billingAdmissionPolicyEnabledRecorded
	}
	return billingAdmissionPolicyRow{
		state: state, userID: userID, pending: pending.Int64, quota: quota.Int64, revision: revision.Int64,
	}, nil
}

func (r billingAdmissionPolicyRow) validatedPolicy() (BillingAccountAdmissionPolicy, bool) {
	if (r.state != billingAdmissionPolicyDisabled && r.state != billingAdmissionPolicyEnabledRecorded) ||
		r.userID <= 0 || r.pending <= 0 || r.pending > billingAccountAdmissionMaxPending ||
		r.quota <= 0 || r.quota > int64(common.MaxQuota) || r.revision <= 0 {
		return BillingAccountAdmissionPolicy{}, false
	}
	return BillingAccountAdmissionPolicy{UserID: r.userID,
		Enabled: r.state == billingAdmissionPolicyEnabledRecorded, MaxPending: int(r.pending),
		MaxReservedQuota: r.quota, Revision: r.revision}, true
}

const ordinaryBillingAdmissionPolicyObserverSessionSQL = `SELECT
 pg_catalog.current_schemas(true) OPERATOR(pg_catalog.=) ARRAY['pg_catalog','public']::pg_catalog.name[]
 AND current_user OPERATOR(pg_catalog.=) session_user
 AND pg_catalog.current_setting('transaction_isolation') OPERATOR(pg_catalog.=) 'repeatable read'
 AND pg_catalog.current_setting('transaction_read_only') OPERATOR(pg_catalog.=) 'on'
 AND NOT pg_catalog.pg_is_in_recovery()`

// observeBillingAccountAdmissionPolicy uses the configured native primary
// PostgreSQL root. A fixed read-only transaction makes the catalog/row checks
// coherent; a failed read/commit returns no observation. This is an explicit
// observation operation, not a request hook, installer, cache, or policy issuer.
// The caller must already have authorized access to the synthetic account ID.
func observeBillingAccountAdmissionPolicy(ctx context.Context, userID int) (billingAccountAdmissionPolicyObservation, error) {
	refuse := func() (billingAccountAdmissionPolicyObservation, error) {
		return billingAccountAdmissionPolicyObservation{}, ErrBillingAccountAdmissionUnavailable
	}
	if ctx == nil || ctx.Err() != nil || userID <= 0 {
		return refuse()
	}
	main := DB
	pool := ordinaryBillingAdmissionMainPool(main)
	if pool == nil {
		return refuse()
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	tx, err := pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return refuse()
	}
	defer tx.Rollback()
	if !billingAdmissionObservedPredicate(tx.QueryRowContext(ctx, ordinaryBillingAdmissionPolicyObserverSessionSQL)) ||
		!billingAdmissionObservedPredicate(tx.QueryRowContext(ctx, billingAccountAdmissionCatalogSQL)) {
		return refuse()
	}
	row, err := scanBillingAccountAdmissionPolicyRow(ctx,
		tx.QueryRowContext(ctx, billingAccountAdmissionPolicyQueryPrefix+"$1", userID), userID)
	if err != nil {
		return refuse()
	}
	observation := billingAccountAdmissionPolicyObservation{State: row.state}
	if row.state != billingAdmissionPolicyAbsent {
		policy, valid := row.validatedPolicy()
		if !valid {
			return refuse()
		}
		observation.Revision = policy.Revision
	}
	if DB != main || ordinaryBillingAdmissionMainPool(main) != pool || ctx.Err() != nil ||
		tx.Commit() != nil || ctx.Err() != nil ||
		DB != main || ordinaryBillingAdmissionMainPool(main) != pool {
		return refuse()
	}
	return observation, nil
}

func billingAdmissionObservedPredicate(row *sql.Row) bool {
	var qualified bool
	return row != nil && row.Scan(&qualified) == nil && qualified
}
