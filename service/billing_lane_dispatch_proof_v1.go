package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"sync/atomic"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
)

// Unwired source contract for the model's future sealed MarkDispatch port.
// The callback must execute the attempted transition itself and return fresh
// only for its own top-level COMMIT ACK, never from a cached or looked-up receipt.
// No production constructor, real transport, or active port uses this type.
type paidLaneMarkDispatch func(context.Context, model.PaidLaneV1OwnerRef, [sha256.Size]byte, string) (model.PaidLaneV1Receipt, bool, error)

// The gate and ticket share state by pointer, so copying their wrapper values
// cannot grant another attempt/permission. The retained bytes are exclusively
// owned; no mutable selection, plugin, body builder or request retry is needed
// to consume them. They are never sent to the model or logged here.
type paidLaneDispatchGate struct{ state *paidLaneDispatchGateState }

type paidLaneDispatchGateState struct {
	attempted atomic.Bool
	mark      paidLaneMarkDispatch
	owner     paidLaneOwnerRef
	outbound  [sha256.Size]byte
	body      []byte
	clientIP  string
}

func newPaidLaneDispatchGate(mark paidLaneMarkDispatch, owner paidLaneOwnerRef, quote paidLaneTextQuote, body []byte, clientIP string) (*paidLaneDispatchGate, error) {
	if mark == nil || !owner.valid() {
		return nil, errPaidLaneAdapter
	}
	frozen := bytes.Clone(body)
	digest, err := quote.digest()
	if err != nil || digest != owner.QuoteDigest || sha256.Sum256(frozen) != quote.OutboundDigest {
		return nil, errPaidLaneAdapter
	}
	return &paidLaneDispatchGate{state: &paidLaneDispatchGateState{
		mark: mark, owner: owner, outbound: quote.OutboundDigest, body: frozen, clientIP: clientIP,
	}}, nil
}

// authorize is one attempt, not a loop. An ambiguous result, stale receipt,
// or canceled context burns the local attempt. A new gate for the same owner
// still cannot authorize a replay: the trusted model must independently fence
// the fresh transition and never mark an already-dispatched owner fresh.
func (g *paidLaneDispatchGate) authorize(ctx context.Context) (*paidLaneDispatchTicket, error) {
	if g == nil || g.state == nil || !g.state.attempted.CompareAndSwap(false, true) || ctx == nil || ctx.Err() != nil {
		return nil, errPaidLaneAdapter
	}
	s := g.state
	receipt, fresh, err := s.mark(ctx, paidLaneModelOwnerRef(s.owner), s.outbound, s.clientIP)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil || !fresh || !receipt.Committed || receipt.Replayed || receipt.State != "lane_dispatched_v1" ||
		receipt.Owner != paidLaneModelOwnerRef(s.owner) || receipt.Actual != 0 || receipt.AccountingEventID != "" {
		return nil, errPaidLaneAdapter
	}
	_, committedDigest, err := paidlanequote.Canonicalize(receipt.Quote)
	if err != nil || committedDigest != s.owner.QuoteDigest {
		return nil, errPaidLaneAdapter
	}
	return &paidLaneDispatchTicket{state: &paidLaneDispatchTicketState{
		owner: s.owner, outbound: s.outbound, body: s.body, authorizedCtx: ctx,
	}}, nil
}

type paidLaneDispatchTicket struct{ state *paidLaneDispatchTicketState }

type paidLaneDispatchTicketState struct {
	taken         atomic.Bool
	owner         paidLaneOwnerRef
	outbound      [sha256.Size]byte
	body          []byte
	authorizedCtx context.Context
	enqueueState  atomic.Uint32 // 0: unused, 1: consumed/rejected, 2: locally accepted
	terminalTaken atomic.Bool
}

// Consuming a ticket yields exactly one ephemeral enqueue input, not delivery
// proof. There is no serialization, recovery constructor, queue, or HTTP
// consumer. A future queue must honor ctx and must not retry ambiguous sends;
// a canceled/failed enqueue does not undo the persisted dispatch record.
type paidLaneDispatchInput struct {
	Owner          paidLaneOwnerRef `json:"-"`
	OutboundDigest [sha256.Size]byte
	Body           []byte `json:"-"`
	attempt        *paidLaneDispatchTicketState
	takeCtx        context.Context
}

func (t *paidLaneDispatchTicket) take(ctx context.Context) (paidLaneDispatchInput, error) {
	if t == nil || t.state == nil || !t.state.taken.CompareAndSwap(false, true) || ctx == nil || ctx.Err() != nil ||
		t.state.authorizedCtx == nil || t.state.authorizedCtx.Err() != nil {
		return paidLaneDispatchInput{}, errPaidLaneAdapter
	}
	return paidLaneDispatchInput{Owner: t.state.owner, OutboundDigest: t.state.outbound, Body: bytes.Clone(t.state.body), attempt: t.state, takeCtx: ctx}, nil
}

// claimEnqueue is the last local guard before a future I/O consumer. A new
// Background cannot replace either original lifecycle. The caller must still
// use these exact bytes, the frozen route, and a cancellation-aware transport
// with no automatic resend. This claim never performs or proves a network send.
func (i paidLaneDispatchInput) claimEnqueue(ctx context.Context) error {
	a := i.attempt
	if a == nil || !a.taken.Load() || !a.enqueueState.CompareAndSwap(0, 1) ||
		!i.matchesAttempt() || ctx == nil || ctx.Err() != nil || i.takeCtx == nil || i.takeCtx.Err() != nil ||
		a.authorizedCtx == nil || a.authorizedCtx.Err() != nil {
		return errPaidLaneAdapter
	}
	a.enqueueState.Store(2)
	return nil
}

func (i paidLaneDispatchInput) matchesAttempt() bool {
	return i.attempt != nil && i.Owner == i.attempt.owner && i.OutboundDigest == i.attempt.outbound &&
		sha256.Sum256(i.Body) == i.attempt.outbound
}
