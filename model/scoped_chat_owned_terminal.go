package model

import (
	"context"
	"sync/atomic"
)

// A committed claim gets its own terminal actor only after exact same-call
// permit consumption. This is identity, not proof of a send or a response.
// Unlike a bare request ID or a digest supplied by another package, a caller
// cannot name, create, extract, or attach this private actor to a claim.
type scopedChatTerminalActor struct {
	claim *scopedChatCommittedState
	taken atomic.Bool
}

// This is the model-side boundary for a future *concrete* owned transport
// proof. There intentionally is no constructor, callback, interface, runtime
// literal or adapter crossing the import boundary. Tests may make test-owner
// values in this package; they do not qualify received-response provenance.
// Do not export this type or add a mint accepting scalar usage/bytes/headers.
type scopedChatOwnedTerminal struct {
	actor *scopedChatTerminalActor
	usage scopedChatTerminalUsage
}

func (t *scopedChatOwnedTerminal) take(ctx context.Context, store *ScopedChatClaimStore, claim *ScopedChatCommittedClaim) (scopedChatTerminalUsage, bool) {
	var none scopedChatTerminalUsage
	if t == nil || t.actor == nil || store == nil || claim == nil || claim.state == nil || claim.state.store != store ||
		!claim.state.receiver.sameInvocation(ctx) || t.actor.claim != claim.state || claim.state.terminalActor.Load() != t.actor {
		return none, false
	}
	// A foreign actor, claim, store or context cannot burn the original attempt.
	// A matched immutable terminal is nominated at most once, even after a
	// lost database ACK. Durable recovery is a separate future authority; this
	// handle never releases or re-sends on failure.
	if !t.actor.taken.CompareAndSwap(false, true) {
		return none, false
	}
	return t.usage, true
}
