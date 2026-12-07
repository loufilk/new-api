package model

import (
	"context"
	"encoding/hex"

	"gorm.io/gorm"
)

// CancellationReceiptID is not a consumption/accounting event. It confirms
// only release of one NEVER-dispatched hold back to its original grant.
// It cannot credit a root wallet, update Key counters or authorize a send.
type PaidLaneV1CancellationReceipt struct {
	Owner                 PaidLaneV1OwnerRef
	State                 string
	CancellationReceiptID string
	Committed             bool
	Replayed              bool
}

type billingLaneV1CancellationEvent struct {
	RequestID, LaneID, QuoteDigest                 string
	FundingEpoch, HolderGeneration                 int64
	UserID, TokenID, ReservedQuota                 int
	PaidAvailableBefore, PaidAvailableAfter        int
	KeyAvailableBefore, KeyAvailableAfter          int
	HeldBefore, HeldAfter, SpentBefore, SpentAfter int
	OpenBefore, OpenAfter                          int
}

func (e billingLaneV1CancellationEvent) matches(ref PaidLaneV1OwnerRef) bool {
	if e.RequestID != ref.RequestID || e.LaneID != ref.LaneID || e.FundingEpoch != ref.Epoch || e.HolderGeneration != ref.Generation ||
		e.UserID != ref.UserID || e.TokenID != ref.TokenID || e.ReservedQuota != ref.Reserved || e.QuoteDigest != hex.EncodeToString(ref.QuoteDigest[:]) ||
		e.PaidAvailableBefore < 0 || e.KeyAvailableBefore < 0 || e.HeldBefore < ref.Reserved || e.SpentBefore < 0 || e.OpenBefore < 1 {
		return false
	}
	return int64(e.PaidAvailableAfter) == int64(e.PaidAvailableBefore)+int64(ref.Reserved) &&
		int64(e.KeyAvailableAfter) == int64(e.KeyAvailableBefore)+int64(ref.Reserved) &&
		int64(e.HeldAfter) == int64(e.HeldBefore)-int64(ref.Reserved) && e.SpentAfter == e.SpentBefore && e.OpenAfter == e.OpenBefore-1
}

