package model

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// RequestBillingRefund durably acquires the same unique terminal owner as
// settlement, before the request can leave an asynchronous refund behind.
// Only the owner is locked here: financial-user contention must not prevent
// recording an unused request's intent. ApplyBillingRefund still validates all
// original source/Key evidence under the financial locks before moving money.
// A successful settlement (including a lost COMMIT ACK) wins over refund.
func RequestBillingRefund(ctx context.Context, receipt BillingFinalization) (*BillingFinalization, error) {
	if ctx == nil {
		return nil, errors.New("billing refund context is nil")
	}
	var owner *BillingFinalization
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r, err := claimBillingFinalizationTx(tx, receipt)
		if err != nil {
			return err
		}
		owner = r
		return admitBillingRefundIntentTx(tx, r)
	})
	if err != nil {
		return nil, err
	}
	return owner, nil
}

// RequestUnsentReservationRefund resolves only a selected native wallet session
// that already acknowledged its first hold and has never invoked the sender.
// The caller retains that private in-process proof and its last acknowledged
// receipt. An initial unknown COMMIT or a replay grants no such authority.
// A later reserve may have committed different held amounts despite losing its
// ACK: lock the existing unique owner and bind its immutable authorization in
// this same intent transaction. Do not acquire a financial slot or User lock.
// This entry never creates an owner, hydrates a wallet or infers an unused send
// from persisted Held state. ApplyBillingRefund retains every financial check.
func RequestUnsentReservationRefund(ctx context.Context, acknowledged BillingFinalization) (*BillingFinalization, error) {
	if ctx == nil {
		return nil, errors.New("billing refund context is nil")
	}
	if err := acknowledged.validate(); err != nil {
		return nil, err
	}
	if acknowledged.Source != "wallet" || acknowledged.TokenID <= 0 || acknowledged.State != BillingHeld ||
		acknowledged.PreConsumed <= 0 || acknowledged.SourceHeld != acknowledged.PreConsumed ||
		acknowledged.TokenHeld != acknowledged.PreConsumed || acknowledged.ActualQuota != 0 ||
		acknowledged.SettlementRecovery != "" || acknowledged.TaskID != 0 || acknowledged.TaskPublicID != "" {
		return nil, billingRefundReviewError("receipt_invalid", "unused reservation refund requires an acknowledged wallet hold")
	}
	var current BillingFinalization
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("request_id = ?", acknowledged.RequestID).First(&current).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return billingRefundReviewError("owner_missing", "unused reservation refund owner is missing")
			}
			return err
		}
		if !sameBillingAuthorization(current, acknowledged) {
			return billingRefundReviewError("identity_mismatch", "unused reservation refund authorization mismatch")
		}
		if err := current.validate(); err != nil {
			return err
		}
		return admitBillingRefundIntentTx(tx, &current)
	})
	if err != nil {
		return nil, err
	}
	return &current, nil
}

func admitBillingRefundIntentTx(tx *gorm.DB, r *BillingFinalization) error {
	switch r.State {
	case BillingSettled, BillingTaskOwned, BillingRefunded, BillingRefundReady:
		return nil
	case "building":
		// Source-ledger history alone cannot prove the request's token hold.
		// Roll back this private claim instead of manufacturing refund authority.
		return billingRefundReviewError("owner_missing", "refund requires an atomically reserved request owner")
	case BillingHeld:
		// Normal measured/task transitions change the state under this same
		// owner lock. Inconsistent historical metadata cannot authorize an
		// unused refund merely because its state still says held.
		if r.ActualQuota != 0 || r.SettlementRecovery != "" || r.TaskID != 0 || r.TaskPublicID != "" {
			return billingRefundReviewError("terminal_conflict", "held refund owner has measured or task evidence")
		}
		changed := tx.Model(r).Where("state = ?", BillingHeld).Update("state", BillingRefundReady)
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return billingRefundReviewError("intent_unconfirmed", "refund intent was not persisted")
		}
		r.State = BillingRefundReady
		return nil
	default:
		return ErrBillingFinalized
	}
}

