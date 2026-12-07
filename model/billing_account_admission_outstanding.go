package model

import (
	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// The policy LIMIT applies after request-ID ordering and before validation.
// First take at most the absolute policy ceiling plus its overflow row. This
// fixed inner LIMIT is deliberately independent of prepared-statement values:
// a generic plan must cost the complete bounded account set, rather than price
// an unknown small LIMIT against the ordered primary key and scan old terminal
// history. The second bound still returns exactly max_pending+1 ordered rows.
// 4097 is billingAccountAdmissionMaxPending+1; both bounds precede validation.
// The operational user-only index narrows the account's open rows; the query
// still supplies its own ordering. Every returned row is checked, including the
// overflow row. Invalid data takes precedence over a policy refusal: an early
// quota/count excess must not hide a later malformed owner in the bounded set.
// Missing exact-current evidence (including truncation after the bounded set)
// is also unavailable, rather than a verified count/quota refusal.
//
// The explicit trim set is Go unicode.White_Space, as used by strings.TrimSpace.
// PostgreSQL's default btrim and locale-sensitive regular expressions differ.
// All textual equality and distinctness use C, independent of column collation;
// request-ID ordering retains its existing collation and exact identity checks.
// Materialize only the bounded checked rows so each validity expression is
// evaluated once before the aggregate consumes it.
const billingAccountAdmissionOutstandingAggregateSQL = `WITH account_ceiling AS MATERIALIZED (
 SELECT request_id, user_id, source, state, pre_consumed, source_held
 FROM public.billing_finalizations
 WHERE user_id = $1 AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'settled'
  AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'refunded'
 ORDER BY request_id LIMIT 4097
), bounded AS MATERIALIZED (
 SELECT request_id, user_id, source, state, pre_consumed, source_held
 FROM account_ceiling
 ORDER BY request_id LIMIT $2
), checked AS MATERIALIZED (
 SELECT *, (
  request_id IS NOT NULL AND pg_catalog.octet_length(request_id) BETWEEN 1 AND 64
  AND request_id COLLATE pg_catalog."C" = pg_catalog.btrim(request_id,
   U&'\0009\000A\000B\000C\000D\0020\0085\00A0\1680\2000\2001\2002\2003\2004\2005\2006\2007\2008\2009\200A\2028\2029\202F\205F\3000') COLLATE pg_catalog."C"
  AND user_id IS NOT NULL AND user_id = $1
  AND source IS NOT NULL AND source COLLATE pg_catalog."C" = 'wallet'
  AND state IS NOT NULL AND state COLLATE pg_catalog."C" IN
   ('held_v2','delivery_unknown_v2','settlement_review_v2','refund_ready_v2','refund_review_v2')
  AND pre_consumed IS NOT NULL AND pre_consumed BETWEEN 0 AND $3
  AND source_held IS NOT NULL AND source_held BETWEEN 0 AND $3
 ) AS valid
 FROM bounded
)
SELECT pg_catalog.count(*), pg_catalog.count(*) FILTER (WHERE valid IS NOT TRUE),
 pg_catalog.count(DISTINCT request_id COLLATE pg_catalog."C"),
 pg_catalog.count(*) FILTER (WHERE request_id COLLATE pg_catalog."C" = $4 COLLATE pg_catalog."C"
  AND user_id = $1 AND source COLLATE pg_catalog."C" = $5 COLLATE pg_catalog."C"
  AND state COLLATE pg_catalog."C" = $6 COLLATE pg_catalog."C" AND pre_consumed = $7 AND source_held = $8),
 COALESCE(pg_catalog.sum(CASE WHEN valid THEN GREATEST(pre_consumed,source_held) ELSE 0::bigint END),0)::bigint
FROM checked`

// Both fixed reads retain their original projections and predicates. Their
// outer join executes in one fresh READ COMMITTED statement under the original
// financial-user lock. No qualification or expected policy is cached: an empty
// qualification result, hidden/missing policy, or malformed aggregate refuses.
// The aggregate keeps its own max_pending+1 bound even for an invalid policy.
const billingAccountAdmissionQualifiedOutstandingSQL = `SELECT policy.*, outstanding.*
FROM (` + billingAccountAdmissionQualifiedPolicySQL + `) AS policy
CROSS JOIN (` + billingAccountAdmissionOutstandingAggregateSQL + `) AS outstanding`

type billingAccountAdmissionOutstandingTotals struct {
	count, invalid, distinct, current, reserved int64
}

func (t *billingAccountAdmissionOutstandingTotals) scanTargets() []any {
	return []any{&t.count, &t.invalid, &t.distinct, &t.current, &t.reserved}
}

func billingAccountAdmissionOutstandingArguments(owner BillingFinalization, policy BillingAccountAdmissionPolicy) []any {
	return []any{owner.UserID, policy.MaxPending + 1, common.MaxQuota, owner.RequestID, owner.Source,
		owner.State, owner.PreConsumed, owner.SourceHeld}
}

func (t billingAccountAdmissionOutstandingTotals) check(owner BillingFinalization, policy BillingAccountAdmissionPolicy) error {
	// Each valid row is bounded by MaxQuota before the bigint result is formed;
	// (4096+1)*MaxQuota fits int64 even when the account cap is already exceeded.
	if t.count < 1 || t.count > int64(policy.MaxPending)+1 ||
		t.invalid != 0 || t.distinct != t.count || t.current != 1 ||
		t.reserved < int64(max(owner.PreConsumed, owner.SourceHeld)) || t.reserved > t.count*int64(common.MaxQuota) {
		return errBillingAccountAdmissionUnqualified
	}
	if t.count > int64(policy.MaxPending) || t.reserved > policy.MaxReservedQuota {
		return ErrBillingAccountAdmissionLimit
	}
	return nil
}

// This is the final selected-writer observation, including no-growth readback.
// The caller already holds its epoch, owner and original financial-user locks;
// positive callbacks additionally retain their pre-check and post-callback
// native-session qualification before arriving here.
func checkBillingAccountAdmissionQualifiedOutstandingTx(tx *gorm.DB, owner BillingFinalization, expected BillingAccountAdmissionPolicy) error {
	native, err := billingAccountAdmissionNativeTx(tx)
	if err != nil || !expected.validForUser(owner.UserID) || owner.State != BillingHeld ||
		owner.Source != "wallet" || owner.validate() != nil {
		return errBillingAccountAdmissionUnqualified
	}
	ctx := tx.Statement.Context
	args, err := billingAdmissionQueryArguments(tx, native, billingAccountAdmissionQualifiedOutstandingSQL,
		billingAccountAdmissionOutstandingArguments(owner, expected)...)
	if err != nil {
		return err
	}
	var totals billingAccountAdmissionOutstandingTotals
	observed, err := scanBillingAccountAdmissionPolicyRow(ctx,
		native.QueryRowContext(ctx, billingAccountAdmissionQualifiedOutstandingSQL, args...), owner.UserID, totals.scanTargets()...)
	if err != nil || observed.state != billingAdmissionPolicyEnabledRecorded || ctx.Err() != nil {
		return errBillingAccountAdmissionUnqualified
	}
	policy, valid := observed.validatedPolicy()
	if !valid || policy != expected {
		return errBillingAccountAdmissionUnqualified
	}
	return totals.check(owner, policy)
}

// Called only after policy, native session, visibility and the original held
// receipt have been qualified under the original financial-user lock. Returning
// one aggregate avoids transferring/allocating hundreds of rows while that lock
// is held; it does not cache or replace any of those authorization observations.
func checkBillingAccountAdmissionOutstandingTx(tx *gorm.DB, owner BillingFinalization, policy BillingAccountAdmissionPolicy) error {
	native, err := billingAccountAdmissionNativeTx(tx)
	if err != nil || !policy.validForUser(owner.UserID) || owner.State != BillingHeld ||
		owner.Source != "wallet" || owner.validate() != nil {
		return errBillingAccountAdmissionUnqualified
	}
	var totals billingAccountAdmissionOutstandingTotals
	ctx := tx.Statement.Context
	err = native.QueryRowContext(ctx, billingAccountAdmissionOutstandingAggregateSQL,
		billingAccountAdmissionOutstandingArguments(owner, policy)...).Scan(totals.scanTargets()...)
	if err != nil || ctx.Err() != nil {
		return errBillingAccountAdmissionUnqualified
	}
	return totals.check(owner, policy)
}
