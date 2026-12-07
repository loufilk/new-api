package model

import (
	"context"
	"crypto/sha256"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"gorm.io/gorm"
)

// markBillingLaneV1DispatchTx records at most one dispatch intent on the
// original financial owner, not a network request. This is a closed lab seam.
// Prepared=true says only that this caller's transaction changed held→sent;
// it never authorizes sending and is not evidence of COMMIT or delivery.
func markBillingLaneV1DispatchTx(tx *gorm.DB, cap billingLaneV1LabCapability, ref PaidLaneV1OwnerRef, outboundDigest [sha256.Size]byte, clientIP string) (PaidLaneV1Receipt, bool, error) {
	if err := requireBillingLaneV1AuthorityTx(tx, cap); err != nil {
		return PaidLaneV1Receipt{}, false, err
	}
	if !ref.valid() || outboundDigest == [sha256.Size]byte{} {
		return PaidLaneV1Receipt{}, false, errBillingLaneV1Owner
	}
	binding := ref.binding()
	var receipt PaidLaneV1Receipt
	prepared := false
	err := withBillingLaneV1Savepoint(tx, func(inner *gorm.DB) error {
		fresh := func() *gorm.DB { return inner.Session(&gorm.Session{NewDB: true}) }
		// Any permission/config fence precedes the common owner and grant.
		authority, err := lockBillingLaneV1GroupAuthorityForCapabilityTx(inner, cap)
		if err != nil {
			return err
		}
		owner, err := lockBillingLaneV1OwnerTx(inner, ref.RequestID, binding)
		if err != nil {
			return err
		}
		receipt, err = paidLaneV1ReceiptFromOwner(ref, owner, true)
		if err != nil {
			return err
		}
		quote, err := paidlanequote.Decode(receipt.Quote)
		if err != nil || quote.OutboundDigest != outboundDigest {
			return errBillingLaneV1Owner
		}
		switch owner.State {
		case "lane_dispatched_v1", "lane_unknown_v1", "lane_observed_v1", "lane_review_v1", "lane_settled_v1":
			return nil // never convert a persisted dispatch or ambiguity into a new one
		case "lane_held_v1":
		default:
			return errBillingLaneV1Owner
		}
		grant, err := lockBillingLaneV1GrantTx(inner, binding)
		if err != nil {
			return err
		}
		var user User
		var token Token
		// No root row lock after grant. A future active implementation depends
		// on every revocation writer stopping this grant while holding its own
		// original User/Key lock, before committing authorization changes.
		if err = fresh().First(&user, binding.UserID).Error; err != nil {
			return err
		}
		if err = fresh().First(&token, binding.TokenID).Error; err != nil {
			return err
		}
		var now int64
		if err = fresh().Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
			return err
		}
		if err = billingLaneV1AuthorizeDispatch(user, token, grant, owner, authority, billingLaneV1KeyRequest{
			Source: billingLaneV1Source, ClientIP: clientIP, KeyFingerprint: binding.TokenFingerprint,
			Model: quote.Model, Group: quote.Group,
		}, now); err != nil {
			return err
		}
		// Keep the pure planner happy by replacing the local JSONB formatting
		// with the exact, already verified canonical content. The stored quote
		// is immutable, and we never update it as part of this transition.
		owner.Quote = receipt.Quote
		plan, err := planBillingLaneV1Event(grant, owner, billingLaneV1Event{Action: laneV1Dispatch,
			RequestID: ref.RequestID, Binding: binding, QuoteDigest: ref.QuoteDigest, DatabaseNow: now})
		if err != nil || !plan.Changed || !plan.DispatchRecorded {
			return errBillingLaneV1Plan
		}
		// Test expiry again in the UPDATE after taking the current owner/grant
		// locks, never against transaction-start timestamps; no counters change.
		changed := fresh().Table("public.billing_finalizations").
			Where("request_id = ? AND source = ? AND state = 'lane_held_v1' AND actual_quota = 0", ref.RequestID, billingLaneV1Source).
			Where("lane_id_v1 = ? AND lane_epoch_v1 = ? AND lane_generation_v1 = ?", binding.LaneID, binding.Epoch, binding.Generation).
			Where("? > floor(extract(epoch FROM clock_timestamp()))::bigint", grant.LeaseExpiresAt).
			Where("(? = -1 OR ? > floor(extract(epoch FROM clock_timestamp()))::bigint)", token.ExpiredTime, token.ExpiredTime).
			Updates(map[string]any{"state": plan.Owner.State, "updated_at": gorm.Expr("floor(extract(epoch FROM clock_timestamp()))::bigint")})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return errBillingLaneV1Plan
		}
		receipt, err = paidLaneV1ReceiptFromOwner(ref, plan.Owner, false)
		prepared = err == nil
		return err
	})
	if err != nil {
		return PaidLaneV1Receipt{}, false, err
	}
	return receipt, prepared, nil
}

// This method is deliberately not part of the service-visible store interface.
// The bool is a fresh acknowledged lab transition, never a network permit.
// It remains false on errors, unknown COMMIT, context cancellation and replay.
func (s *PaidLaneV1Store) markDispatch(ctx context.Context, ref PaidLaneV1OwnerRef, outboundDigest [sha256.Size]byte, clientIP string) (PaidLaneV1Receipt, bool, error) {
	if err := s.validate(ctx, ref); err != nil {
		return PaidLaneV1Receipt{}, false, err
	}
	var receipt PaidLaneV1Receipt
	var prepared bool
	err := s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		var err error
		receipt, prepared, err = markBillingLaneV1DispatchTx(tx, s.cap, ref, outboundDigest, clientIP)
		return err
	})
	if err != nil {
		return PaidLaneV1Receipt{}, false, err
	}
	if err = ctx.Err(); err != nil {
		return PaidLaneV1Receipt{}, false, err
	}
	receipt.Committed = true
	return receipt, prepared, nil
}
