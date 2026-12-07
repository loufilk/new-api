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
// maintenance pool. One SKIP LOCKED claim at a time avoids leasing a long tail
// that cannot start within the caller's budget. Only the small due queue is
// scanned; financial owners and logs are looked up by their original IDs.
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
		if deadline, bounded := ctx.Deadline(); bounded && time.Until(deadline) < fundedLaneLogClaimBudget {
			break // A normal bounded round ending; no new claim has been made.
		}
		claimCtx, cancelClaim := context.WithTimeout(ctx, fundedLaneLogClaimBudget)
		job, err := r.claimFundedLaneLog(claimCtx)
		if err != nil && claimCtx.Err() != nil {
			err = errors.Join(err, claimCtx.Err())
		}
		cancelClaim()
		if err != nil || job == nil {
			if err != nil {
				// A lost claim COMMIT acknowledgement cannot prove that no row
				// was claimed. Preserve its possible original 30-second lease.
				return processed, errors.Join(firstFailure, fundedLaneLogRunError("claim", nil, err))
			}
			break
		}
		processed++
		err = r.reconcileFundedLaneLog(ctx, job.RequestID)
		if err != nil && ctx.Err() != nil {
			err = errors.Join(err, ctx.Err())
		}
		// Synchronous, bounded cleanup is still joined by the worker lifecycle.
		// It can only ACK or record retry for this exact claim CAS. In particular,
		// a log UPDATE with unknown acknowledgement remains a retry: the next
		// pass rereads that same log before deciding whether an ACK is safe.
		finishCtx, cancelFinish := context.WithTimeout(context.WithoutCancel(ctx), fundedLaneLogFinishBudget)
		finishErr := r.finishFundedLaneLog(finishCtx, *job, err)
		if finishErr != nil && finishCtx.Err() != nil {
			finishErr = errors.Join(finishErr, finishCtx.Err())
		}
		cancelFinish()
		if finishErr != nil {
			stage := "ack"
			if err != nil {
				stage = "retry"
			}
			return processed, errors.Join(firstFailure, fundedLaneLogRunError(stage, job, finishErr))
		}
		if err != nil && firstFailure == nil {
			firstFailure = fundedLaneLogRunError("reconcile", job, err)
		}
	}
	return processed, firstFailure
}

func (r *FundedLaneRuntimeV1) claimFundedLaneLog(ctx context.Context) (*fundedLaneLogPending, error) {
	var job fundedLaneLogPending
	err := r.transaction(ctx, func(tx *gorm.DB) error {
		now := time.Now().Unix()
		read := tx.Session(&gorm.Session{NewDB: true}).Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Table(fundedLaneLogTable).Where("next_retry_at > 0 AND next_retry_at <= ? AND attempts < ?", now, fundedLaneLogMaxAttempts).
			Order("next_retry_at, request_id").Limit(1).Find(&job)
		if read.Error != nil || read.RowsAffected == 0 {
			return read.Error
		}
		job.Attempts++
		job.NextRetryAt, job.UpdatedAt = now+30, now
		if job.Attempts == fundedLaneLogMaxAttempts {
			// A process death on the final allowed claim leaves a visible parked
			// row, not an exhausted item permanently occupying the due index.
			job.NextRetryAt = 0
		}
		updated := tx.Session(&gorm.Session{NewDB: true}).Table(fundedLaneLogTable).Where("request_id=?", job.RequestID).
			Updates(map[string]any{"attempts": job.Attempts, "next_retry_at": job.NextRetryAt, "updated_at": now})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return errors.New("funded lane display claim changed concurrently")
		}
		return nil
	})
	if err != nil || job.RequestID == "" {
		return nil, err
	}
	return &job, nil
}

