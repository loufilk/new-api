package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// BillingWalletRefundSettlement contains acknowledged results only. The held
// source and token receipt remain unchanged; these shares describe the wallet
// principal after the measured settlement. None of this is reusable SQL proof.
type BillingWalletRefundSettlement struct {
	Applied     bool
	Ledger      *LedgerResult
	Outstanding []LedgerShare
}

// SettleMeasuredWalletRefund is the fixed PostgreSQL settlement body for a
// measured wallet charge below its equal original source/Key hold. It accepts
// no funding or accounting callback. The service selects it only for its exact
// built-in account-admission wallet and frozen recovery policy; other sources,
// unmeasured work and custom funding retain their existing transaction APIs.
//
// Intent, owner serialization, replay, original Key, usage and projection use
// the same durable contracts as SettleRecoverableBillingFinalization. The only
// shared reads are private to this invocation before any financial mutation.
func SettleMeasuredWalletRefund(ctx context.Context, receipt BillingFinalization, actual int, recovery BillingSettlementRecovery) (BillingWalletRefundSettlement, error) {
	var result BillingWalletRefundSettlement
	if ctx == nil {
		return result, billingRefundReviewError("receipt_invalid", "missing wallet refund settlement context")
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if ordinaryBillingAdmissionMainPool(DB) == nil ||
		receipt.Source != "wallet" || receipt.PreConsumed <= 0 || receipt.SourceHeld != receipt.PreConsumed ||
		receipt.TokenID <= 0 || receipt.TokenHeld != receipt.PreConsumed || actual < 0 || actual >= receipt.PreConsumed {
		return result, billingRefundReviewError("receipt_invalid", "invalid measured wallet refund settlement")
	}
	recovery.AccountOrder = append([]string(nil), recovery.AccountOrder...)
	if err := recovery.validate(receipt); err != nil {
		return result, err
	}
	applied, err := settleBillingFinalization(ctx, receipt, actual, &recovery, false, nil, &result)
	if err != nil || !applied {
		// A prepared result cannot acknowledge a rolled-back or uncertain COMMIT.
		return BillingWalletRefundSettlement{}, err
	}
	result.Applied = true
	return result, nil
}

type billingWalletLedgerOperation struct {
	header  *BalanceLedgerOperation
	details []BalanceLedger
}

// This object never crosses a callback, write, transaction return or package
// boundary. It shares locked operation reads between the ORIGINAL-held and
// canonical-net validators, both of which must succeed independently.
type billingWalletLedgerSnapshot struct {
	native     *sql.Tx
	operations map[string]billingWalletLedgerOperation
}

func (snapshot *billingWalletLedgerSnapshot) operation(tx *gorm.DB, key string) (*BalanceLedgerOperation, []BalanceLedger, error) {
	if snapshot == nil {
		return loadLedgerOperation(lockForUpdate(tx), key)
	}
	if tx != nil && tx.Statement != nil && tx.Statement.Context != nil && tx.Statement.Context.Err() != nil {
		return nil, nil, tx.Statement.Context.Err()
	}
	native, err := billingAccountAdmissionNativeTx(tx)
	if err != nil || native != snapshot.native || snapshot.operations == nil {
		return nil, nil, billingRefundReviewError("source_evidence", "wallet evidence transaction changed")
	}
	if operation, exists := snapshot.operations[key]; exists {
		return operation.header, operation.details, nil
	}
	header, details, err := loadLedgerOperation(lockForUpdate(tx), key)
	if err != nil {
		return nil, nil, err
	}
	snapshot.operations[key] = billingWalletLedgerOperation{header: header, details: details}
	return header, details, nil
}

func settleMeasuredWalletRefundTx(tx *gorm.DB, owner *BillingFinalization, actual int, recovery BillingSettlementRecovery, timing *walletLockTiming) (BillingWalletRefundSettlement, error) {
	var result BillingWalletRefundSettlement
	native, err := billingAccountAdmissionNativeTx(tx)
	if err != nil || owner == nil || owner.Source != "wallet" || owner.State != BillingSettlementReview ||
		owner.PreConsumed <= 0 || owner.SourceHeld != owner.PreConsumed || owner.TokenID <= 0 ||
		owner.TokenHeld != owner.PreConsumed || owner.ActualQuota != actual || actual < 0 || actual >= owner.PreConsumed {
		return result, billingRefundReviewError("receipt_invalid", "invalid measured wallet refund owner")
	}
	if err := recovery.validate(*owner); err != nil {
		return result, err
	}
	encoded, err := common.Marshal(recovery)
	if err != nil || owner.SettlementRecovery != string(encoded) {
		return result, billingRefundReviewError("recovery_mismatch", "billing recovery snapshot mismatch")
	}
	if err := timing.lockFinancialUser(tx, owner.UserID); err != nil {
		return result, err
	}
	var user User
	if err := lockForUpdate(tx).First(&user, owner.UserID).Error; err != nil {
		return result, err
	}
	var rows []BalanceLedger
	if err := lockForUpdate(tx).Where("user_id = ? AND reference_type = ? AND reference_id = ?", owner.UserID, "relay", owner.RequestID).
		Order("id").Find(&rows).Error; err != nil {
		return result, err
	}
	snapshot := &billingWalletLedgerSnapshot{native: native, operations: make(map[string]billingWalletLedgerOperation)}
	if err := validateBillingWalletSourceRowsTx(tx, owner, rows, snapshot); err != nil {
		return result, err
	}
	outstanding, err := walletRequestReceiptRowsTx(tx, owner.UserID, owner.RequestID, rows, snapshot)
	if err != nil {
		return result, err
	}
	// End the shared read phase before any wallet, bonus-source or token write.
	// No supplied callback can inspect or retain the object above.
	snapshot.native, snapshot.operations = nil, nil
	amount := owner.PreConsumed - actual
	total := sharesTotal(outstanding)
	if total != owner.SourceHeld {
		return result, billingRefundReviewError("source_evidence", "wallet outstanding receipt changed")
	}
	shares, err := AllocateWalletRefund(outstanding, nil, amount)
	if err != nil {
		return result, err
	}
	entry := LedgerEntry{
		UserId: owner.UserID, Account: AccountPaid, Reason: LedgerReasonBillingSettle,
		ReferenceType: "relay", ReferenceId: owner.RequestID, RequestId: owner.RequestID,
		IdempotencyKey: fmt.Sprintf("billing:settle_refund:%s:%d", owner.RequestID, amount),
		Delta:          amount, CreditShares: append([]LedgerShare(nil), shares...),
	}
	if err := validateCreditSharesEntry(entry, shares); err != nil {
		return result, err
	}
	ledger, err := applyLedgerToLockedUserTx(tx, &user, entry, entry.IdempotencyKey, ledgerOpCredit, func(*gorm.DB, *User) ([]accountDelta, error) {
		return sharesToDeltas(shares)
	})
	if err != nil {
		return result, err
	}
	if ledger == nil || ledger.Replayed {
		return result, errors.New("source settlement exists without atomic terminal owner")
	}
	remaining, err := AllocateWalletRefund(outstanding, shares, total-amount)
	if err != nil {
		return result, err
	}
	if err := ApplyBillingTokenDeltaTx(tx, owner, amount); err != nil {
		return result, err
	}
	if err := applyMeasuredWalletRefundUsageTx(tx, owner.UserID, recovery.ChannelID, actual); err != nil {
		return result, err
	}
	result.Ledger, result.Outstanding = ledger, remaining
	return result, nil
}
