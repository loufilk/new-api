package service

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
)

// This private composition is a synthetic/source-contract seam only. There is
// no production constructor, route, provider, credential, HTTP client or retry.
// A future transport must consume the exact body once, retain ctx cancellation,
// prohibit redirects/automatic retries, and return its own original COMPLETE
// buffered native response. The callback's existence does not establish that
// any provider has qualified bounded input/output or real transport provenance.
type paidLaneTransportSend func(context.Context, paidLaneTransportRequest) (status int, native []byte, readErr error)

// The fence wraps the final transport callback, not just dispatch marking.
// The model implementation consumes a fresh opaque attempt and keeps its control
// lock through the callback. Synthetic tests supply their explicit fixture.
type paidLaneDispatchFence func(context.Context, []byte, func(context.Context, []byte) error) error

// An isolated transport registration pins its independent account/policy
// identity. Passing a proof identity as a request argument alone would not
// bind the selected consumer. A real implementation must also enforce this
// identity when selecting credentials/headers; none is registered here.
type paidLaneTrustedTransport struct {
	provider paidLaneProviderBillingRef
	send     paidLaneTransportSend
}

type paidLaneTransportRequest struct {
	Owner    paidLaneOwnerRef           `json:"-"`
	Quote    paidLaneTextQuote          `json:"-"`
	Body     []byte                     `json:"-"`
	Provider paidLaneProviderBillingRef `json:"-"`
}

// A callback must atomically write/compare exact evidence, price the original
// durable quote and return proof only after its OWN outer COMMIT ACK. The
// private model adapter uses Store.Observe; no runtime constructor registers
// this flow. Echoing supplied evidence without that transaction is invalid.
type paidLaneObserveTerminal func(context.Context, model.PaidLaneV1OwnerRef, paidLaneTerminalUsageEvidence) (paidLaneObservedReceipt, error)

type paidLaneObservedReceipt struct {
	Receipt  model.PaidLaneV1Receipt
	Evidence paidLaneTerminalUsageEvidence
}

type paidLaneSession struct{ state *paidLaneSessionState }

type paidLaneSessionState struct {
	attempted atomic.Bool
	store     paidLaneOwnerModelStore
	gate      *paidLaneDispatchGate
	fence     paidLaneDispatchFence
	transport paidLaneTrustedTransport
	observe   paidLaneObserveTerminal
	settle    paidLaneSettleOriginal
	owner     paidLaneOwnerRef
	quote     paidLaneTextQuote
	admission paidLaneBoundAdmission
	clientIP  string
}

// Acknowledged is only the last verified durable state. Stage describes local
// progress, NOT a persisted unknown transition. An uncertain/error result never
// releases funds, authorizes a new attempt, or falls through to ordinary billing.
// Reconciliation remains required after observation until the original owner
// is settled. SettlementPending marks that normal continuation explicitly.
// AccountingCommitted attests the separate exact model Settle COMMIT, not
// analytics delivery; AnalyticsUnconfirmed remains true after that outcome.
type paidLaneSessionResult struct {
	Acknowledged           paidLaneOwnerAck
	Stage                  string
	RequiresReconciliation bool
	SettlementPending      bool
	AccountingCommitted    bool
	AnalyticsUnconfirmed   bool
	settlement             *paidLaneSettlementContinuation
}

func newPaidLaneSession(store paidLaneOwnerModelStore, mark paidLaneMarkDispatch, fence paidLaneDispatchFence, transport paidLaneTrustedTransport, observe paidLaneObserveTerminal, owner paidLaneOwnerRef, quote paidLaneTextQuote, body []byte, clientIP string, admission paidLaneBoundAdmission) (*paidLaneSession, error) {
	if store == nil || fence == nil || transport.send == nil || observe == nil || transport.provider != admission.provider {
		return nil, errPaidLaneAdapter
	}
	gate, err := newPaidLaneDispatchGate(mark, owner, quote, body, clientIP)
	if err != nil {
		return nil, err
	}
	_, digest, err := paidlanequote.Canonical(paidlanequote.Quote(quote))
	if err != nil || digest != owner.QuoteDigest {
		return nil, errPaidLaneAdapter
	}
	return &paidLaneSession{state: &paidLaneSessionState{store: store, gate: gate, fence: fence, transport: transport,
		observe: observe, owner: owner, quote: quote, admission: admission, clientIP: clientIP}}, nil
}

