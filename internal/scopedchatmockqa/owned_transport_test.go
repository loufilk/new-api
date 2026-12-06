//go:build scoped_chat_original_pg_qa

package scopedchatmockqa

import (
	"context"
	"crypto/sha256"
	"testing"
)

type refusedPermit struct{ calls int }

func (p *refusedPermit) Consume(context.Context, [sha256.Size]byte, [sha256.Size]byte) error {
	p.calls++
	return errFixture
}

// Pure pre-I/O regressions: no sockets, server, permits or DB are started.
func TestOwnedTransportRejectsMissingForeignAndCanceledBeforeClaim(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	permit := &refusedPermit{}
	for _, p := range []*Plan{nil, {}, {state: &planState{ctx: ctx}}} {
		terminal, err := p.SendOwned(context.Background(), permit)
		if err == nil || terminal != nil {
			t.Fatal("invalid invocation accepted")
		}
	}
	cancel()
	terminal, err := (&Plan{state: &planState{ctx: ctx}}).SendOwned(ctx, permit)
	if err == nil || terminal != nil || permit.calls != 0 {
		t.Fatal("invalid invocation reached claim")
	}
}

func TestOwnedTerminalForeignAndCopyCannotReplay(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	owner := &refusedPermit{}
	other := &refusedPermit{}
	s := &planState{ctx: ctx}
	s.requests.Store(1)
	p := &Plan{state: s}
	terminal := &Terminal{state: &terminalState{plan: s, ctx: ctx, permit: owner, digest: sha256.Sum256([]byte("synthetic-pure-test"))}}
	copied := *terminal
	if _, _, _, ok := terminal.Take(ctx, p, other); ok || terminal.state.taken.Load() {
		t.Fatal("foreign permit changed owner")
	}
	if _, _, _, ok := terminal.Take(ctx, p, owner); !ok {
		t.Fatal("own test terminal rejected")
	}
	if _, _, _, ok := terminal.Take(ctx, p, owner); ok {
		t.Fatal("terminal replay accepted")
	}
	if _, _, _, ok := copied.Take(ctx, p, owner); ok {
		t.Fatal("copied envelope bypassed one-use state")
	}
}