// ApplyBillingRefund executes only an explicitly admitted v2 intent. The
// original source, original token, and refunded receipt either all commit or
// all roll back. A source-only historical replay is not completion evidence.
func ApplyBillingRefund(ctx context.Context, requestID string) (bool, error) {
	if ctx == nil {
		return false, errors.New("billing refund context is nil")
	}
	// This nonlocking observation only selects the local wallet queue. It owns
	// no transaction/connection while waiting and conveys no financial proof.
	// Every amount, state and source receipt is read again under the owner lock.
	var observed BillingFinalization
	if err := DB.WithContext(ctx).Select("request_id", "user_id", "source", "token_id", "token_fingerprint").
		Where("request_id = ?", requestID).First(&observed).Error; err != nil {
		return false, err
	}
	release := func() {}
	if observed.Source == "wallet" {
		if observed.UserID <= 0 {
			return false, billingRefundReviewError("receipt_invalid", "invalid refund wallet user")
		}
		var err error
		release, err = selectedWalletTransactions.acquire(ctx, observed.UserID)
		if err != nil {
			return false, err
		}
		defer release()
	}
	applied := false
	userID := 0
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var r BillingFinalization
		if err := lockForUpdate(tx).Where("request_id = ?", requestID).First(&r).Error; err != nil {
			return err
		}
		// Bind the queue key to immutable authorization, not the observed
		// amounts/state: a legitimate reserve or terminal transition may have
		// committed while this caller waited for a slot.
		if !sameBillingAuthorization(r, observed) {
			return billingRefundReviewError("identity_mismatch", "refund original authorization changed while queued")
		}
		userID = r.UserID
		if err := r.validate(); err != nil {
			return err
		}
		if r.State == BillingRefunded {
			return nil
		}
		if r.State != BillingRefundReady {
			return ErrBillingFinalized
		}
		if r.ActualQuota != 0 || r.SettlementRecovery != "" || r.TaskID != 0 || r.TaskPublicID != "" {
			return billingRefundReviewError("terminal_conflict", "refund intent has measured or task evidence")
		}
		if err := validateBillingSourceTx(tx, &r); err != nil {
			return err
		}
		if r.Source == "wallet" && r.SourceHeld > 0 {
			result, err := CreditQuotaSharesTx(tx, LedgerEntry{
				UserId: r.UserID, Account: AccountPaid, Reason: LedgerReasonBillingRefund,
				ReferenceType: "relay", ReferenceId: r.RequestID, RequestId: r.RequestID,
				IdempotencyKey: "billing:refund:" + r.RequestID,
			}, r.Shares())
			if err != nil {
				return err
			}
			if result.Replayed {
				return billingRefundReviewError("source_evidence", "source refund exists without atomic terminal completion")
			}
		} else if r.Source == "subscription" {
			identity, err := GetSubscriptionBillingIdentityTx(tx, r.RequestID, r.UserID, r.SubscriptionID, r.SubscriptionPeriod, int64(r.SourceHeld))
			if err != nil {
				return err
			}
			changed, err := RefundSubscriptionPreConsumeTx(tx, identity)
			if err != nil {
				return err
			}
			if !changed {
				return billingRefundReviewError("source_evidence", "subscription refund exists without atomic terminal completion")
			}
		}
		if err := ApplyBillingTokenDeltaTx(tx, &r, r.TokenHeld); err != nil {
			return err
		}
		if err := tx.Model(&r).Updates(map[string]any{"state": BillingRefunded, "actual_quota": 0, "next_retry_at": 0}).Error; err != nil {
			return err
		}
		applied = true
		return nil
	})
	// The slot covers only the financial transaction, never post-commit cache
	// work. The deferred idempotent release also covers a callback panic.
	release()
	if userID > 0 {
		RefreshUserQuotaCacheAfterBillingFinalization(userID)
	}
	return applied && err == nil, err
}

// RecordBillingRefundFailure never authorizes a refund or reopens a completed
// owner. Unknown COMMIT outcomes are retried only through the same frozen row.
func RecordBillingRefundFailure(ctx context.Context, requestID string, failure error) error {
	if failure == nil {
		return nil
	}
	code, class := BillingRefundErrorCode(failure)
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var r BillingFinalization
		if err := lockForUpdate(tx).Where("request_id = ?", requestID).First(&r).Error; err != nil {
			return err
		}
		if r.State != BillingRefundReady {
			return nil
		}
		now := common.GetTimestamp()
		updates := map[string]any{"attempts": r.Attempts + 1, "last_error_code": code, "last_error_class": class, "last_attempt_at": now}
		if r.FirstFailedAt == 0 {
			updates["first_failed_at"], updates["first_error_code"], updates["first_error_class"] = now, code, class
		}
		if class == billingRefundReview {
			updates["state"], updates["escalated_at"], updates["next_retry_at"] = BillingRefundReview, now, 0
		} else {
			// Finite work per pass and a capped retry cadence, not a new queue.
			updates["next_retry_at"] = now + int64(min(300, 15*(1<<min(r.Attempts, 4))))
		}
		return tx.Model(&r).Updates(updates).Error
	})
}

func GetReadyBillingRefunds(ctx context.Context, limit int) ([]BillingFinalization, error) {
	if limit <= 0 || limit > 100 {
		return nil, errors.New("invalid billing refund batch size")
	}
	var rows []BillingFinalization
	err := DB.WithContext(ctx).Where("state = ? AND next_retry_at <= ?", BillingRefundReady, common.GetTimestamp()).Order("next_retry_at, request_id").Limit(limit).Find(&rows).Error
	return rows, err
}
