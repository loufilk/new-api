package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// Operator closure is deliberately distinct from measured settlement/refund.
// The prior receipt and the decision remain immutable in the resolution table.
const BillingOperatorClosed = "operator_closed_v2"

type BillingHistoricalResolution struct {
	RequestID                string `gorm:"type:varchar(64);primaryKey"`
	UserID                   int    `gorm:"not null;index"`
	CaseID                   string `gorm:"type:varchar(48);not null;index"`
	OperatorID               int
	PriorState               string `gorm:"type:varchar(24);not null"`
	Decision                 string `gorm:"type:varchar(64);not null"`
	SourceEvidence           string `gorm:"type:varchar(64);not null"`
	OriginalSnapshot         string `gorm:"type:text;not null"`
	SnapshotSHA256           string `gorm:"type:varchar(64);not null"`
	EstimatedAdditionalQuota int    `gorm:"type:bigint;not null"`
	ChargedQuota             int    `gorm:"type:bigint;not null"`
	RefundedQuota            int    `gorm:"type:bigint;not null"`
	WaivedQuota              int    `gorm:"type:bigint;not null"`
	LedgerOperationID        int
	CreatedAt                int64 `gorm:"autoCreateTime;index"`
}
type BillingHistoricalClosurePlan struct {
	ControlRevision       int64  `json:"control_revision"`
	CaseID                string `json:"case_id"`
	OperatorID            int    `json:"operator_id"`
	Cutoff                int64  `json:"cutoff"`
	OldWritersStoppedAt   int64  `json:"old_writers_stopped_at"`
	QuiescenceProofSHA256 string `json:"quiescence_proof_sha256"`
	FixedManualCaseID     string `json:"fixed_manual_case_id"`
	Policy                string `json:"policy"`
}

func (p BillingHistoricalClosurePlan) validate() error {
	if !regexp.MustCompile("^[a-zA-Z0-9_-]{1,48}$").MatchString(p.CaseID) || p.OperatorID <= 0 || p.ControlRevision <= 0 ||
		p.OldWritersStoppedAt <= 0 || p.Cutoff < p.OldWritersStoppedAt || p.Cutoff > common.GetTimestamp() ||
		!regexp.MustCompile("^[a-f0-9]{64}$").MatchString(p.QuiescenceProofSHA256) ||
		p.FixedManualCaseID == "" || p.Policy != "frozen_review_difference_capped_paid_else_no_additional" {
		return ErrLedgerInvalidEntry
	}
	return nil
}

