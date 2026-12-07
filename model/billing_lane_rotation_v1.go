package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"gorm.io/gorm"
)

var errBillingLaneV1RotationPending = errors.New("original lane still has unmeasured or unresolved owners")

// Private isolated coordinator. The intent fixes original identity and both
// money operation IDs before stopping admission. It never carries a mutable
// balance, a new price, a refreshed credential or a permission to dispatch.
type billingLaneV1RotationIntent struct {
	RotationID                string               `gorm:"primaryKey"`
	Binding                   billingLaneV1Binding `gorm:"embedded"`
	OriginalFundingTransferID string
	ReturnID                  string
	NextTransferID            string
	NextAmount                int
	LeaseSeconds              int64
	Signature                 string
}

type billingLaneV1RotationFunding struct {
	RotationID            string `gorm:"primaryKey"`
	NextTransferID        string
	LaneID                string
	FundingEpoch          int64
	InitialLeaseExpiresAt int64
}

type paidLaneV1RotationReceipt struct {
	RotationID            string
	Next                  PaidLaneV1GrantRef
	FundingTransferID     string
	InitialLeaseExpiresAt int64
	Committed, Replayed   bool
}

func (p billingLaneV1RotationIntent) signature() (string, error) {
	if !p.Binding.valid() || p.Binding.Epoch == math.MaxInt64 || p.Binding.Generation == math.MaxInt64 ||
		!billingLaneV1ID.MatchString(p.RotationID) || !billingLaneV1ID.MatchString(p.OriginalFundingTransferID) ||
		!billingLaneV1ID.MatchString(p.ReturnID) || !billingLaneV1ID.MatchString(p.NextTransferID) ||
		p.NextTransferID == p.OriginalFundingTransferID || p.NextAmount < 1 || p.NextAmount > common.MaxQuota ||
		p.LeaseSeconds < 1 || p.LeaseSeconds > 86400 {
		return "", errBillingLaneV1Plan
	}
	raw, err := common.Marshal(struct {
		Version                   int
		Kind                      string
		RotationID                string
		Binding                   billingLaneV1Binding
		OriginalFundingTransferID string
		ReturnID, NextTransferID  string
		NextAmount                int
		LeaseSeconds              int64
	}{1, "sealed_paid_lane_rotation", p.RotationID, p.Binding, p.OriginalFundingTransferID, p.ReturnID, p.NextTransferID, p.NextAmount, p.LeaseSeconds})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}

func (p billingLaneV1RotationIntent) nextBinding() billingLaneV1Binding {
	b := p.Binding
	b.Epoch++
	b.Generation++
	return b // signature() checked overflow; authorization is re-read at funding
}

func loadBillingLaneV1RotationTx(tx *gorm.DB, id string) (billingLaneV1RotationIntent, error) {
	var p billingLaneV1RotationIntent
	if !billingLaneV1ID.MatchString(id) {
		return p, errBillingLaneV1Owner
	}
	if err := tx.Session(&gorm.Session{NewDB: true}).Table("public.billing_lane_rotation_intents_v1").Where("rotation_id=?", id).Take(&p).Error; err != nil {
		return p, err
	}
	signature, err := p.signature()
	if err != nil || signature != p.Signature {
		return billingLaneV1RotationIntent{}, errBillingLaneV1Owner
	}
	return p, nil
}

// Intent and stop commit atomically. A failed or ambiguous outer COMMIT gives
// no acknowledgement; repeat this exact intent, never pick fresh money IDs.
func (s *PaidLaneV1Store) beginRotation(ctx context.Context, p billingLaneV1RotationIntent) (bool, error) {
	if err := s.validateDatabase(ctx); err != nil {
		return false, err
	}
	signature, err := p.signature()
	if err != nil || p.Signature != "" && p.Signature != signature {
		return false, errBillingLaneV1Owner
	}
	p.Signature = signature
	freshIntent := false
	err = s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		if err := requireBillingLaneV1OwnerFixtureTx(tx, s.cap); err != nil {
			return err
		}
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", groupNamespaceAdvisoryLockID).Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL row_security=off").Error; err != nil {
			return err
		}
		stored, err := loadBillingLaneV1RotationTx(tx, p.RotationID)
		if err == nil {
			if stored != p {
				return errBillingLaneV1Owner
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if _, err := stopBillingLaneV1GrantTx(tx, p.Binding); err != nil {
			return err
		}
		var fundingID string
		if err := tx.Session(&gorm.Session{NewDB: true}).Table("public.billing_lane_grants_v1").Select("funding_transfer_id").
			Where("lane_id=? AND funding_epoch=?", p.Binding.LaneID, p.Binding.Epoch).Scan(&fundingID).Error; err != nil {
			return err
		}
		if fundingID != p.OriginalFundingTransferID {
			return errBillingLaneV1Owner
		}
		if err := tx.Session(&gorm.Session{NewDB: true}).Table("public.billing_lane_rotation_intents_v1").Create(&p).Error; err != nil {
			return err
		}
		freshIntent = true
		return nil
	})
	if err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return freshIntent, nil
}

