package service

import (
	"context"
	"sync"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
)

type paidLaneSettleOriginal func(context.Context, model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error)

// A continuation contains no transport, dispatch gate, request bytes or refund
// method. It exists only after an exact observed COMMIT acknowledgement. Model
// Observe prices from the original quote; model Settle independently rederives
// that amount from the immutable native evidence. Service compares those two
// acknowledged amounts, never introduces a second pricing/rounding algorithm.
type paidLaneSettlementContinuation struct {
	mu        sync.Mutex
	owner     paidLaneOwnerRef
	observed  paidLaneOwnerAck
	settle    paidLaneSettleOriginal
	store     paidLaneOwnerModelStore
	uncertain bool
	confirmed *paidLaneOwnerAck
}

func newPaidLaneSettlementContinuation(store paidLaneOwnerModelStore, settle paidLaneSettleOriginal, owner paidLaneOwnerRef, observed paidLaneOwnerAck) (*paidLaneSettlementContinuation, error) {
	ack, err := validatePaidLaneOwnerAck(owner, "resume", observed)
	if err != nil || !owner.valid() || store == nil || settle == nil || ack.Owner != owner || ack.State != "lane_observed_v1" ||
		ack.Actual <= 0 || ack.Actual > owner.Reserved || ack.FreshDispatchCommitted || ack.AccountingEventID != "" {
		return nil, errPaidLaneAdapter
	}
	return &paidLaneSettlementContinuation{owner: owner, observed: ack, settle: settle, store: store}, nil
}

func (r *paidLaneSettlementContinuation) pending() paidLaneSessionResult {
	return paidLaneSessionResult{Acknowledged: r.observed, Stage: "observed_pending_settlement",
		RequiresReconciliation: true, SettlementPending: true, settlement: r}
}

// One explicit settlement attempt; no loops or background retries. On unknown
// COMMIT/mismatch, readback must be requested separately before another attempt.
// A replay confirms only the same immutable original request/event; it cannot
// submit a model request or give the unused reserve back through another owner.
func (r *paidLaneSettlementContinuation) attempt(ctx context.Context) (paidLaneSessionResult, error) {
	if r == nil {
		return paidLaneSessionResult{Stage: "not_started"}, errPaidLaneAdapter
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	pending := r.pending()
	if ctx == nil || ctx.Err() != nil || r.uncertain {
		return pending, errPaidLaneAdapter
	}
	if r.confirmed != nil {
		return paidLaneSessionResult{Acknowledged: *r.confirmed, Stage: "settled", AccountingCommitted: true,
			AnalyticsUnconfirmed: true, settlement: r}, nil
	}
	receipt, err := r.settle(ctx, paidLaneModelOwnerRef(r.owner))
	if err != nil || ctx.Err() != nil || !r.matchesReceipt(receipt) || receipt.State != "lane_settled_v1" ||
		receipt.AccountingEventID != r.owner.RequestID {
		r.uncertain = true
		return pending, errPaidLaneAdapter
	}
	ack, err := validatePaidLaneOwnerAck(r.owner, "settle", paidLaneOwnerAck{
		Owner: r.owner, State: receipt.State, Actual: receipt.Actual, AccountingEventID: receipt.AccountingEventID,
	})
	if err != nil {
		r.uncertain = true
		return pending, errPaidLaneAdapter
	}
	r.confirmed = &ack
	return paidLaneSessionResult{Acknowledged: ack, Stage: "settled", AccountingCommitted: true,
		AnalyticsUnconfirmed: true, settlement: r}, nil
}

// Readback is deliberately separate from attempt. A successful read-only
// transaction is not an acknowledgement of the previously uncertain COMMIT.
// It only checks the original binding and permits the caller to explicitly
// ask Settle to confirm/replay its immutable event. Even a settled lookup does
// NOT return AccountingCommitted or assume statistics/projections ran.
func (r *paidLaneSettlementContinuation) readback(ctx context.Context) (paidLaneSessionResult, error) {
	if r == nil {
		return paidLaneSessionResult{Stage: "not_started"}, errPaidLaneAdapter
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	pending := r.pending()
	if ctx == nil || ctx.Err() != nil {
		return pending, errPaidLaneAdapter
	}
	receipt, err := r.store.Lookup(ctx, paidLaneModelOwnerRef(r.owner))
	if err != nil || ctx.Err() != nil || !r.matchesReceipt(receipt) ||
		(receipt.State != "lane_observed_v1" && receipt.State != "lane_settled_v1") ||
		(receipt.State == "lane_observed_v1" && receipt.AccountingEventID != "") ||
		(receipt.State == "lane_settled_v1" && receipt.AccountingEventID != "" && receipt.AccountingEventID != r.owner.RequestID) {
		return pending, errPaidLaneAdapter
	}
	r.uncertain = false
	return pending, nil
}

func (r *paidLaneSettlementContinuation) matchesReceipt(receipt model.PaidLaneV1Receipt) bool {
	if !receipt.Committed || receipt.Owner != paidLaneModelOwnerRef(r.owner) || receipt.Actual != r.observed.Actual {
		return false
	}
	_, digest, err := paidlanequote.Canonicalize(receipt.Quote)
	return err == nil && digest == r.owner.QuoteDigest
}
