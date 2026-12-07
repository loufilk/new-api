package model

import (
	"database/sql"
	"errors"
	"sync/atomic"

	"gorm.io/gorm"
)

// Only a live Store callback that owns the outer native transaction creates
// this scope. It is a stack-local capability copy, never stored on the shared
// Store/runtime or accepted from a caller's existing transaction.
type billingLaneV1OwnerMutation struct {
	runtime *FundedLaneRuntimeV1
	tx      *sql.Tx
	used    atomic.Bool
}

func (s *PaidLaneV1Store) ownerMutationCapability(tx *gorm.DB) (billingLaneV1LabCapability, error) {
	cap := s.cap
	if cap.runtime == nil {
		return cap, nil // The independently sealed fixture keeps its savepoint.
	}
	if !cap.runtime.valid() || cap.runtime.store != s || cap.runtime.main != s.db ||
		tx == nil || tx.Config == nil || tx.Statement == nil || tx.Error != nil || tx.DisableNestedTransaction ||
		tx.Config.ConnPool != cap.runtime.pool {
		return billingLaneV1LabCapability{}, ErrFundedLaneV1Unavailable
	}
	native, ok := tx.Statement.ConnPool.(*sql.Tx)
	if !ok || native == nil {
		return billingLaneV1LabCapability{}, ErrFundedLaneV1Unavailable
	}
	cap.ownerMutation = &billingLaneV1OwnerMutation{runtime: cap.runtime, tx: native}
	return cap, nil
}

// Four one-owner Store mutations already own a complete outer transaction.
// They need no success-path savepoint round trips. The primitive still performs
// its complete authority check before entering this wrapper. All other callers
// retain the original savepoint and recoverable-inner-error contract.
func withBillingLaneV1OwnerMutation(tx *gorm.DB, cap billingLaneV1LabCapability, apply func(*gorm.DB) error) (err error) {
	if cap.ownerMutation == nil {
		return withBillingLaneV1Savepoint(tx, apply)
	}
	scope := cap.ownerMutation
	if cap.isolatedFixture || cap.runtime == nil || !cap.runtime.valid() || scope.runtime != cap.runtime ||
		tx == nil || tx.Config == nil || tx.Statement == nil || tx.Error != nil || tx.DisableNestedTransaction ||
		tx.Config.ConnPool != cap.runtime.pool || tx.Statement.ConnPool != scope.tx || apply == nil {
		return ErrFundedLaneV1Unavailable
	}
	if !scope.used.CompareAndSwap(false, true) {
		return ErrFundedLaneV1Unavailable
	}
	success := false
	defer func() {
		if !success {
			// Abort the original native transaction on a business error or
			// panic. Even a caller that catches the error cannot commit partial
			// owner/grant/evidence writes. Panic propagation remains unchanged.
			err = errors.Join(err, tx.Rollback().Error)
		}
	}()
	err = apply(tx.Session(&gorm.Session{NewDB: true}))
	success = err == nil
	return err
}