// Each recovered owner uses its own outer transaction. Never hold a first
// grant lock while reaching for a second owner. Stopped held owners can only
// use the existing never-dispatched cancellation primitive; observed owners
// require their immutable native usage. Sent/unknown/review owners stay held.
func (s *PaidLaneV1Store) recoverRotationOwners(ctx context.Context, p billingLaneV1RotationIntent) error {
	var owners []billingLaneV1Owner
	err := s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		if err := requireBillingLaneV1OwnerFixtureTx(tx, s.cap); err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL row_security=off").Error; err != nil {
			return err
		}
		return tx.Session(&gorm.Session{NewDB: true}).Table("public.billing_finalizations").
			Where("lane_id_v1=? AND lane_epoch_v1=?", p.Binding.LaneID, p.Binding.Epoch).
			Order("request_id COLLATE \"C\"").Limit(billingLaneV1OwnerCapacity + 1).Find(&owners).Error
	})
	if err != nil {
		return err
	}
	if len(owners) > billingLaneV1OwnerCapacity {
		return errBillingLaneV1Owner
	}
	pending := false
	for _, owner := range owners {
		if !owner.matches(p.Binding) {
			return errBillingLaneV1Owner
		}
		_, digest, err := paidlanequote.Canonicalize(owner.Quote)
		if err != nil {
			return err
		}
		b := p.Binding
		ref := PaidLaneV1OwnerRef{RequestID: owner.RequestID, LaneID: b.LaneID, Epoch: b.Epoch, Generation: b.Generation,
			UserID: b.UserID, TokenID: b.TokenID, TokenFingerprint: b.TokenFingerprint, TokenRevision: b.TokenRevision,
			UserAuthVersion: b.UserAuthVersion, UserRevision: b.UserRevision, QuoteDigest: digest, Reserved: owner.SourceHeld}
		switch owner.State {
		case "lane_held_v1":
			_, err = s.CancelBeforeDispatch(ctx, ref)
		case "lane_observed_v1":
			_, err = s.Settle(ctx, ref)
		case "lane_settled_v1", "lane_refunded_v1":
		case "lane_dispatched_v1", "lane_unknown_v1", "lane_review_v1":
			pending = true
		default:
			return errBillingLaneV1Owner
		}
		if err != nil {
			return err
		}
	}
	if pending {
		return errBillingLaneV1RotationPending
	}
	return nil
}

func verifyBillingLaneV1RotationCloseTx(tx *gorm.DB, p billingLaneV1RotationIntent) error {
	fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
	var used billingLaneV1UsedReturn
	usedErr := fresh().Table("public.billing_lane_used_returns_v1").Where("return_id=?", p.ReturnID).Take(&used).Error
	var unused billingLaneV1Return
	unusedErr := fresh().Table("public.billing_lane_returns_v1").Where("return_id=?", p.ReturnID).Take(&unused).Error
	if usedErr == nil && errors.Is(unusedErr, gorm.ErrRecordNotFound) {
		return verifyBillingLaneV1UsedReturnReplayTx(tx, used, p.Binding, p.ReturnID, p.OriginalFundingTransferID)
	}
	if unusedErr == nil && errors.Is(usedErr, gorm.ErrRecordNotFound) {
		return verifyBillingLaneV1ReturnReplayTx(tx, unused, p.Binding, p.OriginalFundingTransferID)
	}
	return errBillingLaneV1Owner
}

