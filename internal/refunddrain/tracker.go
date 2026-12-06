// Package refunddrain joins already-admitted work without owning its executor,
// cancellation, durable identity or retry policy.
package refunddrain

import (
	"context"
	"errors"
	"sync"
)

var (
	ErrUnboundedWait = errors.New("refund drain requires a bounded context")
	ErrUncleanWork   = errors.New("refund drain contains an incomplete worker or executor")
	ErrUninitialized = errors.New("refund drain is not initialized")
)

type Tracker struct {
	mu     sync.Mutex
	active int
	sealed bool
	failed bool
	done   chan struct{}
}

func New() *Tracker { return &Tracker{done: make(chan struct{})} }

// Submit counts work before it enters the original executor's queue. The
// executor must call work exactly once. A panic still propagates to the original
// caller or pool panic handler; this tracker does not swallow or replay it.
// A rejected submission must already have a durable recovery owner.
func (t *Tracker) Submit(executor func(func()), work func()) bool {
	if t == nil || executor == nil || work == nil {
		return false
	}
	t.mu.Lock()
	if t.done == nil || t.sealed {
		t.mu.Unlock()
		return false
	}
	// Hold both the scheduling call and its accepted callback. Even an
	// inline executor cannot make completion visible before it returns.
	t.active += 2
	t.mu.Unlock()

	submitted := false
	defer func() { t.finish(submitted) }()
	executor(func() {
		completed := false
		defer func() { t.finish(completed) }()
		work()
		completed = true
	})
	submitted = true
	return true
}

func (t *Tracker) finish(completed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !completed {
		t.failed = true
	}
	t.active--
	if t.sealed && t.active == 0 {
		close(t.done)
	}
}

// Seal must follow admission shutdown and the join of every producer. It only
// prevents new submissions; it never cancels accepted work or releases funds.
func (t *Tracker) Seal() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done == nil || t.sealed {
		return
	}
	t.sealed = true
	if t.active == 0 {
		close(t.done)
	}
}

// Wait is bounded and repeatable, including after an earlier caller timed out.
// Success means accepted callbacks returned, not that their SQL committed or
// every durable refund row was settled. Those need separate reconciliation.
func (t *Tracker) Wait(ctx context.Context) error {
	return t.wait(ctx, false)
}

// Drain uses the same bounded wait, but seals only after validating the
// context. A bad caller must not permanently stop refund submissions.
func (t *Tracker) Drain(ctx context.Context) error {
	return t.wait(ctx, true)
}

func (t *Tracker) wait(ctx context.Context, seal bool) error {
	if t == nil || t.done == nil {
		return ErrUninitialized
	}
	if ctx == nil {
		return ErrUnboundedWait
	}
	if _, ok := ctx.Deadline(); !ok {
		return ErrUnboundedWait
	}
	if seal {
		t.Seal()
	}
	select {
	case <-t.done:
		return t.result()
	case <-ctx.Done():
		select {
		case <-t.done:
			return t.result()
		default:
			return ctx.Err()
		}
	}
}

func (t *Tracker) result() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.failed {
		return ErrUncleanWork
	}
	return nil
}
