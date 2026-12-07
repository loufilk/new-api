package model

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"gorm.io/gorm"
)

// No live projector consumes this immutable, per-original-request event.
// Quota was pre-transferred into the lane, so this never debits the root
// wallet or root Key. The future projector may count event/request ID once,
// but cannot treat this as authority for a second financial debit.
type billingLaneV1SettlementEvent struct {
	RequestID           string `gorm:"primaryKey"`
	LaneID              string
	FundingEpoch        int64
	HolderGeneration    int64
	UserID              int
	TokenID             int
	ChannelID           int
	QuoteDigest         string
	ReservedQuota       int
	ActualQuota         int
	PromptTokens        int
	CompletionTokens    int
	TotalTokens         int
	PaidAvailableBefore int
	PaidAvailableAfter  int
	KeyAvailableBefore  int
	KeyAvailableAfter   int
	HeldBefore          int
	HeldAfter           int
	SpentBefore         int
	SpentAfter          int
	OpenBefore          int
	OpenAfter           int
}

func (e billingLaneV1SettlementEvent) matches(ref PaidLaneV1OwnerRef, q paidlanequote.Quote, u billingLaneV1UsageEvidence, actual int) bool {
	if e.RequestID != ref.RequestID || e.LaneID != ref.LaneID || e.FundingEpoch != ref.Epoch || e.HolderGeneration != ref.Generation || e.UserID != ref.UserID || e.TokenID != ref.TokenID || e.ChannelID != q.ChannelID ||
		e.QuoteDigest != u.QuoteDigest || e.ReservedQuota != ref.Reserved || e.ActualQuota != actual || actual < 1 || actual > ref.Reserved ||
		e.PromptTokens != u.PromptTokens || e.CompletionTokens != u.CompletionTokens || e.TotalTokens != u.TotalTokens {
		return false
	}
	if e.PaidAvailableBefore < 0 || e.KeyAvailableBefore < 0 || e.HeldBefore < ref.Reserved || e.SpentBefore < 0 || e.OpenBefore < 1 {
		return false
	}
	unused := int64(ref.Reserved - actual)
	return int64(e.PaidAvailableAfter) == int64(e.PaidAvailableBefore)+unused &&
		int64(e.KeyAvailableAfter) == int64(e.KeyAvailableBefore)+unused &&
		int64(e.HeldAfter) == int64(e.HeldBefore)-int64(ref.Reserved) &&
		int64(e.SpentAfter) == int64(e.SpentBefore)+int64(actual) &&
		int64(e.OpenAfter) == int64(e.OpenBefore)-1
}

func settleBillingLaneV1Evidence(ref PaidLaneV1OwnerRef, q paidlanequote.Quote, u billingLaneV1UsageEvidence) (int, error) {
	// Decode persisted immutable proof, rather than accepting a supplied amount
	// or a later reply. Canonical recomputation also rejects case/shape changes.
	var p billingLaneV1TerminalUsageProof
	if !billingLaneV1Fingerprint.MatchString(u.OutboundDigest) || !billingLaneV1Fingerprint.MatchString(u.TerminalResponseDigest) {
		return 0, errBillingLaneV1Owner
	}
	if n, err := hex.Decode(p.OutboundDigest[:], []byte(u.OutboundDigest)); err != nil || n != sha256.Size {
		return 0, errBillingLaneV1Owner
	}
	if n, err := hex.Decode(p.TerminalResponseDigest[:], []byte(u.TerminalResponseDigest)); err != nil || n != sha256.Size {
		return 0, errBillingLaneV1Owner
	}
	if u.ProofKind != billingLaneV1NativeUsageEvidence && u.ProofKind != billingLaneV1NativeStreamUsageEvidence {
		return 0, errBillingLaneV1Owner
	}
	p.NativeStream = u.ProofKind == billingLaneV1NativeStreamUsageEvidence
	p.PromptTokens, p.CompletionTokens, p.TotalTokens = u.PromptTokens, u.CompletionTokens, u.TotalTokens
	measured, actual, err := planBillingLaneV1UsageEvidence(ref, q, p)
	if err != nil || u != measured || u.ReviewReason != "" || actual < 1 || actual > ref.Reserved {
		return 0, errBillingLaneV1Owner
	}
	return actual, nil
}