// Each receipt, any manual estimate debit/refund, and its immutable resolution
// commit together. Existing completed receipts are never charged again. The
// ledger validates original source evidence; logs are not financial authority.
func resolveHistoricalBillingOwnerTx(tx *gorm.DB, owner BillingFinalization, plan BillingHistoricalClosurePlan, fixed map[int]bool) (*BillingHistoricalResolution, error) {
	var r BillingFinalization
	if err := lockForUpdate(tx).Where("request_id = ?", owner.RequestID).First(&r).Error; err != nil {
		return nil, err
	}
	if r.State == BillingOperatorClosed {
		var prior BillingHistoricalResolution
		if err := tx.First(&prior, "request_id = ?", r.RequestID).Error; err != nil {
			return nil, err
		}
		if prior.CaseID != plan.CaseID {
			return nil, ErrLedgerIdempotencyConflict
		}
		return &prior, nil
	}
	if slices.Contains([]string{BillingSettled, BillingRefunded, BillingTaskOwned}, r.State) {
		return nil, nil
	}
	if !slices.Contains([]string{BillingHeld, BillingDeliveryUnknown, BillingSettlementReview}, r.State) ||
		r.Source != "wallet" || r.CreatedAt > plan.Cutoff {
		return nil, ErrLedgerInvalidEntry
	}
	snapshot, err := common.Marshal(map[string]any{"receipt": r, "token_fingerprint": r.TokenFingerprint, "settlement_recovery": r.SettlementRecovery})
	if err != nil {
		return nil, err
	}
	resolution := BillingHistoricalResolution{RequestID: r.RequestID, UserID: r.UserID, CaseID: plan.CaseID,
		OperatorID: plan.OperatorID, PriorState: r.State, Decision: "retain_existing_debits_waive_unproved_difference",
		SourceEvidence: "unverified", OriginalSnapshot: string(snapshot), SnapshotSHA256: fmt.Sprintf("%x", sha256.Sum256(snapshot))}
	var user User
	userErr := lockForUpdate(tx.Unscoped()).First(&user, r.UserID).Error
	if userErr != nil && !errors.Is(userErr, gorm.ErrRecordNotFound) {
		return nil, userErr
	}
	valid := false
	if userErr == nil && !user.DeletedAt.Valid {
		evidenceErr := r.validate()
		if evidenceErr == nil {
			evidenceErr = validateBillingSourceTx(tx, &r)
		}
		if evidenceErr == nil {
			valid = true
			resolution.SourceEvidence = "original_reservation_verified"
		} else {
			var issue *billingRefundIssue
			if !errors.As(evidenceErr, &issue) {
				return nil, evidenceErr
			}
			resolution.SourceEvidence = "original_reservation_unconfirmed"
		}
	} else {
		resolution.SourceEvidence = "account_missing_or_deleted"
	}
	if fixed[r.UserID] {
		resolution.Decision = "fixed_additional_manual_charge_already_recorded"
	} else if valid && r.State == BillingSettlementReview && r.ActualQuota >= 0 && r.ActualQuota <= common.MaxQuota {
		// PreConsumed may include a prior accounting allowance. Taking the larger
		// baseline avoids charging that allowance again as an estimated difference.
		estimate := max(0, r.ActualQuota-max(r.PreConsumed, r.SourceHeld))
		resolution.EstimatedAdditionalQuota = estimate
		charge := min(estimate, max(0, user.QuotaPaid))
		resolution.WaivedQuota = estimate - charge
		if charge > 0 {
			metadata, err := common.Marshal(map[string]any{"case_id": plan.CaseID, "kind": "frozen_review_estimate", "measured_usage": false})
			if err != nil {
				return nil, err
			}
			entry := LedgerEntry{UserId: r.UserID, Account: AccountPaid, Delta: charge, Reason: "historical_manual_estimate",
				ReferenceType: "historical_resolution", ReferenceId: r.RequestID, RequestId: r.RequestID, OperatorId: plan.OperatorID,
				Metadata:       string(metadata),
				IdempotencyKey: "historical_resolution:" + plan.CaseID + ":" + r.RequestID}
			result, err := DebitQuotaTx(tx, entry, AccountPaid)
			if err != nil {
				return nil, err
			}
			if result.Replayed {
				return nil, ErrLedgerIdempotencyConflict
			}
			resolution.ChargedQuota = charge
			resolution.LedgerOperationID = result.OperationID
			resolution.Decision = "manual_estimate_difference_paid"
		} else if estimate > 0 {
			resolution.Decision = "unpaid_estimated_difference_waived"
		}
		// Only an actual frozen recovery snapshot can authorize a source refund.
		// An estimated/unknown response never invents a refundable amount.
		if r.SettlementRecovery != "" && r.ActualQuota < r.PreConsumed {
			if _, err := DecodeBillingSettlementRecovery(r); err != nil {
				return nil, err
			}
			refund := min(r.PreConsumed-r.ActualQuota, r.SourceHeld)
			if refund > 0 {
				result, _, err := CreditWalletRefundTx(tx, LedgerEntry{UserId: r.UserID, Account: AccountPaid, Reason: LedgerReasonBillingSettle,
					ReferenceType: "relay", ReferenceId: r.RequestID, RequestId: r.RequestID,
					IdempotencyKey: fmt.Sprintf("billing:settle_refund:%s:%d", r.RequestID, refund)}, refund)
				if err != nil {
					return nil, err
				}
				if result.Replayed {
					return nil, ErrLedgerIdempotencyConflict
				}
				if err := ApplyBillingTokenDeltaTx(tx, &r, min(r.PreConsumed-r.ActualQuota, r.TokenHeld)); err != nil {
					return nil, err
				}
				resolution.RefundedQuota = refund
				resolution.LedgerOperationID = result.OperationID
				resolution.Decision = "verified_original_source_difference_refunded"
			}
		}
	}
	if err := tx.Create(&resolution).Error; err != nil {
		return nil, err
	}
	// Keep actual, original hold amounts, error history and usage data intact.
	if err := tx.Model(&r).Updates(map[string]any{"state": BillingOperatorClosed, "next_retry_at": 0, "settlement_log_retry_at": 0}).Error; err != nil {
		return nil, err
	}
	return &resolution, nil
}

