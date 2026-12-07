package model

import (
	"context"

	"gorm.io/gorm"
)

// Settle is a sealed lab facade, not a registered recovery worker. Each call
// owns exactly one outer transaction for one original request. A caller's
// existing transaction is rejected by validate before any row is locked.
// Do not turn this into a loop inside one transaction: owner->grant->another
// owner can invert another worker's owner->grant lock order.
//
// Only immutable original terminal evidence can settle. Unknown delivery,
// review, missing evidence or changed identity cannot release funds or debit
// the root wallet. A replay acknowledges the original immutable event only.
// Any failure, including cancellation or a lost COMMIT response, returns no
// receipt. It is not rollback proof: resolve using the original request ID,
// never by dispatching again, refunding or switching billing paths.
func (s *PaidLaneV1Store) Settle(ctx context.Context, ref PaidLaneV1OwnerRef) (PaidLaneV1Receipt, error) {
	if err := s.validate(ctx, ref); err != nil {
		return PaidLaneV1Receipt{}, err
	}
	var receipt PaidLaneV1Receipt
	err := s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		cap, err := s.ownerMutationCapability(tx)
		if err != nil {
			return err
		}
		receipt, err = settleBillingLaneV1ObservedTx(tx, cap, ref)
		if err != nil {
			return err
		}
		if receipt.Committed || receipt.State != "lane_settled_v1" || receipt.AccountingEventID != ref.RequestID {
			return errBillingLaneV1Plan
		}
		return nil
	})
	if err != nil {
		return PaidLaneV1Receipt{}, err
	}
	if err = ctx.Err(); err != nil {
		return PaidLaneV1Receipt{}, err
	}
	receipt.Committed = true
	return receipt, nil
}
