package model

import (
	"context"
	"reflect"
	"time"
)

const scopedChatReservationTimeout = 5 * time.Second

// Private provenance for the exact pinned ingress context. It is NOT an
// ingress verifier, a context key, or an authorization in its own right. Only
// the eventual checked receiver issuer can choose it. A catalog, client ID,
// ordinary held row, or separately constructed context supplies no authority.
type scopedChatInvocation struct{ ingress context.Context }

func newScopedChatInvocation(ingress context.Context) *scopedChatInvocation {
	// The actual ingress pin is a nonnil context.WithValue pointer. In
	// particular, equal stateless Background/TODO values are not identities.
	if !scopedChatContextPointer(ingress) || ingress.Err() != nil {
		return nil
	}
	return &scopedChatInvocation{ingress: ingress}
}

func scopedChatContextPointer(ctx context.Context) bool {
	v := reflect.ValueOf(ctx)
	return v.Kind() == reflect.Pointer && !v.IsNil()
}

func (i *scopedChatInvocation) matches(ingress context.Context) bool {
	// Pointer-only equality avoids a panic on custom context implementations
	// with uncomparable dynamic members. Derivation is not an ingress match.
	return i != nil && scopedChatContextPointer(i.ingress) && scopedChatContextPointer(ingress) && i.ingress == ingress && ingress.Err() == nil
}

// Separate evidence for the internally derived, bounded PG reserve operation.
// The timeout context is never returned as a send identity. Successful COMMIT
// is checked while both ingress and this child are alive; once the ACK exists,
// ending the short DB operation does not revoke the still-live ingress.
type scopedChatReservationPhase struct {
	invocation *scopedChatInvocation
	ctx        context.Context
}

func (i *scopedChatInvocation) startReservation(ingress context.Context) (*scopedChatReservationPhase, context.CancelFunc, bool) {
	if !i.matches(ingress) {
		return nil, nil, false
	}
	ctx, cancel := context.WithTimeout(i.ingress, scopedChatReservationTimeout)
	if ctx.Err() != nil {
		cancel()
		return nil, nil, false
	}
	return &scopedChatReservationPhase{invocation: i, ctx: ctx}, cancel, true
}

func (p *scopedChatReservationPhase) liveFor(i *scopedChatInvocation, ingress context.Context) bool {
	return p != nil && p.invocation == i && i.matches(ingress) && p.ctx != nil && p.ctx.Err() == nil
}
