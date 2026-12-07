package service

import (
	"context"
	"sync"
)

// Recovery is intentionally a different type from the live transport adapter:
// it exposes no dispatch or refund method. Reopening an existing owner cannot
// create a new upstream permission, even if its last durable state was held.
// Neither a process restart nor an expired lease proves non-delivery.
type paidLaneOwnerRecovery struct {
	adapter  *paidLaneOwnerAdapter
	recorded paidLaneOwnerAck
	mu       sync.Mutex
}

// owner and quote MUST be the original persisted binding and price snapshot,
// not current Key configuration or a fresh relay quote. The port's "resume"
// action is read-only: it loads the SAME billing_finalizations.request_id,
// validates the binding from its committed snapshot, and returns only an
// acknowledged state, never a fresh-send permit. Lookup needs no mutable
// authorization or grant lock; any subsequent model mutation must separately
// enforce the existing owner -> grant lock order and immutable evidence.
// A failed read leaves the original hold intact and grants no alternate owner.
func resumePaidLaneOwnerAdapter(ctx context.Context, port paidLaneOwnerPort, owner paidLaneOwnerRef, quote paidLaneTextQuote) (*paidLaneOwnerRecovery, error) {
	adapter, err := newPaidLaneOwnerAdapter(port, owner, quote)
	if err != nil {
		return nil, err
	}
	ack, err := adapter.apply(ctx, "resume", 0)
	if err != nil {
		return nil, err
	}
	// Defense in depth: this contained adapter can never mint a send/refund
	// permit even if a future recovery helper accidentally calls it directly.
	adapter.dispatchAttempted = true
	if ack.State == "lane_observed_v1" || ack.State == "lane_review_v1" || ack.State == "lane_settled_v1" {
		actual := ack.Actual
		adapter.observedIntent = &actual
	}
	return &paidLaneOwnerRecovery{adapter: adapter, recorded: ack}, nil
}

// Only durable observed usage can resume settlement. Unknown/dispatched/held
// and review-required owners remain held for reconciliation; no new usage is
// guessed and no mutable price map is consulted. The SQL port must preserve
// the immutable observed amount and unique request-id accounting event across
// retries. An ambiguous COMMIT may retry this settlement only, never dispatch.
func (r *paidLaneOwnerRecovery) settleRecorded(ctx context.Context) (counterOwned bool, err error) {
	if r == nil || r.adapter == nil {
		return true, errPaidLaneAdapter
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if ctx == nil || ctx.Err() != nil {
		return true, errPaidLaneAdapter
	}
	switch r.recorded.State {
	case "lane_settled_v1":
		return true, nil // validated durable unique event is already present
	case "lane_observed_v1":
		ack, err := r.adapter.apply(ctx, "settle", 0)
		if err != nil {
			return true, err
		}
		if ack.State != "lane_settled_v1" || ack.Actual != r.recorded.Actual {
			return true, errPaidLaneAdapter
		}
		r.recorded = ack
		return true, nil
	default:
		return true, errPaidLaneAdapter
	}
}