// One original request only, before any other owner/grant lock. Held is proof
// of no durable dispatch ONLY under the sealed one-way state protocol and
// exclusive trusted writers. Expiry, timeout and caller cancellation are not
// proof of non-delivery. No dispatch/unknown/review owner is eligible.
func cancelBillingLaneV1HeldTx(tx *gorm.DB, cap billingLaneV1LabCapability, ref PaidLaneV1OwnerRef) (PaidLaneV1CancellationReceipt, error) {
	if err := requireBillingLaneV1OwnerFixtureTx(tx, cap); err != nil {
		return PaidLaneV1CancellationReceipt{}, err
	}
	if !ref.valid() {
		return PaidLaneV1CancellationReceipt{}, errBillingLaneV1Owner
	}
	var receipt PaidLaneV1CancellationReceipt
	err := withBillingLaneV1Savepoint(tx, func(inner *gorm.DB) error {
		fresh := func() *gorm.DB { return inner.Session(&gorm.Session{NewDB: true}) }
		// Shared with settlement so a caller cannot mix two terminal request
		// helpers under one outer transaction while retaining earlier locks.
		if err := fresh().Exec("SELECT public.bind_lane_settlement_request_v1(?)", ref.RequestID).Error; err != nil {
			return err
		}
		owner, err := lockBillingLaneV1OwnerTx(inner, ref.RequestID, ref.binding())
		if err != nil {
			return err
		}
		if owner.State != "lane_held_v1" && owner.State != "lane_refunded_v1" {
			return errBillingLaneV1Plan
		}
		original, err := paidLaneV1ReceiptFromOwner(ref, owner, true)
		if err != nil || original.Actual != 0 {
			return errBillingLaneV1Owner
		}
		var hasEvidence bool
		if err = fresh().Raw(`SELECT EXISTS (SELECT 1 FROM public.billing_lane_usage_evidence_v1 WHERE request_id=?)
		 OR EXISTS (SELECT 1 FROM public.billing_lane_settlement_events_v1 WHERE request_id=?)`, ref.RequestID, ref.RequestID).Scan(&hasEvidence).Error; err != nil {
			return err
		}
		if hasEvidence {
			return errBillingLaneV1Owner
		}
		g, err := lockBillingLaneV1GrantTx(inner, ref.binding())
		if err != nil {
			return err
		}
		if owner.State == "lane_refunded_v1" {
			var e billingLaneV1CancellationEvent
			if err = fresh().Table("public.billing_lane_cancellation_events_v1").Where("request_id=?", ref.RequestID).Take(&e).Error; err != nil {
				return err
			}
			if !e.matches(ref) {
				return errBillingLaneV1Owner
			}
			receipt = PaidLaneV1CancellationReceipt{Owner: ref, State: owner.State, CancellationReceiptID: e.RequestID, Replayed: true}
			return nil
		}
		if g.Phase != "open" && g.Phase != "stopped" {
			return errBillingLaneV1Plan
		}
		owner.Quote = original.Quote
		next, err := planBillingLaneV1Event(g, owner, billingLaneV1Event{Action: laneV1Refund, RequestID: ref.RequestID, Binding: ref.binding(), QuoteDigest: ref.QuoteDigest})
		if err != nil || !next.Changed || next.DispatchRecorded || next.Owner.State != "lane_refunded_v1" || next.Grant.Spent != g.Spent {
			return errBillingLaneV1Plan
		}
		e := billingLaneV1CancellationEvent{RequestID: ref.RequestID, LaneID: ref.LaneID, FundingEpoch: ref.Epoch, HolderGeneration: ref.Generation,
			UserID: ref.UserID, TokenID: ref.TokenID, ReservedQuota: ref.Reserved, QuoteDigest: hex.EncodeToString(ref.QuoteDigest[:]),
			PaidAvailableBefore: g.PaidAvailable, PaidAvailableAfter: next.Grant.PaidAvailable, KeyAvailableBefore: g.KeyAvailable, KeyAvailableAfter: next.Grant.KeyAvailable,
			HeldBefore: g.Held, HeldAfter: next.Grant.Held, SpentBefore: g.Spent, SpentAfter: next.Grant.Spent, OpenBefore: g.OpenRequests, OpenAfter: next.Grant.OpenRequests}
		if !e.matches(ref) {
			return errBillingLaneV1Plan
		}
		if err = fresh().Table("public.billing_lane_cancellation_events_v1").Create(&e).Error; err != nil {
			return err
		}
		changed := fresh().Table("public.billing_lane_grants_v1").
			Where("lane_id=? AND funding_epoch=? AND holder_generation=? AND phase=?", ref.LaneID, ref.Epoch, ref.Generation, g.Phase).
			Where("paid_available=? AND key_available=? AND held=? AND spent=? AND open_requests=?", g.PaidAvailable, g.KeyAvailable, g.Held, g.Spent, g.OpenRequests).
			Updates(map[string]any{"paid_available": next.Grant.PaidAvailable, "key_available": next.Grant.KeyAvailable, "held": next.Grant.Held, "open_requests": next.Grant.OpenRequests})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return errBillingLaneV1Plan
		}
		changed = fresh().Table("public.billing_finalizations").
			Where("request_id=? AND source=? AND state='lane_held_v1' AND actual_quota=0", ref.RequestID, billingLaneV1Source).
			Where("lane_id_v1=? AND lane_epoch_v1=? AND lane_generation_v1=?", ref.LaneID, ref.Epoch, ref.Generation).
			Updates(map[string]any{"state": "lane_refunded_v1", "updated_at": gorm.Expr("floor(extract(epoch FROM clock_timestamp()))::bigint")})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return errBillingLaneV1Plan
		}
		receipt = PaidLaneV1CancellationReceipt{Owner: ref, State: "lane_refunded_v1", CancellationReceiptID: e.RequestID}
		return nil
	})
	if err != nil {
		return PaidLaneV1CancellationReceipt{}, err
	}
	return receipt, nil
}

// CancelBeforeDispatch is deliberately separate from charging and delivery
// cancellation. It owns one independent transaction; success means only the
// exact never-dispatched hold was returned to its original prefunded grant.
// Failed/ambiguous COMMIT returns no receipt, not proof of rollback. Keep the
// original request ID for recovery; never retry a send or credit root funds.
func (s *PaidLaneV1Store) CancelBeforeDispatch(ctx context.Context, ref PaidLaneV1OwnerRef) (PaidLaneV1CancellationReceipt, error) {
	if err := s.validate(ctx, ref); err != nil {
		return PaidLaneV1CancellationReceipt{}, err
	}
	var receipt PaidLaneV1CancellationReceipt
	err := s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		var err error
		receipt, err = cancelBillingLaneV1HeldTx(tx, s.cap, ref)
		if err != nil {
			return err
		}
		if receipt.Committed || receipt.State != "lane_refunded_v1" || receipt.CancellationReceiptID != ref.RequestID {
			return errBillingLaneV1Plan
		}
		return nil
	})
	if err != nil {
		return PaidLaneV1CancellationReceipt{}, err
	}
	if err = ctx.Err(); err != nil {
		return PaidLaneV1CancellationReceipt{}, err
	}
	receipt.Committed = true
	return receipt, nil
}
