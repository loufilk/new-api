package model

import (
	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// The LIMIT applies before validation/aggregation, using the same ordering as
// the operational covering index. Every returned row is checked, including the
// overflow row. Invalid data takes precedence over a policy refusal: an early
// quota/count excess must not hide a later malformed owner in the bounded set.
// Missing exact-current evidence (including truncation after the bounded set)
// is also unavailable, rather than a verified count/quota refusal.
//
// The explicit trim set is Go unicode.White_Space, as used by strings.TrimSpace.
// PostgreSQL's default btrim and locale-sensitive regular expressions differ.
// All textual equality and distinctness use C, independent of column collation;
// the outer index order need not change to obtain byte-exact owner identity.
const billingAccountAdmissionOutstandingAggregateSQL = `WITH bounded AS MATERIALIZED (
 SELECT request_id, user_id, source, state, pre_consumed, source_held
 FROM public.billing_finalizations
 WHERE user_id = $1 AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'settled'
  AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'refunded'
 ORDER BY request_id LIMIT $2
), checked AS (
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
	var count, invalid, distinct, current, reserved int64
	ctx := tx.Statement.Context
	err = native.QueryRowContext(ctx, billingAccountAdmissionOutstandingAggregateSQL,
		owner.UserID, policy.MaxPending+1, common.MaxQuota, owner.RequestID, owner.Source,
		owner.State, owner.PreConsumed, owner.SourceHeld).Scan(&count, &invalid, &distinct, &current, &reserved)
	// Each valid row is bounded by MaxQuota before the bigint result is formed;
	// (4096+1)*MaxQuota fits int64 even when the account cap is already exceeded.
	if err != nil || ctx.Err() != nil || count < 1 || count > int64(policy.MaxPending)+1 ||
		invalid != 0 || distinct != count || current != 1 ||
		reserved < int64(max(owner.PreConsumed, owner.SourceHeld)) || reserved > count*int64(common.MaxQuota) {
		return errBillingAccountAdmissionUnqualified
	}
	if count > int64(policy.MaxPending) || reserved > policy.MaxReservedQuota {
		return ErrBillingAccountAdmissionLimit
	}
	return nil
}
