package model

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
)

// GetReadyBillingRefundIDs returns scheduling hints, not financial receipts.
// Keep the existing full-row reader available for callers that need evidence.
// ApplyBillingRefund must still lock and reload the original owner before acting.
func GetReadyBillingRefundIDs(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 || limit > 100 {
		return nil, errors.New("invalid billing refund batch size")
	}
	var ids []string
	err := DB.WithContext(ctx).Model(&BillingFinalization{}).
		Where("state = ? AND next_retry_at <= ?", BillingRefundReady, common.GetTimestamp()).
		Order("next_retry_at, request_id").Limit(limit).Pluck("request_id", &ids).Error
	return ids, err
}

// GetReadyBillingSettlementIDs avoids loading a full receipt that the worker
// immediately discards. ClaimBillingSettlementRecovery remains the authoritative
// locked eligibility check and supplies the original immutable billing evidence.
func GetReadyBillingSettlementIDs(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 || limit > 128 {
		return nil, errors.New("invalid billing settlement recovery page size")
	}
	var ids []string
	err := DB.WithContext(ctx).Model(&BillingFinalization{}).
		Where("state = ? AND settlement_recovery <> '' AND next_retry_at > 0 AND next_retry_at <= ? AND attempts < ?", BillingSettlementReview, common.GetTimestamp(), BillingSettlementRecoveryMaxAttempts).
		Order("next_retry_at, request_id").Limit(limit).Pluck("request_id", &ids).Error
	return ids, err
}
