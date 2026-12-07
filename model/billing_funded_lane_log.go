package model

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const fundedLaneLogTable = "public.billing_lane_log_pending_v1"
const fundedLaneLogMaxAttempts = 32
const fundedLaneLogBatchLimit = 8
const fundedLaneLogClaimBudget = time.Second
const fundedLaneLogFinishBudget = time.Second

type fundedLaneLogPending struct {
	RequestID     string `gorm:"primaryKey"`
	NextRetryAt   int64
	Attempts      int
	LastErrorCode string
	CreatedAt     int64
	UpdatedAt     int64
}

// Called only by the fresh lane settlement producer, in its existing money
// transaction after the immutable event/outbox. Replays do not recreate an
// acknowledged display job. A short delay lets the live handler write its log.
func enqueueFundedLaneLogTx(tx *gorm.DB, owner BillingFinalization) error {
	if tx == nil || owner.Source != billingLaneV1Source || owner.State != "lane_settled_v1" ||
		!billingLaneV1ID.MatchString(owner.RequestID) || owner.ActualQuota < 1 || owner.ActualQuota > common.MaxQuota {
		return ErrFundedLaneV1Unavailable
	}
	now := time.Now().Unix()
	job := fundedLaneLogPending{RequestID: owner.RequestID, NextRetryAt: now + 2, CreatedAt: now, UpdatedAt: now}
	inserted := tx.Session(&gorm.Session{NewDB: true}).Table(fundedLaneLogTable).
		Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "request_id"}}, DoNothing: true}).Create(&job)
	if inserted.Error != nil {
		return inserted.Error
	}
	if inserted.RowsAffected != 1 {
		return errors.New("funded lane display job already exists before fresh settlement")
	}
	return nil
}

type fundedLaneLogFailure struct {
	code      string
	permanent bool
	cause     error
}

func (e *fundedLaneLogFailure) Error() string { return "funded lane usage log: " + e.code }
func (e *fundedLaneLogFailure) Unwrap() error { return e.cause }

func fundedLaneLogError(code string, permanent bool, cause error) error {
	return &fundedLaneLogFailure{code: code, permanent: permanent, cause: cause}
}

// This summary is safe for operational logs. The underlying database error is
// available through Unwrap, but its SQL/connection text is never formatted.
type fundedLaneLogRunFailure struct {
	stage     string
	code      string
	requestID string
	attempt   int
	cause     error
}

func (e *fundedLaneLogRunFailure) Error() string {
	return fmt.Sprintf("stage=%s code=%s request_id=%q attempt=%d", e.stage, e.code, e.requestID, e.attempt)
}
func (e *fundedLaneLogRunFailure) Unwrap() error { return e.cause }

func fundedLaneLogFailureCode(err error) (string, bool) {
	if errors.Is(err, context.DeadlineExceeded) {
		return "context_deadline", false
	}
	if errors.Is(err, context.Canceled) {
		return "context_cancelled", false
	}
	var classified *fundedLaneLogFailure
	if errors.As(err, &classified) {
		return classified.code, classified.permanent
	}
	return "storage_unavailable", false
}

func fundedLaneLogRunError(stage string, job *fundedLaneLogPending, err error) error {
	code, _ := fundedLaneLogFailureCode(err)
	failure := &fundedLaneLogRunFailure{stage: stage, code: code, cause: err}
	if job != nil {
		failure.requestID, failure.attempt = job.RequestID, job.Attempts
	}
	return failure
}