// ResolveHistoricalBillingPage requires an installed generation-retaining
// protocol, all accounts admitting speed, and an external stopped-writer proof.
// It does not stop traffic or reinterpret a still-running old HTTP invocation.
func ResolveHistoricalBillingPage(ctx context.Context, db *gorm.DB, plan BillingHistoricalClosurePlan, after string, limit int) (string, []BillingHistoricalResolution, error) {
	if err := plan.validate(); err != nil {
		return after, nil, err
	}
	control, err := readBillingModeControl(db.WithContext(ctx))
	if err != nil {
		return after, nil, err
	}
	if !control.RetainStrict || control.TargetMode != common.BillingModeSpeedFirst || control.Revision != plan.ControlRevision {
		return after, nil, ErrBillingModeControlInvalid
	}
	_, ready, err := billingModeNodes(db.WithContext(ctx), control)
	if err != nil {
		return after, nil, err
	}
	if !ready {
		return after, nil, ErrBillingModeClusterNotReady
	}
	var n int64
	if err := db.WithContext(ctx).Model(&BillingModeAccount{}).Where("effective_mode <> ? OR phase IN ?", common.BillingModeSpeedFirst, []string{"initializing", "publishing", "publishing_retained"}).Count(&n).Error; err != nil {
		return after, nil, err
	}
	if n > 0 {
		return after, nil, ErrBillingModeGateUnavailable
	}
	var actor User
	if err := db.WithContext(ctx).First(&actor, plan.OperatorID).Error; err != nil {
		return after, nil, err
	}
	if actor.Role != common.RoleRootUser || actor.Status != common.UserStatusEnabled {
		return after, nil, ErrUserQuotaPermission
	}
	manualEvent := fmt.Sprintf("%x", sha256.Sum256([]byte("historical-debit:"+plan.FixedManualCaseID)))
	var manualAudit AuditLog
	if err := db.WithContext(ctx).First(&manualAudit, "event_id = ?", manualEvent).Error; err != nil {
		return after, nil, err
	}
	var manual HistoricalDebitManifest
	if !manualAudit.Success || manualAudit.Action != "billing.historical_manual_debit" ||
		common.UnmarshalJsonStr(manualAudit.Content, &manual) != nil || manual.CaseID != plan.FixedManualCaseID {
		return after, nil, ErrLedgerInvalidEntry
	}
	fixed := map[int]bool{}
	for _, a := range manual.Approvals {
		fixed[a.UserID] = true
	}
	body, err := common.Marshal(plan)
	if err != nil {
		return after, nil, err
	}
	event := fmt.Sprintf("%x", sha256.Sum256([]byte("historical-closure:"+plan.CaseID)))
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&actor, plan.OperatorID).Error; err != nil {
			return err
		}
		if actor.Role != common.RoleRootUser || actor.Status != common.UserStatusEnabled {
			return ErrUserQuotaPermission
		}
		var prior AuditLog
		err := tx.First(&prior, "event_id = ?", event).Error
		if err == nil {
			if prior.Content != string(body) || prior.Action != "billing.historical_closure" {
				return ErrLedgerIdempotencyConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return tx.Create(&AuditLog{EventId: event, UserId: actor.Id, Username: actor.Username, ActorRole: actor.Role,
			CreatedAt: common.GetTimestamp(), Category: AuditCategoryOperation, Action: "billing.historical_closure", AuthMethod: "maintenance",
			Method: "CLI", Route: "billing-historical-closure", Status: 200, Success: true, RequestId: event, Content: string(body)}).Error
	})
	if err != nil {
		return after, nil, err
	}
	var rows []BillingFinalization
	if err := db.WithContext(ctx).Where("request_id > ? AND created_at <= ? AND state IN ?", after, plan.Cutoff,
		[]string{BillingHeld, BillingDeliveryUnknown, BillingSettlementReview}).Order("request_id").Limit(min(max(limit, 1), 128)).Find(&rows).Error; err != nil {
		return after, nil, err
	}
	var results []BillingHistoricalResolution
	for _, row := range rows {
		var result *BillingHistoricalResolution
		err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var topic SystemSyncTopic
			if err := lockForUpdate(tx).Where("topic = ?", SyncTopicBillingMode).First(&topic).Error; err != nil {
				return err
			}
			current, err := readBillingModeControl(tx)
			if err != nil {
				return err
			}
			if current.Revision != plan.ControlRevision || !current.RetainStrict || current.TargetMode != common.BillingModeSpeedFirst {
				return ErrBillingModeRevisionConflict
			}
			result, err = resolveHistoricalBillingOwnerTx(tx, row, plan, fixed)
			return err
		})
		if err != nil {
			return after, results, err
		}
		if result != nil {
			results = append(results, *result)
			RefreshUserQuotaCache(row.UserID, 0)
		}
		after = row.RequestID
	}
	return after, results, nil
}