// Settle only an original positive observed owner. This is a fixture-only
// prepared transaction: COMMIT ACK belongs only to the one-request Store.Settle
// outer transaction; no live projector is implemented. Review, unknown, held, refunded, missing or malformed
// evidence cannot settle or release money. Keep original owner->grant order;
// never reacquire namespace, current User/Key or routing authorization here.
// A transaction-local request latch is acquired before the first owner lock.
// A second different request must not retain the first grant lock and then
// wait on another owner. Failed savepoints release both their latch and locks.
func settleBillingLaneV1ObservedTx(tx *gorm.DB, cap billingLaneV1LabCapability, ref PaidLaneV1OwnerRef) (PaidLaneV1Receipt, error) {
	if err := requireBillingLaneV1AuthorityTx(tx, cap); err != nil {
		return PaidLaneV1Receipt{}, err
	}
	if !ref.valid() {
		return PaidLaneV1Receipt{}, errBillingLaneV1Owner
	}
	b := ref.binding()
	var receipt PaidLaneV1Receipt
	err := withBillingLaneV1OwnerMutation(tx, cap, func(inner *gorm.DB) error {
		fresh := func() *gorm.DB { return inner.Session(&gorm.Session{NewDB: true}) }
		if err := fresh().Exec("SELECT public.bind_lane_settlement_request_v1(?)", ref.RequestID).Error; err != nil {
			return err
		}
		owner, err := lockBillingLaneV1OwnerTx(inner, ref.RequestID, b)
		if err != nil {
			return err
		}
		if owner.State != "lane_observed_v1" && owner.State != "lane_settled_v1" {
			return errBillingLaneV1Plan
		}
		receipt, err = paidLaneV1ReceiptFromOwner(ref, owner, true)
		if err != nil {
			return err
		}
		quote, err := paidlanequote.Decode(receipt.Quote)
		if err != nil {
			return errBillingLaneV1Owner
		}
		var usage billingLaneV1UsageEvidence
		if err = fresh().Table("public.billing_lane_usage_evidence_v1").Where("request_id=?", ref.RequestID).Take(&usage).Error; err != nil {
			return err
		}
		actual, err := settleBillingLaneV1Evidence(ref, quote, usage)
		if err != nil || owner.ActualQuota != actual {
			return errBillingLaneV1Owner
		}
		g, err := lockBillingLaneV1GrantTx(inner, b)
		if err != nil {
			return err
		}
		if owner.State == "lane_settled_v1" {
			var event billingLaneV1SettlementEvent
			if err = fresh().Table("public.billing_lane_settlement_events_v1").Where("request_id=?", ref.RequestID).Take(&event).Error; err != nil {
				return err
			}
			if !event.matches(ref, quote, usage, actual) || event.SpentAfter > g.Spent {
				return errBillingLaneV1Owner
			}
			if cap.runtime != nil {
				if err := enqueueFundedLaneV1ProjectionTx(inner, owner, true); err != nil {
					return err
				}
			}
			receipt.AccountingEventID = event.RequestID // historical exact ACK only; Committed remains false
			return nil
		}
		if g.Phase != "open" && g.Phase != "stopped" {
			return errBillingLaneV1Plan
		}
		owner.Quote = receipt.Quote
		next, err := planBillingLaneV1Event(g, owner, billingLaneV1Event{Action: laneV1Settle, RequestID: ref.RequestID, Binding: b, QuoteDigest: ref.QuoteDigest})
		if err != nil || !next.Changed || next.DispatchRecorded || next.Owner.State != "lane_settled_v1" {
			return errBillingLaneV1Plan
		}
		event := billingLaneV1SettlementEvent{RequestID: ref.RequestID, LaneID: b.LaneID, FundingEpoch: b.Epoch, HolderGeneration: b.Generation, UserID: ref.UserID, TokenID: ref.TokenID, ChannelID: quote.ChannelID,
			QuoteDigest: usage.QuoteDigest, ReservedQuota: ref.Reserved, ActualQuota: actual, PromptTokens: usage.PromptTokens,
			CompletionTokens: usage.CompletionTokens, TotalTokens: usage.TotalTokens,
			PaidAvailableBefore: g.PaidAvailable, PaidAvailableAfter: next.Grant.PaidAvailable, KeyAvailableBefore: g.KeyAvailable, KeyAvailableAfter: next.Grant.KeyAvailable,
			HeldBefore: g.Held, HeldAfter: next.Grant.Held, SpentBefore: g.Spent, SpentAfter: next.Grant.Spent, OpenBefore: g.OpenRequests, OpenAfter: next.Grant.OpenRequests}
		if !event.matches(ref, quote, usage, actual) {
			return errBillingLaneV1Plan
		}
		// SQL checks old grant snapshot at event insert and new snapshot against
		// that same transaction's event when setting the owner terminal state.
		if err = fresh().Table("public.billing_lane_settlement_events_v1").Create(&event).Error; err != nil {
			return err
		}
		changed := fresh().Table("public.billing_lane_grants_v1").
			Where("lane_id=? AND funding_epoch=? AND holder_generation=? AND phase=?", b.LaneID, b.Epoch, b.Generation, g.Phase).
			Where("paid_available=? AND key_available=? AND held=? AND spent=? AND open_requests=?", g.PaidAvailable, g.KeyAvailable, g.Held, g.Spent, g.OpenRequests).
			Updates(map[string]any{"paid_available": next.Grant.PaidAvailable, "key_available": next.Grant.KeyAvailable, "held": next.Grant.Held, "spent": next.Grant.Spent, "open_requests": next.Grant.OpenRequests})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return errBillingLaneV1Plan
		}
		if cap.runtime != nil {
			receipt, err = paidLaneV1ReceiptFromOwner(ref, next.Owner, false)
			if err != nil {
				return err
			}
			if err = settleFundedLaneV1OwnerTx(inner, ref, next.Owner); err != nil {
				return err
			}
		} else {
			changed = fresh().Table("public.billing_finalizations").
				Where("request_id=? AND source=? AND state='lane_observed_v1' AND actual_quota=?", ref.RequestID, billingLaneV1Source, actual).
				Where("lane_id_v1=? AND lane_epoch_v1=? AND lane_generation_v1=?", b.LaneID, b.Epoch, b.Generation).
				Updates(map[string]any{"state": next.Owner.State, "updated_at": gorm.Expr("floor(extract(epoch FROM clock_timestamp()))::bigint")})
			if changed.Error != nil {
				return changed.Error
			}
			if changed.RowsAffected != 1 {
				return errBillingLaneV1Plan
			}
			receipt, err = paidLaneV1ReceiptFromOwner(ref, next.Owner, false)
			if err != nil {
				return err
			}
		}
		receipt.AccountingEventID = event.RequestID // prepared, not a committed external receipt
		return nil
	})
	if err != nil {
		return PaidLaneV1Receipt{}, err
	}
	return receipt, nil
}