// ReconcileUsageLogs processes at most limit due display jobs on the separate
// maintenance pool. Each short transaction claims and verifies at most eight
// jobs, amortizing authority checks without leasing a long work queue. Only the
// small due queue is scanned; immutable evidence is read by the original IDs.
//
// Each correction follows committed owner/quote/native evidence/event/outbox
// verification and commits only to the log database. A failed/unknown log ACK
// leaves the job retryable; the next pass recognizes an already corrected log.
// This method never dispatches, settles money, changes counters or exports
// quota aggregates. Missing logs retry with backoff; conflicts/exhausted jobs
// remain in the queue at next_retry_at=0 for explicit reconciliation.
// The scan deadline stops new claims. An acknowledged claim owns a separate
// bounded finish budget so its display ACK/retry does not inherit an exhausted
// scan context. True process loss or an unknown claim/finish COMMIT still leaves
// the original lease for another worker; no deadline is shortened as a shortcut.
func (r *FundedLaneRuntimeV1) ReconcileUsageLogs(ctx context.Context, limit int) (int, error) {
	r = r.maintenanceRuntime()
	if ctx == nil || limit < 1 || limit > 64 || !r.valid() {
		return 0, ErrFundedLaneV1Unavailable
	}
	processed := 0
	var firstFailure error
	for processed < limit {
		if err := ctx.Err(); err != nil {
			if processed > 0 && errors.Is(err, context.DeadlineExceeded) {
				break
			}
			return processed, errors.Join(firstFailure, fundedLaneLogRunError("scan", nil, err))
		}
		batchLimit := min(fundedLaneLogBatchLimit, limit-processed)
		if deadline, bounded := ctx.Deadline(); bounded {
			remaining := time.Until(deadline)
			if remaining < fundedLaneLogClaimBudget {
				break // A normal bounded round ending; no new claim has been made.
			}
			if remaining < 2*fundedLaneLogClaimBudget {
				batchLimit = 1 // Do not lease a batch tail at the end of the round.
			}
		}
		claimCtx, cancelClaim := context.WithTimeout(ctx, fundedLaneLogClaimBudget)
		claims, err := r.claimFundedLaneLogBatch(claimCtx, batchLimit)
		if err != nil && claimCtx.Err() != nil {
			err = errors.Join(err, claimCtx.Err())
		}
		cancelClaim()
		if err != nil || len(claims) == 0 {
			if err != nil {
				// A lost claim COMMIT acknowledgement cannot prove that no row
				// was claimed. Preserve its possible original 30-second lease.
				return processed, errors.Join(firstFailure, fundedLaneLogRunError("claim", nil, err))
			}
			break
		}
		processed += len(claims)
		var batchFailure *fundedLaneLogClaim
		for i := range claims {
			claim := &claims[i]
			if claim.failure == nil {
				if err := ctx.Err(); err != nil {
					// This includes every not-yet-started display in a cancelled
					// batch. It is a retry, never a default-nil acknowledgement.
					claim.failure = err
				} else {
					claim.failure = r.reconcileFundedLaneLog(ctx, claim.job.RequestID, claim.evidence)
					if claim.failure != nil && ctx.Err() != nil {
						claim.failure = errors.Join(claim.failure, ctx.Err())
					}
				}
			}
			if claim.failure != nil {
				if batchFailure == nil {
					batchFailure = claim
				}
				if firstFailure == nil {
					firstFailure = fundedLaneLogRunError("reconcile", &claim.job, claim.failure)
				}
			}
		}
		// Synchronous, bounded cleanup is still joined by the worker lifecycle.
		// It can only ACK or record retry for this exact claim CAS. In particular,
		// a log UPDATE with unknown acknowledgement remains a retry: the next
		// pass rereads that same log before deciding whether an ACK is safe.
		finishCtx, cancelFinish := context.WithTimeout(context.WithoutCancel(ctx), fundedLaneLogFinishBudget)
		finishErr := r.finishFundedLaneLogBatch(finishCtx, claims)
		if finishErr != nil && finishCtx.Err() != nil {
			finishErr = errors.Join(finishErr, finishCtx.Err())
		}
		cancelFinish()
		if finishErr != nil {
			stage := "ack"
			failedJob := &claims[0].job
			if batchFailure != nil {
				stage = "retry"
				failedJob = &batchFailure.job
			}
			return processed, errors.Join(firstFailure, fundedLaneLogRunError(stage, failedJob, finishErr))
		}
	}
	return processed, firstFailure
}

type fundedLaneLogClaim struct {
	job      fundedLaneLogPending
	evidence fundedLaneLogEvidence
	failure  error
}

