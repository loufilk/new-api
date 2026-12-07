package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const billingAccountAdmissionMaxPending = 4096

var (
	// ErrBillingAccountAdmissionLimit is a verified policy refusal before COMMIT
	// and upstream dispatch. An eligible caller may map only this error to 429;
	// schema, connection and visibility failures are not a quota-limit signal.
	ErrBillingAccountAdmissionLimit = errors.New("outstanding reservation policy limit exceeded")
	// Unavailable is not a balance shortage and must never authorize another
	// funding source or an unguarded reservation retry.
	ErrBillingAccountAdmissionUnavailable = errors.New("outstanding reservation policy cannot be verified")
	errBillingAccountAdmissionUnqualified = ErrBillingAccountAdmissionUnavailable
)

// BillingAccountAdmissionPolicy is manually provisioned for selected isolated
// writers. It is not registered for migration or exposed to a production API.
// Quota measures already reserved units, not maximum eventual charges.
type BillingAccountAdmissionPolicy struct {
	UserID           int
	Enabled          bool
	MaxPending       int
	MaxReservedQuota int64
	Revision         int64
}

func (p BillingAccountAdmissionPolicy) validForUser(userID int) bool {
	return userID > 0 && p.UserID == userID && p.Enabled && p.MaxPending > 0 &&
		p.MaxPending <= billingAccountAdmissionMaxPending && p.MaxReservedQuota > 0 &&
		p.MaxReservedQuota <= int64(common.MaxQuota) && p.Revision > 0
}

// Anchor one row so active policy-table RLS cannot turn an invisible enabled
// policy into a missing/disabled policy. True absence still costs one read.
const billingAccountAdmissionPolicyQueryPrefix = `SELECT p.user_id, p.enabled, p.max_pending, p.max_reserved_quota, p.revision,
 pg_catalog.row_security_active('public.billing_account_admission_policies'::pg_catalog.regclass)
FROM (SELECT 1) AS anchor
LEFT JOIN public.billing_account_admission_policies AS p ON p.user_id = `

const billingAccountAdmissionPolicySQL = billingAccountAdmissionPolicyQueryPrefix + "?"

const billingAccountAdmissionIsolationSQL = `SELECT pg_catalog.current_setting('transaction_isolation'),
 pg_catalog.current_setting('transaction_read_only'),
 pg_catalog.row_security_active('public.billing_finalizations'::pg_catalog.regclass)`

// This predicate deliberately retains unfamiliar/nonterminal rows. They must
// fail closed, not disappear from the measured account's outstanding balance.
// Keep the operational partial covering index predicate identical.
const billingAccountAdmissionOutstandingSQL = `SELECT request_id, user_id, source, state, pre_consumed, source_held
FROM public.billing_finalizations
WHERE user_id = ? AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'settled'
 AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'refunded'
ORDER BY request_id LIMIT ?`

type billingAccountOutstandingHold struct {
	RequestID               string
	UserID                  int
	Source, State           string
	PreConsumed, SourceHeld int64
}

// checkBillingAccountAdmissionTx evaluates the policy for a qualified caller.
// The caller must hold the original financial-user row lock and have written the
// pending HELD owner (new or increased) in this same native PG transaction.
// Never acquire/reorder a lock here. A refusal must abort the outer transaction;
// no amount is separately frozen, released, adjusted or copied to another owner.
// The initial successful no-op read when policy is missing/disabled is deliberate.
// Read committed is required once enabled: an older snapshot after waiting for
// the user lock could miss a concurrent committed reservation for another Key.
func checkBillingAccountAdmissionTx(tx *gorm.DB, owner BillingFinalization) error {
	return checkBillingAccountAdmissionWithPolicyTx(tx, owner, nil)
}

