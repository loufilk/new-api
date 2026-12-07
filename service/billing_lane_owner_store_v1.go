package service

import (
	"context"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
)

// Only the model package can construct a working isolated PaidLaneV1Store.
// Its zero value is sealed. This private interface permits source-contract
// fixtures without adding a runtime factory, funding flag or ordinary owner.
// A receipt is valid only after the model's top-level COMMIT acknowledgement.
type paidLaneOwnerModelStore interface {
	Reserve(context.Context, model.PaidLaneV1OwnerRef, []byte, string) (model.PaidLaneV1Receipt, error)
	Lookup(context.Context, model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error)
}

var _ paidLaneOwnerModelStore = (*model.PaidLaneV1Store)(nil)

type paidLaneOwnerModelPort struct {
	store paidLaneOwnerModelStore
}

// Only read recovery is implemented. A reservation/lookup COMMIT must NEVER
// be upgraded to a dispatch permit. Observe, settlement, refund and unknown
// transitions require their own future transaction/evidence contracts.
func (p *paidLaneOwnerModelPort) apply(ctx context.Context, e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
	if p == nil || p.store == nil || ctx == nil || ctx.Err() != nil || e.Action != "resume" || e.Actual != 0 || !e.Owner.valid() {
		return paidLaneOwnerAck{}, errPaidLaneAdapter
	}
	receipt, err := p.store.Lookup(ctx, paidLaneModelOwnerRef(e.Owner))
	if err != nil {
		return paidLaneOwnerAck{}, err
	}
	return paidLaneModelReceiptAck(e.Owner, receipt)
}

// This is an isolated reserve/read seam, not a live billing entry. It returns
// a recovery-only object even for a fresh reservation. No grant/lease state,
// replay boolean or acknowledged reserve can authorize upstream dispatch.
func reservePaidLaneOwnerModel(ctx context.Context, store paidLaneOwnerModelStore, owner paidLaneOwnerRef, quote paidLaneTextQuote, clientIP string, outbound []byte, admission paidLaneBoundAdmission) (*paidLaneOwnerRecovery, error) {
	if ctx == nil || ctx.Err() != nil || store == nil {
		return nil, errPaidLaneAdapter
	}
	adapter, err := newPaidLaneOwnerAdapter(&paidLaneOwnerModelPort{store: store}, owner, quote)
	if err != nil {
		return nil, err
	}
	receipt, _, err := admission.reserve(ctx, store, owner, quote, outbound, clientIP)
	if err != nil || ctx.Err() != nil {
		return nil, errPaidLaneAdapter // uncertain COMMIT: no new owner, release or fallback
	}
	ack, err := paidLaneModelReceiptAck(owner, receipt)
	if err != nil {
		return nil, err
	}
	adapter.dispatchAttempted = true
	if ack.State == "lane_observed_v1" || ack.State == "lane_review_v1" {
		actual := ack.Actual
		adapter.observedIntent = &actual
	}
	return &paidLaneOwnerRecovery{adapter: adapter, recorded: ack}, nil
}

func paidLaneModelOwnerRef(r paidLaneOwnerRef) model.PaidLaneV1OwnerRef {
	return model.PaidLaneV1OwnerRef{
		RequestID: r.RequestID, LaneID: r.LaneID, Epoch: r.Epoch, Generation: r.Generation,
		UserID: r.UserID, TokenID: r.TokenID, TokenFingerprint: r.TokenFingerprint,
		TokenRevision: r.TokenRevision, UserAuthVersion: r.UserAuthVersion, UserRevision: r.UserRevision,
		Reserved: r.Reserved, QuoteDigest: r.QuoteDigest,
	}
}

func paidLaneModelReceiptAck(owner paidLaneOwnerRef, r model.PaidLaneV1Receipt) (paidLaneOwnerAck, error) {
	if !owner.valid() || !r.Committed || r.Owner != paidLaneModelOwnerRef(owner) ||
		r.State == "lane_settled_v1" || r.AccountingEventID != "" {
		// This reserve/lookup-only store has no durable counter-event proof;
		// even a caller-supplied event string cannot manufacture that evidence.
		return paidLaneOwnerAck{}, errPaidLaneAdapter
	}
	_, digest, err := paidlanequote.Canonicalize(r.Quote)
	if err != nil || digest != owner.QuoteDigest {
		return paidLaneOwnerAck{}, errPaidLaneAdapter
	}
	return validatePaidLaneOwnerAck(owner, "resume", paidLaneOwnerAck{
		Owner: owner, State: r.State, Actual: r.Actual,
		// Deliberately never set FreshDispatchCommitted, including fresh reserve.
	})
}
