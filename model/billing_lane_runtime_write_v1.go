package model

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// The live Store has already qualified and locked this original owner and
// grant in its native outer transaction. RETURNING is the dependency between
// these writes; no sibling CTE rereads a table to observe another CTE's update.
// The original deferred usage/owner constraints still run at outer COMMIT.
func observeFundedLaneV1OwnerTx(tx *gorm.DB, ref PaidLaneV1OwnerRef, beforeState, nextState string, evidence billingLaneV1UsageEvidence, actual int) error {
	var evidenceCount, ownerCount int64
	err := tx.Session(&gorm.Session{NewDB: true}).Raw(`
WITH usage_evidence AS (
 INSERT INTO public.billing_lane_usage_evidence_v1
  (request_id,proof_kind,quote_digest,outbound_digest,terminal_response_digest,
   prompt_tokens,completion_tokens,total_tokens,reserved_quota,rounded_quota_decimal,review_reason)
 VALUES (?,?,?,?,?,?,?,?,?,?,?)
 RETURNING request_id
), observed_owner AS (
 UPDATE public.billing_finalizations AS o
 SET state=?,actual_quota=?,updated_at=floor(extract(epoch FROM clock_timestamp()))::bigint
 FROM usage_evidence AS e
 WHERE o.request_id=e.request_id AND o.request_id=? AND o.source=? AND o.state=? AND o.actual_quota=0
  AND o.lane_id_v1=? AND o.lane_epoch_v1=? AND o.lane_generation_v1=?
 RETURNING o.request_id
)
SELECT (SELECT pg_catalog.count(*) FROM usage_evidence),
       (SELECT pg_catalog.count(*) FROM observed_owner)`,
		evidence.RequestID, evidence.ProofKind, evidence.QuoteDigest, evidence.OutboundDigest, evidence.TerminalResponseDigest,
		evidence.PromptTokens, evidence.CompletionTokens, evidence.TotalTokens, evidence.ReservedQuota, evidence.RoundedQuotaDecimal, evidence.ReviewReason,
		nextState, actual, ref.RequestID, billingLaneV1Source, beforeState, ref.LaneID, ref.Epoch, ref.Generation).
		Row().Scan(&evidenceCount, &ownerCount)
	if err != nil {
		return err
	}
	if evidenceCount != 1 || ownerCount != 1 {
		return errBillingLaneV1Plan
	}
	return nil
}

// The settlement event INSERT and grant CAS remain earlier, separate statements:
// their triggers require the original pre-state and the new grant snapshot.
// This tail only finalizes that owner and its mandatory reporting records.
// It is called for a fresh live settlement; replay keeps its original readback
// and never recreates a statistics/display job already consumed by a worker.
func settleFundedLaneV1OwnerTx(tx *gorm.DB, ref PaidLaneV1OwnerRef, owner billingLaneV1Owner) error {
	if owner.Source != billingLaneV1Source || owner.State != "lane_settled_v1" || owner.ActualQuota < 1 || owner.ActualQuota > common.MaxQuota {
		return errBillingLaneV1Owner
	}
	if tx == nil || !billingLaneV1ID.MatchString(owner.RequestID) {
		return ErrFundedLaneV1Unavailable
	}
	now := time.Now().Unix()
	event := BillingProjectionEvent{RequestID: owner.RequestID, UserID: owner.UserID, TokenID: owner.TokenID,
		Source: billingLaneV1Source, ActualQuota: int64(owner.ActualQuota), SettledAt: now, Version: 1, CreatedAt: now}
	event.PayloadHash = billingProjectionHash(event)
	logNow := time.Now().Unix()
	job := fundedLaneLogPending{RequestID: owner.RequestID, NextRetryAt: logNow + 2, CreatedAt: logNow, UpdatedAt: logNow}
	var ownerCount, outboxCount, statisticsCount, logCount int64
	err := tx.Session(&gorm.Session{NewDB: true}).Raw(`
WITH settled_owner AS (
 UPDATE public.billing_finalizations AS o
 SET state=?,updated_at=floor(extract(epoch FROM clock_timestamp()))::bigint
 WHERE o.request_id=? AND o.source=? AND o.state='lane_observed_v1' AND o.actual_quota=?
  AND o.lane_id_v1=? AND o.lane_epoch_v1=? AND o.lane_generation_v1=?
 RETURNING o.request_id,o.user_id,o.token_id,o.source,o.actual_quota
), projection_event AS (
 INSERT INTO public.billing_projection_events
  (request_id,user_id,token_id,source,actual_quota,settled_at,version,payload_hash,delivered_at,created_at)
 SELECT o.request_id,o.user_id,o.token_id,o.source,o.actual_quota,?,?,?,?,?
 FROM settled_owner AS o
 ON CONFLICT (request_id) DO NOTHING
 RETURNING request_id
), statistics_pending AS (
 INSERT INTO public.billing_lane_projection_pending_v1(request_id)
 SELECT request_id FROM projection_event
 RETURNING request_id
), log_pending AS (
 INSERT INTO public.billing_lane_log_pending_v1
  (request_id,next_retry_at,attempts,last_error_code,created_at,updated_at)
 SELECT request_id,?,?,?,?,? FROM statistics_pending
 ON CONFLICT (request_id) DO NOTHING
 RETURNING request_id
)
SELECT (SELECT pg_catalog.count(*) FROM settled_owner),
       (SELECT pg_catalog.count(*) FROM projection_event),
       (SELECT pg_catalog.count(*) FROM statistics_pending),
       (SELECT pg_catalog.count(*) FROM log_pending)`,
		owner.State, ref.RequestID, billingLaneV1Source, owner.ActualQuota, ref.LaneID, ref.Epoch, ref.Generation,
		event.SettledAt, event.Version, event.PayloadHash, event.DeliveredAt, event.CreatedAt,
		job.NextRetryAt, job.Attempts, job.LastErrorCode, job.CreatedAt, job.UpdatedAt).
		Row().Scan(&ownerCount, &outboxCount, &statisticsCount, &logCount)
	if err != nil {
		return err
	}
	if ownerCount != 1 {
		return errBillingLaneV1Plan
	}
	if outboxCount != 1 {
		return errBillingLaneV1Owner
	}
	if statisticsCount != 1 {
		return errBillingLaneV1Plan
	}
	if logCount != 1 {
		return errors.New("funded lane display job already exists before fresh settlement")
	}
	return nil
}
