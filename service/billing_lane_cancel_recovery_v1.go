package service

import (
	"context"

	"github.com/QuantumNous/new-api/model"
)

type paidLaneCancelBeforeDispatch func(context.Context, model.PaidLaneV1OwnerRef) (model.PaidLaneV1CancellationReceipt, error)

// This private recovery handle can only ask the model to cancel its original
// request. It has no transport, ordinary wallet writer, or alternative owner.
// It is never constructed or called by the request timeout/cancel path. The
// caller supplies the original persisted binding, not a current Key/price.
type paidLaneOriginalCancellation struct {
	owner  paidLaneOwnerRef
	cancel paidLaneCancelBeforeDispatch
}

type paidLaneCancellationAck struct {
	Owner                 paidLaneOwnerRef `json:"-"`
	CancellationReceiptID string           `json:"-"`
	Replayed              bool
}

func newPaidLaneModelCancellation(store *model.PaidLaneV1Store, owner paidLaneOwnerRef) (*paidLaneOriginalCancellation, error) {
	if store == nil || !owner.valid() {
		return nil, errPaidLaneAdapter
	}
	return &paidLaneOriginalCancellation{owner: owner, cancel: store.CancelBeforeDispatch}, nil
}

// Each explicit call uses the same original binding and invokes the model at
// most once. A previous timeout or a read-only lookup is NOT non-dispatch
// proof. The model checks the durable state under lock, atomically returns the
// hold to its original grant, and returns a receipt only after outer COMMIT.
// If its acknowledgement was lost, the caller may explicitly confirm/replay
// the same original receipt; no automatic retry, dispatch or fallback occurs.
func (r *paidLaneOriginalCancellation) attempt(ctx context.Context) (paidLaneCancellationAck, error) {
	if r == nil || ctx == nil || ctx.Err() != nil || r.cancel == nil || !r.owner.valid() {
		return paidLaneCancellationAck{}, errPaidLaneAdapter
	}
	ref := paidLaneModelOwnerRef(r.owner)
	receipt, err := r.cancel(ctx, ref)
	if err != nil || ctx.Err() != nil || !receipt.Committed || receipt.Owner != ref ||
		receipt.State != "lane_refunded_v1" || receipt.CancellationReceiptID != ref.RequestID {
		return paidLaneCancellationAck{}, errPaidLaneAdapter
	}
	return paidLaneCancellationAck{
		Owner: r.owner, CancellationReceiptID: receipt.CancellationReceiptID, Replayed: receipt.Replayed,
	}, nil
}