func (r *FundedLaneRuntimeV1) claimFundedLaneLogBatch(ctx context.Context, limit int) ([]fundedLaneLogClaim, error) {
	if limit < 1 || limit > fundedLaneLogBatchLimit {
		return nil, ErrFundedLaneV1Unavailable
	}
	var claims []fundedLaneLogClaim
	err := r.transaction(ctx, func(tx *gorm.DB) error {
		now := time.Now().Unix()
		var jobs []fundedLaneLogPending
		read := tx.Session(&gorm.Session{NewDB: true}).Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Table(fundedLaneLogTable).Where("next_retry_at > 0 AND next_retry_at <= ? AND attempts < ?", now, fundedLaneLogMaxAttempts).
			Order("next_retry_at, request_id").Limit(limit).Find(&jobs)
		if read.Error != nil || read.RowsAffected == 0 {
			return read.Error
		}
		ids := make([]string, len(jobs))
		claims = make([]fundedLaneLogClaim, len(jobs))
		for i := range jobs {
			ids[i] = jobs[i].RequestID
			jobs[i].Attempts++
			jobs[i].NextRetryAt, jobs[i].UpdatedAt = now+30, now
			if jobs[i].Attempts == fundedLaneLogMaxAttempts {
				// A process death on the final allowed claim leaves a visible
				// parked item, not an exhausted row occupying the due index.
				jobs[i].NextRetryAt = 0
			}
			claims[i].job = jobs[i]
		}
		updated := tx.Session(&gorm.Session{NewDB: true}).Table(fundedLaneLogTable).Where("request_id IN ?", ids).
			Updates(map[string]any{"attempts": gorm.Expr("attempts + 1"),
				"next_retry_at": gorm.Expr("CASE WHEN attempts + 1 = ? THEN 0 ELSE ? END", fundedLaneLogMaxAttempts, now+30), "updated_at": now})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != int64(len(jobs)) {
			return errors.New("funded lane display claim changed concurrently")
		}
		return readFundedLaneLogEvidenceBatchTx(tx, claims, ids)
	})
	if err != nil {
		// Even fully read evidence cannot authorize a display mutation until
		// the outer claim COMMIT has been acknowledged for this exact batch.
		return nil, err
	}
	return claims, nil
}

