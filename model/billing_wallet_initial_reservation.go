package model

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// Receipt and Attempt retain the ordinary reservation's recovery semantics,
// including a fresh prepared owner after an uncertain COMMIT. TotalAfter is
// published only for an acknowledged, freshly applied initial reservation.
type BillingWalletInitialReservation struct {
	Receipt    BillingFinalization
	Attempt    BillingReservationAttempt
	TotalAfter int
}

// ReserveInitialWalletWithAccountAdmission is the fixed native wallet/Key body
// for a selected account's first positive hold. The service must first prove
// its exact built-in wallet composition and original frozen debit order.
// Neither a funding callback nor a caller-supplied User can enter this body.
// Existing owners still pass through the original fresh policy/cap readback;
// they do not produce an acknowledged initial result or dispatch authority.
func ReserveInitialWalletWithAccountAdmission(ctx context.Context, authorization BillingFinalization, target int, expected BillingAccountAdmissionPolicy, accountOrder []string, tokenUnlimited bool) (BillingWalletInitialReservation, error) {
	var result BillingWalletInitialReservation
	if ctx == nil || ctx.Err() != nil || !expected.validForUser(authorization.UserID) ||
		authorization.Source != "wallet" || authorization.TokenID <= 0 || authorization.TokenFingerprint == "" ||
		target <= 0 || target > common.MaxQuota || !validInitialWalletOrder(accountOrder) {
		return result, ErrBillingAccountAdmissionUnavailable
	}
	original := BillingFinalization{RequestID: authorization.RequestID, UserID: authorization.UserID,
		Source: authorization.Source, TokenID: authorization.TokenID, TokenFingerprint: authorization.TokenFingerprint}
	if authorization != original || original.validate() != nil {
		// The caller supplies original authorization, never staged principal,
		// a previous token hold, recovery metadata or a mutable owner snapshot.
		return result, ErrBillingAccountAdmissionUnavailable
	}
	plan := &billingInitialWalletPlan{tokenUnlimited: tokenUnlimited}
	for _, account := range accountOrder {
		plan.order = append(plan.order, LedgerAccount(account))
	}
	var err error
	result.Receipt, result.Attempt, err = reserveBillingFinalizationWithAdmission(ctx, authorization, nil, target, nil, nil, &expected, plan)
	if err == nil && result.Attempt.Applied && result.Attempt.FreshInitialPrepared {
		result.TotalAfter = plan.totalAfter
	}
	return result, err
}

func validInitialWalletOrder(order []string) bool {
	return len(order) == 2 && order[0] == string(AccountReward) && order[1] == string(AccountPaid) ||
		len(order) == 3 && order[0] == string(AccountBonus) && order[1] == string(AccountReward) && order[2] == string(AccountPaid)
}

// These values are private to one reservation invocation. The balance snapshot
// is local to its transaction and is never placed in this plan.
type billingInitialWalletPlan struct {
	order          []LedgerAccount
	tokenUnlimited bool
	totalAfter     int
}

type billingWalletInitialLedgerPlan struct {
	order []LedgerAccount
}

func reserveInitialWalletTx(tx *gorm.DB, user *User, owner *BillingFinalization, target int, plan *billingInitialWalletPlan) error {
	if _, err := billingAccountAdmissionNativeTx(tx); err != nil {
		return err
	}
	if plan == nil || user == nil || owner == nil || owner.UserID != user.Id || owner.Source != "wallet" ||
		owner.TokenID <= 0 || owner.TokenFingerprint == "" || target <= 0 || target > common.MaxQuota ||
		owner.SourceHeld != 0 || owner.TokenHeld != 0 || owner.Paid != 0 || owner.Bonus != 0 || owner.Reward != 0 {
		return ErrBillingAccountAdmissionUnavailable
	}
	entry := LedgerEntry{
		UserId: owner.UserID, Delta: target, Reason: LedgerReasonBillingPreConsume,
		ReferenceType: "relay", ReferenceId: owner.RequestID, RequestId: owner.RequestID,
		IdempotencyKey: "billing:preconsume:" + owner.RequestID,
		DebitOrder:     append([]LedgerAccount(nil), plan.order...),
	}
	if err := validateDebitEntry(entry, entry.DebitOrder); err != nil {
		return err
	}
	ledger, err := applyLedgerToLockedUserPlanTx(tx, user, entry, entry.IdempotencyKey, ledgerOpDebit, nil, nil,
		&billingWalletInitialLedgerPlan{order: entry.DebitOrder})
	if err != nil {
		return err
	}
	// The ledger write ends the shared User snapshot's lifetime. Re-read the
	// original canonical NET receipt, including prior refunds/independent fees;
	// never reconstruct refundable principal from this debit's gross rows.
	shares, err := WalletRequestReceiptTx(tx, owner.UserID, owner.RequestID)
	if err != nil {
		return err
	}
	if ledger == nil || ledger.Replayed {
		return errors.New("source reservation exists without its atomic held receipt")
	}
	if sharesTotal(shares) != target || ledger.TotalAfter < 0 || ledger.TotalAfter > common.MaxWalletQuota-target {
		return ErrBillingAccountAdmissionUnavailable
	}
	owner.SourceHeld, owner.Paid, owner.Bonus, owner.Reward = target, 0, 0, 0
	for _, share := range shares {
		switch share.Account {
		case AccountPaid:
			owner.Paid += share.Amount
		case AccountBonus:
			owner.Bonus += share.Amount
		case AccountReward:
			owner.Reward += share.Amount
		default:
			return errors.New("unknown wallet reservation account")
		}
	}
	if err := ReserveBillingTokenTx(tx, owner, target, plan.tokenUnlimited); err != nil {
		return err
	}
	owner.TokenHeld = target
	plan.totalAfter = ledger.TotalAfter
	return nil
}

func maintainInitialWalletBonusTx(tx *gorm.DB, user *User, entry LedgerEntry) error {
	if user.QuotaBonus != 0 || user.QuotaReward != 0 {
		return maintainLedgerBonusSourcesTx(tx, user, entry)
	}
	// The fixed refund's native proof observes the same complete source sets.
	// Consume it here, at the original maintenance point under the original
	// User lock. Missing/nonempty sources retain their complete original path.
	empty, err := measuredWalletRefundEmptyBonusTx(tx, user)
	if err != nil {
		return err
	}
	if empty {
		return nil
	}
	return maintainLedgerBonusSourcesTx(tx, user, entry)
}
