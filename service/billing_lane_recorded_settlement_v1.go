package service

import (
	"bytes"
	"context"
	"sync"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
)

// Deliberately narrower than a live session: no Reserve, dispatch, observation,
// transport, refund, mutable pricing, or funding-source fallback is available.
type paidLaneRecordedSettlementStore interface {
	Lookup(context.Context, model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error)
	Settle(context.Context, model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error)
}

var _ paidLaneRecordedSettlementStore = (*model.PaidLaneV1Store)(nil)

// Copies share the one local attempt. Creating another recovery object always
// requires another original-owner Lookup. A read ACK is never a settlement ACK.
type paidLaneRecordedSettlement struct {
	state *paidLaneRecordedSettlementState
}
type paidLaneRecordedSettlementState struct {
	mu        sync.Mutex
	store     paidLaneRecordedSettlementStore
	owner     paidLaneOwnerRef
	quote     []byte
	actual    int
	recorded  string
	attempted bool
	confirmed bool
}
type paidLaneRecordedSettlementResult struct {
	RecordedState          string
	Actual                 int
	AccountingEventID      string
	AccountingCommitted    bool
	RequiresReconciliation bool
	AnalyticsUnconfirmed   bool
}

// No runtime callsite or store capability is installed. Only model can supply a
// working isolated store; its zero value remains sealed. owner/quote must come
// from the original persisted request, never current credentials or prices.
func newPaidLaneModelRecordedSettlement(ctx context.Context, store *model.PaidLaneV1Store, owner paidLaneOwnerRef, quote paidLaneTextQuote) (*paidLaneRecordedSettlement, error) {
	if store == nil {
		return nil, errPaidLaneAdapter
	}
	return lookupPaidLaneRecordedSettlement(ctx, store, owner, quote)
}

// This private interface seam permits source-contract fixtures, not a public
// registration or a way to manufacture acknowledged database evidence.
func lookupPaidLaneRecordedSettlement(ctx context.Context, store paidLaneRecordedSettlementStore, owner paidLaneOwnerRef, quote paidLaneTextQuote) (*paidLaneRecordedSettlement, error) {
	if ctx == nil || ctx.Err() != nil || store == nil || !owner.valid() {
		return nil, errPaidLaneAdapter
	}
	canonical, digest, err := paidlanequote.Canonical(paidlanequote.Quote(quote))
	if err != nil || digest != owner.QuoteDigest {
		return nil, errPaidLaneAdapter
	}
	r, err := store.Lookup(ctx, paidLaneModelOwnerRef(owner))
	if err != nil || ctx.Err() != nil || !r.Committed || r.Owner != paidLaneModelOwnerRef(owner) ||
		(r.State != "lane_observed_v1" && r.State != "lane_settled_v1") ||
		r.Actual < 1 || r.Actual > owner.Reserved || r.AccountingEventID != "" {
		return nil, errPaidLaneAdapter
	}
	stored, storedDigest, err := paidlanequote.Canonicalize(r.Quote)
	if err != nil || storedDigest != digest || !bytes.Equal(stored, canonical) {
		return nil, errPaidLaneAdapter
	}
	return &paidLaneRecordedSettlement{state: &paidLaneRecordedSettlementState{
		store: store, owner: owner, quote: bytes.Clone(canonical), actual: r.Actual, recorded: r.State,
	}}, nil
}

// Exactly one explicit Settle invocation per recovered object. The model must
// revalidate immutable usage and the original event in its own outer transaction.
// Even an initially settled Lookup must go through that validation. Unknown ACK,
// mismatch or cancellation grants no proof and no automatic retry: the caller
// must explicitly reopen the SAME owner (new Lookup) before another Settle.
func (r *paidLaneRecordedSettlement) settleRecorded(ctx context.Context) (paidLaneRecordedSettlementResult, error) {
	pending := paidLaneRecordedSettlementResult{RequiresReconciliation: true, AnalyticsUnconfirmed: true}
	if r == nil || r.state == nil {
		return pending, errPaidLaneAdapter
	}
	s := r.state
	s.mu.Lock()
	defer s.mu.Unlock()
	pending.RecordedState, pending.Actual = s.recorded, s.actual
	if ctx == nil || ctx.Err() != nil {
		return pending, errPaidLaneAdapter
	}
	if s.confirmed {
		return s.result(), nil
	}
	if s.attempted {
		return pending, errPaidLaneAdapter
	}
	s.attempted = true
	receipt, err := s.store.Settle(ctx, paidLaneModelOwnerRef(s.owner))
	if err != nil || ctx.Err() != nil || !receipt.Committed || receipt.Owner != paidLaneModelOwnerRef(s.owner) ||
		receipt.State != "lane_settled_v1" || receipt.Actual != s.actual || receipt.AccountingEventID != s.owner.RequestID {
		return pending, errPaidLaneAdapter
	}
	canonical, digest, err := paidlanequote.Canonicalize(receipt.Quote)
	if err != nil || digest != s.owner.QuoteDigest || !bytes.Equal(canonical, s.quote) {
		return pending, errPaidLaneAdapter
	}
	s.confirmed = true
	return s.result(), nil
}
func (s *paidLaneRecordedSettlementState) result() paidLaneRecordedSettlementResult {
	return paidLaneRecordedSettlementResult{RecordedState: "lane_settled_v1", Actual: s.actual,
		AccountingEventID: s.owner.RequestID, AccountingCommitted: true, AnalyticsUnconfirmed: true}
}
