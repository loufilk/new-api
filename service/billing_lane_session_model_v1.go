package service

import (
	"context"

	"github.com/QuantumNous/new-api/model"
)

// Private connection to the actual model facades, not a runtime factory. The
// caller must already hold an isolated model store; model deliberately exposes
// no constructor for that capability. A zero/nil store cannot reserve or send.
// Transport injection is still source/synthetic-only: no provider/HTTP client,
// bounded-provider proof, dispatch endpoint or ordinary billing hook is added.
func newPaidLaneModelSession(store *model.PaidLaneV1Store, transport paidLaneTrustedTransport, owner paidLaneOwnerRef, quote paidLaneTextQuote, body []byte, clientIP string, admission paidLaneBoundAdmission) (*paidLaneSession, error) {
	if store == nil {
		return nil, errPaidLaneAdapter
	}
	observer := &paidLaneModelObserver{store: store}
	session, err := newPaidLaneSession(store, store.MarkDispatch, transport, observer.observe, owner, quote, body, clientIP, admission)
	if err != nil {
		return nil, err
	}
	session.state.settle = store.Settle
	return session, nil
}

type paidLaneModelObserver struct{ store *model.PaidLaneV1Store }

// Evidence comes only from the private same-attempt capture. No raw request,
// native response, credential or computed charge is handed to the model. The
// model owns pricing and exact durable comparison using its original quote.
func (p *paidLaneModelObserver) observe(ctx context.Context, ref model.PaidLaneV1OwnerRef, evidence paidLaneTerminalUsageEvidence) (paidLaneObservedReceipt, error) {
	if p == nil || p.store == nil || ctx == nil || ctx.Err() != nil || ref != paidLaneModelOwnerRef(evidence.Owner) {
		return paidLaneObservedReceipt{}, errPaidLaneAdapter
	}
	proof := model.PaidLaneV1TerminalUsageProof{
		OutboundDigest: evidence.OutboundDigest, TerminalResponseDigest: evidence.ResponseDigest,
		PromptTokens: evidence.PromptTokens, CompletionTokens: evidence.CompletionTokens, TotalTokens: evidence.TotalTokens,
	}
	receipt, echoed, err := p.store.Observe(ctx, ref, proof)
	if err != nil || ctx.Err() != nil || echoed != proof || !receipt.Committed || receipt.Owner != ref {
		return paidLaneObservedReceipt{}, errPaidLaneAdapter
	}
	return paidLaneObservedReceipt{Receipt: receipt, Evidence: evidence}, nil
}