// run is deliberately not resumable. Duplicate clicks, wrapper copies and
// concurrent calls share one local attempt. Recovery uses original-owner lookup,
// never reconstructs this session to resend. The model marker must independently
// reject any persisted replay, even if a caller constructs a different session.
func (s *paidLaneSession) run(ctx context.Context) (paidLaneSessionResult, error) {
	result := paidLaneSessionResult{Stage: "not_started"}
	if s == nil || s.state == nil || !s.state.attempted.CompareAndSwap(false, true) || ctx == nil || ctx.Err() != nil {
		return result, errPaidLaneAdapter
	}
	r := s.state
	// Keep the qualified registration by value across all asynchronous or
	// callback work. A later replacement in a caller's registry cannot select
	// a different sender after the first callback has already reserved funds.
	transport, admission, fence := r.transport, r.admission, r.fence
	if fence == nil || transport.send == nil || transport.provider != admission.provider {
		result.Stage = "bound_rejected"
		return result, errPaidLaneAdapter
	}
	// Proof checks the dispatch gate's privately frozen bytes, not a caller's
	// mutable slice. No funding callback runs without the same exact owner's
	// registered provider/account/policy coverage. The transport receives that
	// original binding too; there is still no live transport implementation.
	result.Stage = "bound_rejected"
	receipt, attempted, err := admission.reserve(ctx, r.store, r.owner, r.quote, bytes.Clone(r.gate.state.body), r.clientIP)
	if attempted {
		result.Stage, result.RequiresReconciliation = "reserve_pending", true
	}
	if err != nil || ctx.Err() != nil {
		if ctx.Err() == nil && errors.Is(err, model.ErrBillingLaneV1GrantFull) {
			result.Stage = "grant_capacity_exhausted"
			return result, errors.Join(errPaidLaneAdapter, model.ErrBillingLaneV1GrantFull)
		}
		return result, errPaidLaneAdapter // no underlying error/URL/body disclosure
	}
	ack, err := paidLaneModelReceiptAck(r.owner, receipt)
	if err != nil {
		return result, errPaidLaneAdapter
	}
	result.Acknowledged = ack
	if receipt.Replayed || ack.State != "lane_held_v1" {
		result.Stage = "recovery_required"
		return result, errPaidLaneAdapter // even a held replay is not a fresh send
	}

	result.Stage = "dispatch_pending"
	ticket, err := r.gate.authorize(ctx)
	if err != nil {
		return result, errPaidLaneAdapter // ambiguous mark is retained, never undone
	}
	result.Acknowledged = paidLaneOwnerAck{Owner: r.owner, State: "lane_dispatched_v1"}
	result.Stage = "dispatch_recorded"
	input, err := ticket.take(ctx)
	if err != nil || input.claimEnqueue(ctx) != nil {
		return result, errPaidLaneAdapter
	}
	// The consumer receives an independent byte slice. It cannot mutate the
	// bytes/hash retained for the same attempt's terminal-evidence comparison.
	// All phases use this original lifecycle, not Background/WithoutCancel.
	result.Stage = "dispatch_fence_pending"
	var status int
	var native []byte
	var readErr error
	var transportTaken atomic.Bool
	err = fence(ctx, bytes.Clone(input.Body), func(sendCtx context.Context, body []byte) error {
		if !transportTaken.CompareAndSwap(false, true) || sendCtx == nil || sendCtx.Err() != nil || ctx.Err() != nil {
			return errPaidLaneAdapter
		}
		result.Stage = "transport_unknown"
		status, native, readErr = transport.send(sendCtx, paidLaneTransportRequest{
			Owner: r.owner, Quote: r.quote, Body: body, Provider: admission.provider,
		})
		return readErr
	})
	if err != nil || ctx.Err() != nil {
		return result, errPaidLaneAdapter
	}
	evidence, err := capturePaidLaneTerminalUsage(ctx, input, status, native, readErr)
	if err != nil {
		return result, errPaidLaneAdapter
	}
	result.Stage = "observe_pending"
	observed, err := r.observe(ctx, paidLaneModelOwnerRef(r.owner), evidence)
	if err != nil || ctx.Err() != nil || observed.Evidence != evidence {
		return result, errPaidLaneAdapter // uncertain COMMIT is NOT an observed ACK
	}
	ack, err = paidLaneModelReceiptAck(r.owner, observed.Receipt)
	if err != nil || (ack.State != "lane_observed_v1" && ack.State != "lane_review_v1") ||
		(ack.State == "lane_observed_v1" && ack.Actual == 0) {
		return result, errPaidLaneAdapter
	}
	result.Acknowledged = ack
	if ack.State == "lane_review_v1" {
		result.Stage = "review_required"
		return result, errPaidLaneAdapter // overflow/cap evidence stays held
	}
	result.Stage, result.SettlementPending = "observed_pending_settlement", true
	if r.settle == nil {
		return result, nil // observation-only source fixture
	}
	continuation, err := newPaidLaneSettlementContinuation(r.store, r.settle, r.owner, ack)
	if err != nil {
		return result, errPaidLaneAdapter
	}
	return continuation.attempt(ctx)
}