// Resume is a bounded coordinator, not a dispatch/retry loop. Its stable
// immutable intent is the only input. A native transaction failure returns no
// final receipt even when earlier independent progress is durably committed.
func (s *PaidLaneV1Store) resumeRotation(ctx context.Context, id string) (paidLaneV1RotationReceipt, error) {
	if err := s.validateDatabase(ctx); err != nil {
		return paidLaneV1RotationReceipt{}, err
	}
	var p billingLaneV1RotationIntent
	err := s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		if err := requireBillingLaneV1OwnerFixtureTx(tx, s.cap); err != nil {
			return err
		}
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", groupNamespaceAdvisoryLockID).Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL row_security=off").Error; err != nil {
			return err
		}
		var err error
		p, err = loadBillingLaneV1RotationTx(tx, id)
		if err != nil {
			return err
		}
		_, err = stopBillingLaneV1GrantTx(tx, p.Binding)
		return err
	})
	if err != nil {
		return paidLaneV1RotationReceipt{}, err
	}
	if err = s.recoverRotationOwners(ctx, p); err != nil {
		return paidLaneV1RotationReceipt{}, err
	}
	// The stopped grant forbids fresh owners. row_security=off makes this
	// choice fail rather than mistake filtered history for a never-used grant.
	err = s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		if err := requireBillingLaneV1OwnerFixtureTx(tx, s.cap); err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL row_security=off").Error; err != nil {
			return err
		}
		hasOwner, err := billingLaneV1ReturnHasRetainedOwnerTx(tx, p.Binding)
		if err != nil {
			return err
		}
		if hasOwner {
			_, _, err = closeUsedPaidLaneGrantV1Tx(tx, s.cap, p.Binding, p.ReturnID, p.OriginalFundingTransferID)
		} else {
			_, _, err = returnUnusedPaidLaneGrantV1Tx(tx, s.cap, p.Binding, p.ReturnID, p.OriginalFundingTransferID)
		}
		return err
	})
	if err != nil {
		return paidLaneV1RotationReceipt{}, err
	}
	return s.fundRotation(ctx, p.RotationID)
}

func (s *PaidLaneV1Store) fundRotation(ctx context.Context, id string) (paidLaneV1RotationReceipt, error) {
	if err := s.validateDatabase(ctx); err != nil {
		return paidLaneV1RotationReceipt{}, err
	}
	var p billingLaneV1RotationIntent
	var completion billingLaneV1RotationFunding
	replayed := false
	err := s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		if err := requireBillingLaneV1OwnerFixtureTx(tx, s.cap); err != nil {
			return err
		}
		// Match funding/close order. Never acquire namespace after locking the
		// intent: another coordinator must not hold that row across a root wait.
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", groupNamespaceAdvisoryLockID).Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL row_security=off").Error; err != nil {
			return err
		}
		var err error
		p, err = loadBillingLaneV1RotationTx(tx, id)
		if err != nil {
			return err
		}
		if err := verifyBillingLaneV1RotationCloseTx(tx, p); err != nil {
			return err
		}
		fresh := func() *gorm.DB { return tx.Session(&gorm.Session{NewDB: true}) }
		err = fresh().Table("public.billing_lane_rotation_fundings_v1").Where("rotation_id=?", p.RotationID).Take(&completion).Error
		if err == nil {
			if completion.NextTransferID != p.NextTransferID || completion.LaneID != p.Binding.LaneID || completion.FundingEpoch != p.Binding.Epoch+1 || completion.InitialLeaseExpiresAt <= 0 {
				return errBillingLaneV1Owner
			}
			replayed = true
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		} else {
			// A pre-existing exact funding receipt may be recognized after an
			// external caller used this reserved operation ID; its own initial
			// lease is authoritative. Never replace it with now+TTL on replay.
			var original billingLaneV1Transfer
			findErr := fresh().Table("public.billing_lane_transfers_v1").Where("transfer_id=?", p.NextTransferID).Take(&original).Error
			var lease int64
			if findErr == nil {
				lease = original.InitialLeaseExpiresAt
			} else if errors.Is(findErr, gorm.ErrRecordNotFound) {
				var now int64
				if err := fresh().Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
					return err
				}
				if now <= 0 || now > math.MaxInt64-p.LeaseSeconds {
					return errBillingLaneV1Plan
				}
				lease = now + p.LeaseSeconds
			} else {
				return findErr
			}
			completion = billingLaneV1RotationFunding{RotationID: p.RotationID, NextTransferID: p.NextTransferID,
				LaneID: p.Binding.LaneID, FundingEpoch: p.Binding.Epoch + 1, InitialLeaseExpiresAt: lease}
		}
		_, _, err = fundPaidLaneGrantV1Tx(tx, s.cap, p.nextBinding(), p.NextTransferID, p.NextAmount, completion.InitialLeaseExpiresAt)
		if err != nil {
			return err
		}
		if !replayed {
			return fresh().Table("public.billing_lane_rotation_fundings_v1").Create(&completion).Error
		}
		return nil
	})
	if err != nil {
		return paidLaneV1RotationReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return paidLaneV1RotationReceipt{}, err
	}
	b := p.nextBinding()
	next := PaidLaneV1GrantRef{LaneID: b.LaneID, Epoch: b.Epoch, Generation: b.Generation, UserID: b.UserID, TokenID: b.TokenID,
		TokenFingerprint: b.TokenFingerprint, TokenRevision: b.TokenRevision, UserAuthVersion: b.UserAuthVersion, UserRevision: b.UserRevision}
	return paidLaneV1RotationReceipt{RotationID: p.RotationID, Next: next, FundingTransferID: completion.NextTransferID,
		InitialLeaseExpiresAt: completion.InitialLeaseExpiresAt, Committed: true, Replayed: replayed}, nil
}