// A non-nil expected policy is a caller's immutable selection, not authority to
// change a database policy. Missing, disabled, changed or invisible policy is
// unavailable. Only the original legacy/scoped reader retains its nil behavior.
func checkBillingAccountAdmissionWithPolicyTx(tx *gorm.DB, owner BillingFinalization, expected *BillingAccountAdmissionPolicy) error {
	if expected != nil && (!expected.validForUser(owner.UserID) || owner.Source != "wallet") {
		return errBillingAccountAdmissionUnqualified
	}
	if tx == nil || tx.Config == nil || tx.Statement == nil || tx.Statement.Context == nil ||
		tx.Statement.Context.Err() != nil || tx.Statement.ConnPool == nil || tx.Dialector == nil ||
		tx.Dialector.Name() != "postgres" || tx.Error != nil || tx.DryRun || owner.UserID <= 0 {
		return errBillingAccountAdmissionUnqualified
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return errBillingAccountAdmissionUnqualified
	}
	read := func() *gorm.DB {
		return tx.Session(&gorm.Session{NewDB: true, Logger: logger.Discard})
	}
	var observed billingAdmissionPolicyRow
	var err error
	if expected != nil {
		observed, err = readBillingAccountAdmissionQualifiedPolicyTx(tx, owner.UserID)
	} else {
		observed, err = scanBillingAccountAdmissionPolicyRow(tx.Statement.Context,
			read().Raw(billingAccountAdmissionPolicySQL, owner.UserID).Row(), owner.UserID)
	}
	if err != nil {
		return err
	}
	if observed.state != billingAdmissionPolicyEnabledRecorded {
		if expected != nil {
			return errBillingAccountAdmissionUnqualified
		}
		return nil
	}
	policy, valid := observed.validatedPolicy()
	if !valid || (expected != nil && policy != *expected) ||
		owner.State != BillingHeld || owner.Source != "wallet" || owner.validate() != nil {
		return errBillingAccountAdmissionUnqualified
	}
	if expected == nil {
		var isolation, readOnly string
		var activeRLS bool
		row := read().Raw(billingAccountAdmissionIsolationSQL).Row()
		if row == nil || row.Scan(&isolation, &readOnly, &activeRLS) != nil || isolation != "read committed" || readOnly != "off" || activeRLS {
			return errBillingAccountAdmissionUnqualified
		}
	} else {
		return checkBillingAccountAdmissionOutstandingTx(tx, owner, policy)
	}
	rows, err := read().Raw(billingAccountAdmissionOutstandingSQL, owner.UserID, policy.MaxPending+1).Rows()
	if err != nil || rows == nil {
		return errBillingAccountAdmissionUnqualified
	}
	defer rows.Close()
	evaluation := billingAccountAdmissionEvaluation{
		policy: policy,
		current: billingAccountOutstandingHold{
			RequestID: owner.RequestID, UserID: owner.UserID, Source: owner.Source, State: owner.State,
			PreConsumed: int64(owner.PreConsumed), SourceHeld: int64(owner.SourceHeld),
		},
		seen: make(map[string]struct{}),
	}
	for rows.Next() {
		var observed billingAccountOutstandingHold
		if err := rows.Scan(&observed.RequestID, &observed.UserID, &observed.Source, &observed.State, &observed.PreConsumed, &observed.SourceHeld); err != nil {
			return errBillingAccountAdmissionUnqualified
		}
		if err := evaluation.observe(observed); err != nil {
			return err
		}
	}
	if rows.Err() != nil || rows.Close() != nil || tx.Statement.Context.Err() != nil || !evaluation.seenCurrent {
		return errBillingAccountAdmissionUnqualified
	}
	return nil
}

type billingAccountAdmissionEvaluation struct {
	policy      BillingAccountAdmissionPolicy
	current     billingAccountOutstandingHold
	seen        map[string]struct{}
	seenCurrent bool
	reserved    int64
}

func (e *billingAccountAdmissionEvaluation) observe(hold billingAccountOutstandingHold) error {
	if hold.RequestID == "" || len(hold.RequestID) > 64 || strings.TrimSpace(hold.RequestID) != hold.RequestID ||
		hold.UserID != e.policy.UserID || hold.Source != "wallet" || hold.PreConsumed < 0 || hold.SourceHeld < 0 ||
		hold.PreConsumed > int64(common.MaxQuota) || hold.SourceHeld > int64(common.MaxQuota) {
		return errBillingAccountAdmissionUnqualified
	}
	switch hold.State {
	case BillingHeld, BillingDeliveryUnknown, BillingSettlementReview, BillingRefundReady, BillingRefundReview:
	default:
		return errBillingAccountAdmissionUnqualified
	}
	if _, duplicate := e.seen[hold.RequestID]; duplicate {
		return errBillingAccountAdmissionUnqualified
	}
	if hold.RequestID == e.current.RequestID {
		if hold != e.current {
			return errBillingAccountAdmissionUnqualified
		}
		e.seenCurrent = true
	}
	// Zero-unit existing holds still occupy a position. If older receipts show
	// different source and preconsumed totals, never count the smaller amount.
	if len(e.seen) >= e.policy.MaxPending {
		return ErrBillingAccountAdmissionLimit
	}
	amount := max(hold.SourceHeld, hold.PreConsumed)
	if amount > e.policy.MaxReservedQuota-e.reserved {
		return ErrBillingAccountAdmissionLimit
	}
	e.reserved += amount
	e.seen[hold.RequestID] = struct{}{}
	return nil
}