func (r *FundedLaneRuntimeV1) finishFundedLaneLogBatch(ctx context.Context, claims []fundedLaneLogClaim) error {
	if len(claims) < 1 || len(claims) > fundedLaneLogBatchLimit {
		return ErrFundedLaneV1Unavailable
	}
	return r.transaction(ctx, func(tx *gorm.DB) error {
		var acknowledged [][]any
		for _, claim := range claims {
			if claim.failure == nil {
				acknowledged = append(acknowledged, []any{claim.job.RequestID, claim.job.Attempts, claim.job.NextRetryAt})
			}
		}
		if len(acknowledged) > 0 {
			// Match whole original claim tuples, never independent ID/attempt/
			// deadline sets that could acknowledge another worker's new claim.
			if err := tx.Session(&gorm.Session{NewDB: true}).Table(fundedLaneLogTable).
				Where("(request_id, attempts, next_retry_at) IN ?", acknowledged).Delete(&fundedLaneLogPending{}).Error; err != nil {
				return err
			}
		}
		now := time.Now().Unix()
		for _, claim := range claims {
			if claim.failure == nil {
				continue
			}
			job := claim.job
			code, permanent := fundedLaneLogFailureCode(claim.failure)
			next := int64(0)
			if !permanent && job.Attempts < fundedLaneLogMaxAttempts {
				next = now + min(int64(1)<<min(job.Attempts, 10), int64(600))
			}
			if err := tx.Session(&gorm.Session{NewDB: true}).Table(fundedLaneLogTable).
				Where("request_id=? AND attempts=? AND next_retry_at=?", job.RequestID, job.Attempts, job.NextRetryAt).
				Updates(map[string]any{"next_retry_at": next, "last_error_code": code, "updated_at": now}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

type fundedLaneLogEvidence struct {
	owner billingLaneV1Owner
	quote paidlanequote.Quote
	usage billingLaneV1UsageEvidence
}

func readFundedLaneLogEvidenceBatchTx(tx *gorm.DB, claims []fundedLaneLogClaim, ids []string) error {
	// Four bounded primary-key reads share the claim's qualified transaction.
	// Financial facts are immutable; no root wallet/Key locks are acquired.
	fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
	var owners []billingLaneV1Owner
	var usages []billingLaneV1UsageEvidence
	var events []billingLaneV1SettlementEvent
	var outboxes []BillingProjectionEvent
	if err := fresh().Table("public.billing_finalizations").Where("request_id IN ?", ids).Find(&owners).Error; err != nil {
		return err
	}
	if err := fresh().Table("public.billing_lane_usage_evidence_v1").Where("request_id IN ?", ids).Find(&usages).Error; err != nil {
		return err
	}
	if err := fresh().Table("public.billing_lane_settlement_events_v1").Where("request_id IN ?", ids).Find(&events).Error; err != nil {
		return err
	}
	if err := fresh().Where("request_id IN ?", ids).Find(&outboxes).Error; err != nil {
		return err
	}
	byOwner := make(map[string]billingLaneV1Owner, len(owners))
	byUsage := make(map[string]billingLaneV1UsageEvidence, len(usages))
	byEvent := make(map[string]billingLaneV1SettlementEvent, len(events))
	byOutbox := make(map[string]BillingProjectionEvent, len(outboxes))
	for _, owner := range owners {
		byOwner[owner.RequestID] = owner
	}
	for _, usage := range usages {
		byUsage[usage.RequestID] = usage
	}
	for _, event := range events {
		byEvent[event.RequestID] = event
	}
	for _, outbox := range outboxes {
		byOutbox[outbox.RequestID] = outbox
	}
	for i := range claims {
		id := claims[i].job.RequestID
		owner, ownerOK := byOwner[id]
		usage, usageOK := byUsage[id]
		event, eventOK := byEvent[id]
		outbox, outboxOK := byOutbox[id]
		if !ownerOK || !usageOK || !eventOK || !outboxOK {
			claims[i].failure = fundedLaneLogError("financial_evidence", true, gorm.ErrRecordNotFound)
			continue
		}
		claims[i].evidence, claims[i].failure = validateFundedLaneLogEvidence(owner, usage, event, outbox)
	}
	return nil
}

func validateFundedLaneLogEvidence(o billingLaneV1Owner, usage billingLaneV1UsageEvidence, event billingLaneV1SettlementEvent, outbox BillingProjectionEvent) (fundedLaneLogEvidence, error) {
	var evidence fundedLaneLogEvidence
	if o.Source != billingLaneV1Source || o.State != "lane_settled_v1" {
		return evidence, fundedLaneLogError("financial_evidence", true, nil)
	}
	quote, err := paidlanequote.Decode(o.Quote)
	if err != nil || quote.Version != 2 {
		return evidence, fundedLaneLogError("financial_evidence", true, err)
	}
	_, digest, err := paidlanequote.Canonical(quote)
	if err != nil {
		return evidence, fundedLaneLogError("financial_evidence", true, err)
	}
	ref := PaidLaneV1OwnerRef{RequestID: o.RequestID, LaneID: o.LaneID, Epoch: o.Epoch, Generation: o.Generation, UserID: o.UserID, TokenID: o.TokenID,
		TokenFingerprint: o.TokenFingerprint, TokenRevision: o.TokenRevision, UserAuthVersion: o.UserAuthVersion, UserRevision: o.UserRevision, QuoteDigest: digest, Reserved: o.SourceHeld}
	if _, err := paidLaneV1ReceiptFromOwner(ref, o, true); err != nil {
		return evidence, fundedLaneLogError("financial_evidence", true, err)
	}
	actual, err := settleBillingLaneV1Evidence(ref, quote, usage)
	if err != nil || actual != o.ActualQuota {
		return evidence, fundedLaneLogError("financial_evidence", true, err)
	}
	if !event.matches(ref, quote, usage, actual) {
		return evidence, fundedLaneLogError("financial_evidence", true, nil)
	}
	if _, err := laneV1ProjectionFromEvent(event); err != nil {
		return evidence, fundedLaneLogError("financial_evidence", true, err)
	}
	if !outbox.valid() || outbox.RequestID != o.RequestID || outbox.UserID != o.UserID || outbox.TokenID != o.TokenID ||
		outbox.Source != billingLaneV1Source || outbox.ActualQuota != int64(actual) {
		return evidence, fundedLaneLogError("financial_evidence", true, nil)
	}
	return fundedLaneLogEvidence{owner: o, quote: quote, usage: usage}, nil
}

func (r *FundedLaneRuntimeV1) reconcileFundedLaneLog(ctx context.Context, requestID string, evidence fundedLaneLogEvidence) error {
	if LOG_DB == nil {
		return fundedLaneLogError("log_unavailable", false, nil)
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return fundedLaneLogError("log_backend_immutable", true, nil)
	}
	owner, quote, usage := evidence.owner, evidence.quote, evidence.usage
	var logs []Log
	if err := LOG_DB.WithContext(ctx).Where("request_id=?", requestID).Limit(2).Find(&logs).Error; err != nil {
		return err
	}
	if len(logs) == 0 {
		return fundedLaneLogError("log_missing", false, nil)
	}
	if len(logs) != 1 {
		return fundedLaneLogError("log_ambiguous", true, nil)
	}
	log := logs[0]
	if log.UserId != owner.UserID || log.TokenId != owner.TokenID || log.ChannelId != quote.ChannelID ||
		log.ModelName != quote.Model || log.Group != quote.Group || log.PromptTokens != usage.PromptTokens ||
		log.CompletionTokens != usage.CompletionTokens || log.IsStream != (usage.ProofKind == billingLaneV1NativeStreamUsageEvidence) {
		return fundedLaneLogError("log_identity", true, nil)
	}
	var other map[string]any
	if common.UnmarshalJsonStr(log.Other, &other) != nil || other["billing_source"] != billingLaneV1Source {
		return fundedLaneLogError("log_metadata", true, nil)
	}
	if log.Type == LogTypeConsume && log.Quota == owner.ActualQuota {
		return nil // A prior ACK may have been lost after the display write.
	}
	admin, adminOK := other[logOtherAdminInfoKey].(map[string]any)
	calculated, calculatedOK := admin["billing_calculated_quota"].(float64)
	if log.Type != LogTypeError || log.Quota != 0 || other["billing_status"] != "settlement_unconfirmed" || !adminOK || !calculatedOK ||
		math.IsNaN(calculated) || math.IsInf(calculated, 0) || calculated < 0 || calculated > float64(common.MaxQuota) || calculated != math.Trunc(calculated) {
		return fundedLaneLogError("log_metadata", true, nil)
	}
	// Preserve the earlier downstream calculation, including a pricing mismatch.
	// The exact durable quote/native counts above own the finalized display cost.
	other["billing_status"] = "settled"
	delete(other, logOtherContentPartsKey)
	admin["billing_recovered"] = true
	admin["billing_quota_data_reconciliation"] = "required"
	if calculated != float64(owner.ActualQuota) {
		admin["billing_original_quote_correction"] = true
	}
	encoded, err := common.Marshal(other)
	if err != nil {
		return err
	}
	updated := LOG_DB.WithContext(ctx).Model(&Log{}).
		Where("id=? AND request_id=? AND user_id=? AND token_id=? AND channel_id=? AND model_name=?", log.Id, requestID, log.UserId, log.TokenId, log.ChannelId, log.ModelName).
		Where(clause.Eq{Column: clause.Column{Name: "group"}, Value: log.Group}).
		Where("type=? AND quota=0 AND other=? AND prompt_tokens=? AND completion_tokens=? AND is_stream=?", LogTypeError, log.Other, log.PromptTokens, log.CompletionTokens, log.IsStream).
		Updates(map[string]any{"type": LogTypeConsume, "quota": owner.ActualQuota, "other": string(encoded), "content": ""})
	if updated.Error != nil {
		return updated.Error
	}
	if updated.RowsAffected != 1 {
		return fundedLaneLogError("log_changed", false, nil)
	}
	InvalidateLogStatistics(log.UserId)
	return nil
}
