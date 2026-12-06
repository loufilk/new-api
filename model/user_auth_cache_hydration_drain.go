package model

import (
	"context"
	"errors"
	"sync"

	"github.com/QuantumNous/new-api/internal/localwriterowners"
	"github.com/bytedance/gopkg/util/gopool"
)

var (
	errUserAuthCacheHydrationOwner     = errors.New("user auth cache hydration drain owner mismatch")
	errUserAuthCacheHydrationUnbounded = errors.New("user auth cache hydration drain requires a bounded context")
	errUserAuthCacheHydrationUnclean   = errors.New("user auth cache hydration drain observed late or incomplete work")
)

// UserAuthCacheHydrationDrain owns only asynchronous, read-triggered user
// cache hydration. A clean result is a local callback-join observation, not
// proof of successful cache publication or a credential-cutover receipt.
type UserAuthCacheHydrationDrain struct {
	mu     sync.Mutex
	active int
	sealed bool
	failed bool
	done   chan struct{}
}

var userAuthCacheHydrationSlot = localwriterowners.NewSlot[UserAuthCacheHydrationDrain](localwriterowners.AuthCacheHydration)

// InstallUserAuthCacheHydrationDrain installs one owner for isolated callers.
// Normal startup publishes this owner atomically with both refund owners.
// A caller must install it before any producer starts. Previously submitted
// work cannot be adopted; the process owner cannot be replaced or uninstalled.
func InstallUserAuthCacheHydrationDrain() (*UserAuthCacheHydrationDrain, error) {
	owner, binding := PrepareUserAuthCacheHydrationDrain()
	if err := localwriterowners.PublishProcess(binding); err != nil {
		return nil, errUserAuthCacheHydrationOwner
	}
	return owner, nil
}

// PrepareUserAuthCacheHydrationDrain allocates an unpublished owner for an
// isolated composition root. Preparing alone cannot change any cache reads.
func PrepareUserAuthCacheHydrationDrain() (*UserAuthCacheHydrationDrain, localwriterowners.Binding) {
	owner := &UserAuthCacheHydrationDrain{done: make(chan struct{})}
	return owner, userAuthCacheHydrationSlot.Prepare(owner)
}

func submitUserAuthCacheHydration(work func()) {
	if owner := userAuthCacheHydrationSlot.LoadProcess(); owner != nil {
		owner.submit(gopool.Go, work)
		return
	}
	gopool.Go(work)
}

func (o *UserAuthCacheHydrationDrain) submit(executor func(func()), work func()) {
	o.mu.Lock()
	if o.sealed {
		// The request has already read the authoritative DB value. Only the
		// derived refresh is omitted. A live producer after seal invalidates
		// this trial, even though the synchronous read semantics are unchanged.
		o.failed = true
		o.mu.Unlock()
		return
	}
	// Own both the scheduling call and its queued callback. The original
	// executor calls the callback once; it can run before scheduling returns.
	o.active += 2
	o.mu.Unlock()

	scheduled := false
	defer func() { o.finish(scheduled) }()
	executor(func() {
		returned := false
		defer func() { o.finish(returned) }()
		work()
		returned = true
	})
	scheduled = true
}

func (o *UserAuthCacheHydrationDrain) finish(returned bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	// A panic still reaches the original caller or pool panic handler.
	o.failed = o.failed || !returned
	o.active--
	if o.sealed && o.active == 0 {
		close(o.done)
	}
}

// Drain seals only after the caller has stopped and joined every producer.
// It does not stop queued callbacks, cancel I/O, or establish that a remote
// server did not execute a command whose reply was lost. A late submission
// invalidates subsequent observations; no local waiter proves future silence.
func (o *UserAuthCacheHydrationDrain) Drain(ctx context.Context) error {
	if o == nil || userAuthCacheHydrationSlot.LoadProcess() != o {
		return errUserAuthCacheHydrationOwner
	}
	return o.drain(ctx)
}

func (o *UserAuthCacheHydrationDrain) drain(ctx context.Context) error {
	if ctx == nil {
		return errUserAuthCacheHydrationUnbounded
	}
	if _, ok := ctx.Deadline(); !ok {
		return errUserAuthCacheHydrationUnbounded
	}
	o.mu.Lock()
	if !o.sealed {
		o.sealed = true
		if o.active == 0 {
			close(o.done)
		}
	}
	o.mu.Unlock()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-o.done:
		o.mu.Lock()
		defer o.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		if o.failed {
			return errUserAuthCacheHydrationUnclean
		}
		return nil
	}
}