func (r *FundedLaneRuntimeV1) finishFundedLaneLog(ctx context.Context, job fundedLaneLogPending, failure error) error {
	return r.transaction(ctx, func(tx *gorm.DB) error {
		query := tx.Session(&gorm.Session{NewDB: true}).Table(fundedLaneLogTable).
			Where("request_id=? AND attempts=? AND next_retry_at=?", job.RequestID, job.Attempts, job.NextRetryAt)
		if failure == nil {
			// DELETE is the display ACK, after the separately committed log write.
			return query.Delete(&fundedLaneLogPending{}).Error
		}
		code, permanent := fundedLaneLogFailureCode(failure)
		now := time.Now().Unix()
		next := int64(0)
		if !permanent && job.Attempts < fundedLaneLogMaxAttempts {
			next = now + min(int64(1)<<min(job.Attempts, 10), int64(600))
		}
		return query.Updates(map[string]any{"next_retry_at": next, "last_error_code": code, "updated_at": now}).Error
	})
}

type fundedLaneLogEvidence struct {
	owner billingLaneV1Owner
	quote paidlanequote.Quote
	usage billingLaneV1UsageEvidence
}

func (r *FundedLaneRuntimeV1) readFundedLaneLogEvidence(ctx context.Context, requestID string) (fundedLaneLogEvidence, error) {
	var evidence fundedLaneLogEvidence
	err := r.transaction(ctx, func(tx *gorm.DB) error {
		fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
		// Settled owner and native facts are immutable. These are ordinary MVCC
		// reads, never root wallet/Key locks or reversed financial lock ordering.
		if err := fresh().Table("public.billing_finalizations").Where("request_id=?", requestID).Take(&evidence.owner).Error; err != nil {
			return err
		}
		o := evidence.owner
		if o.Source != billingLaneV1Source || o.State != "lane_settled_v1" {
			return fundedLaneLogError("financial_evidence", true, nil)
		}
		quote, err := paidlanequote.Decode(o.Quote)
		if err != nil || quote.Version != 2 {
			return fundedLaneLogError("financial_evidence", true, err)
		}
		_, digest, err := paidlanequote.Canonical(quote)
		if err != nil {
			return fundedLaneLogError("financial_evidence", true, err)
		}
		ref := PaidLaneV1OwnerRef{RequestID: o.RequestID, LaneID: o.LaneID, Epoch: o.Epoch, Generation: o.Generation, UserID: o.UserID, TokenID: o.TokenID,
			TokenFingerprint: o.TokenFingerprint, TokenRevision: o.TokenRevision, UserAuthVersion: o.UserAuthVersion, UserRevision: o.UserRevision, QuoteDigest: digest, Reserved: o.SourceHeld}
		if _, err := paidLaneV1ReceiptFromOwner(ref, o, true); err != nil {
			return fundedLaneLogError("financial_evidence", true, err)
		}
		if err := fresh().Table("public.billing_lane_usage_evidence_v1").Where("request_id=?", requestID).Take(&evidence.usage).Error; err != nil {
			return err
		}
		actual, err := settleBillingLaneV1Evidence(ref, quote, evidence.usage)
		if err != nil || actual != o.ActualQuota {
			return fundedLaneLogError("financial_evidence", true, err)
		}
		var event billingLaneV1SettlementEvent
		if err := fresh().Table("public.billing_lane_settlement_events_v1").Where("request_id=?", requestID).Take(&event).Error; err != nil {
			return err
		}
		if !event.matches(ref, quote, evidence.usage, actual) {
			return fundedLaneLogError("financial_evidence", true, nil)
		}
		if _, err := laneV1ProjectionFromEvent(event); err != nil {
			return fundedLaneLogError("financial_evidence", true, err)
		}
		var outbox BillingProjectionEvent
		if err := fresh().Where("request_id=?", requestID).Take(&outbox).Error; err != nil {
			return err
		}
		if !outbox.valid() || outbox.RequestID != o.RequestID || outbox.UserID != o.UserID || outbox.TokenID != o.TokenID ||
			outbox.Source != billingLaneV1Source || outbox.ActualQuota != int64(actual) {
			return fundedLaneLogError("financial_evidence", true, nil)
		}
		evidence.quote = quote
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = fundedLaneLogError("financial_evidence", true, err)
	}
	return evidence, err
}

func (r *FundedLaneRuntimeV1) reconcileFundedLaneLog(ctx context.Context, requestID string) error {
	evidence, err := r.readFundedLaneLogEvidence(ctx, requestID)
	if err != nil {
		return err
	}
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
