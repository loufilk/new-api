package service

import (
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
)

// Composition and held facts, never today's policy, authorize this local
// implementation choice. Revoking an account or Key after measured work must
// not prevent the original durable owner from completing its settlement.
func (s *BillingSession) validateMeasuredWalletRefund(receipt model.BillingFinalization) error {
	if s.accountAdmission == nil || s.settlementRecovery == nil || s.realtime != nil || s.taskOwned ||
		!hasAccountAdmissionWalletProof(s.accountAdmission.fundingProof, s.funding) ||
		!s.hasOriginalAccountAdmissionIdentity() || receipt.Source != BillingSourceWallet ||
		receipt.RequestID != s.accountAdmission.authorization.RequestID || receipt.UserID != s.accountAdmission.authorization.UserID ||
		receipt.TokenID != s.accountAdmission.authorization.TokenID || receipt.TokenFingerprint != s.accountAdmission.authorization.TokenFingerprint ||
		receipt.PreConsumed != s.preConsumedQuota || receipt.SourceHeld != receipt.PreConsumed || receipt.TokenHeld != receipt.PreConsumed {
		return model.ErrBillingAccountAdmissionUnavailable
	}
	policy, policyOK := s.funding.(moneyport.SettlementPolicyReporter)
	provider, receiptOK := s.funding.(moneyport.FundingReceipt)
	if !policyOK || !receiptOK || !slices.Equal(policy.SettlementAccountOrder(), s.settlementRecovery.AccountOrder) {
		return model.ErrBillingAccountAdmissionUnavailable
	}
	remaining := map[string]int{"paid": receipt.Paid, "bonus": receipt.Bonus, "reward": receipt.Reward}
	seen := make(map[string]bool, 3)
	for _, share := range provider.Receipt() {
		original, known := remaining[share.Account]
		if !known || seen[share.Account] || share.Amount <= 0 || share.Amount > common.MaxQuota || share.Amount != original {
			return model.ErrBillingAccountAdmissionUnavailable
		}
		seen[share.Account] = true
		remaining[share.Account] = 0
	}
	for _, amount := range remaining {
		if amount != 0 {
			return model.ErrBillingAccountAdmissionUnavailable
		}
	}
	return nil
}

// Convert acknowledged output only. This value hydrates the original funding
// object after COMMIT; it cannot be used as evidence by the model transaction.
func measuredWalletRefundResult(refund model.BillingWalletRefundSettlement) moneyport.SettlementResult {
	if !refund.Applied || refund.Ledger == nil {
		return moneyport.SettlementResult{}
	}
	result := moneyport.SettlementResult{TotalAfter: refund.Ledger.TotalAfter, ReceiptKnown: true}
	for _, share := range refund.Outstanding {
		result.SourceHeld += share.Amount
		result.OutstandingShares = append(result.OutstandingShares, moneyport.AccountShare{Account: string(share.Account), Amount: share.Amount})
	}
	for _, row := range refund.Ledger.Rows {
		if row.Delta > 0 {
			result.CreditShares = append(result.CreditShares, moneyport.AccountShare{Account: row.Account, Amount: row.Delta})
		}
	}
	return result
}
