package model

import (
	"context"
	"crypto/sha256"
	"database/sql"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"gorm.io/gorm"
)

// PaidLaneV1OwnerRef transports original identity, never a usable Key. This
// DTO is used by the trusted billing adapters; it is not a request payload.
type PaidLaneV1OwnerRef struct {
	RequestID, LaneID              string
	Epoch, Generation              int64
	UserID, TokenID                int
	TokenFingerprint               string `json:"-"`
	TokenRevision, UserAuthVersion int64
	UserRevision                   int64
	QuoteDigest                    [sha256.Size]byte `json:"-"`
	Reserved                       int
}

func (r PaidLaneV1OwnerRef) binding() billingLaneV1Binding {
	return billingLaneV1Binding{LaneID: r.LaneID, Epoch: r.Epoch, Generation: r.Generation,
		UserID: r.UserID, TokenID: r.TokenID, TokenFingerprint: r.TokenFingerprint,
		TokenRevision: r.TokenRevision, UserAuthVersion: r.UserAuthVersion, UserRevision: r.UserRevision}
}

func (r PaidLaneV1OwnerRef) valid() bool {
	return r.binding().valid() && billingLaneV1ID.MatchString(r.RequestID) &&
		r.Reserved > 0 && r.Reserved <= common.MaxQuota && r.QuoteDigest != [sha256.Size]byte{}
}

// A true Committed only attests successful completion of the store's own
// outermost transaction. For Lookup this is a read-only ACK, not a write.
// Reserve and Lookup do not return an AccountingEventID. Settle may prepare
// one before COMMIT; that ID alone proves neither commit nor live projection.
// Only Settle's successful outer ACK confirms its exact original settlement.
// No receipt grants send permission or implies counters were projected.
type PaidLaneV1Receipt struct {
	Owner             PaidLaneV1OwnerRef
	Quote             []byte `json:"-"`
	State             string
	Actual            int
	AccountingEventID string
	Committed         bool
	Replayed          bool
}

// PaidLaneV1OwnerStore exposes only hold and original-owner readback. A read
// failure (including not found) is not proof an ambiguous write rolled back.
// All callers must keep the same request ID and never fall through to wallet.
type PaidLaneV1OwnerStore interface {
	Reserve(context.Context, PaidLaneV1OwnerRef, []byte, string) (PaidLaneV1Receipt, error)
	Lookup(context.Context, PaidLaneV1OwnerRef) (PaidLaneV1Receipt, error)
}

// PaidLaneV1Store is the internal transaction facade shared by two separately
// qualified capabilities. Its zero value is unusable. Live callers obtain the
// FundedLaneRuntimeV1 wrapper only after independent database/role/epoch checks.
type PaidLaneV1Store struct {
	db  *gorm.DB
	cap billingLaneV1LabCapability
}

var _ PaidLaneV1OwnerStore = (*PaidLaneV1Store)(nil)

func (s *PaidLaneV1Store) validate(ctx context.Context, ref PaidLaneV1OwnerRef) error {
	if err := s.validateDatabase(ctx); err != nil {
		return err
	}
	if !ref.valid() {
		return errBillingLaneV1Owner
	}
	return nil
}

func (s *PaidLaneV1Store) validateDatabase(ctx context.Context) error {
	if ctx == nil || s == nil || (s.cap.runtime == nil && !s.cap.isolatedFixture) || s.db == nil || s.db.Config == nil || s.db.Statement == nil ||
		s.db.Dialector == nil || s.db.Dialector.Name() != "postgres" || s.db.DryRun || s.db.Error != nil ||
		s.db.DisableNestedTransaction || s.db.Statement.ConnPool == nil || (s.cap.runtime == nil && common.RedisEnabled) {
		return errBillingLaneV1Sealed
	}
	// Transaction on an existing GORM transaction can execute only a savepoint.
	// Never turn that successful savepoint into a committed external receipt.
	if _, isTx := s.db.Statement.ConnPool.(gorm.TxCommitter); isTx {
		return errBillingLaneV1Sealed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

func paidLaneV1ReceiptFromOwner(ref PaidLaneV1OwnerRef, owner billingLaneV1Owner, replayed bool) (PaidLaneV1Receipt, error) {
	if owner.RequestID != ref.RequestID || !owner.matches(ref.binding()) || owner.SourceHeld != ref.Reserved {
		return PaidLaneV1Receipt{}, errBillingLaneV1Owner
	}
	quote, digest, err := paidlanequote.Canonicalize(owner.Quote)
	if err != nil || digest != ref.QuoteDigest {
		return PaidLaneV1Receipt{}, errBillingLaneV1Owner
	}
	return PaidLaneV1Receipt{Owner: ref, Quote: quote, State: owner.State, Actual: owner.ActualQuota, Replayed: replayed}, nil
}

func (s *PaidLaneV1Store) Reserve(ctx context.Context, ref PaidLaneV1OwnerRef, raw []byte, clientIP string) (PaidLaneV1Receipt, error) {
	if err := s.validate(ctx, ref); err != nil {
		return PaidLaneV1Receipt{}, err
	}
	var receipt PaidLaneV1Receipt
	err := s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		cap, err := s.ownerMutationCapability(tx)
		if err != nil {
			return err
		}
		owner, replayed, err := reserveBillingLaneV1OwnerTx(tx, cap, ref.binding(), ref.RequestID, ref.Reserved, raw, ref.QuoteDigest, clientIP)
		if err != nil {
			return err
		}
		receipt, err = paidLaneV1ReceiptFromOwner(ref, owner, replayed)
		return err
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

func (s *PaidLaneV1Store) Lookup(ctx context.Context, ref PaidLaneV1OwnerRef) (PaidLaneV1Receipt, error) {
	if err := s.validate(ctx, ref); err != nil {
		return PaidLaneV1Receipt{}, err
	}
	var receipt PaidLaneV1Receipt
	err := s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		if err := requireBillingLaneV1AuthorityTx(tx, s.cap); err != nil {
			return err
		}
		// Do not check current policy, credential state or spendable budget.
		// Those may change after a hold. This reads the exact original owner;
		// it does not prove an absent/unknown request was never dispatched.
		var owner billingLaneV1Owner
		if err := tx.Table("public.billing_finalizations").Where("request_id = ?", ref.RequestID).Take(&owner).Error; err != nil {
			return err
		}
		var err error
		receipt, err = paidLaneV1ReceiptFromOwner(ref, owner, true)
		return err
	}, paidLaneV1ReadOptions(s.cap))
	if err != nil {
		return PaidLaneV1Receipt{}, err
	}
	if err = ctx.Err(); err != nil {
		return PaidLaneV1Receipt{}, err
	}
	receipt.Committed = true
	return receipt, nil
}

func paidLaneV1ReadOptions(cap billingLaneV1LabCapability) *sql.TxOptions {
	if cap.runtime != nil {
		return &sql.TxOptions{}
	}
	return &sql.TxOptions{ReadOnly: true}
}
