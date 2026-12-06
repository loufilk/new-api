package service

import (
	"context"
	"errors"
	"sync"

	"github.com/bytedance/gopkg/util/gopool"
)

var (
	errLegacyRefundDrainOwner     = errors.New("legacy refund drain owner mismatch")
	errLegacyRefundDrainUnbounded = errors.New("legacy refund drain requires a deadline")
	errLegacyRefundDrainUnclean   = errors.New("legacy refund drain observed late or uncertain work")
)

// LegacyRefundDrainActivity includes both time inside the pool submission and
// the possibly queued callback. The callback can finish before submission.
type LegacyRefundDrainActivity struct {
	Scheduling int
	Callbacks  int
}

// LegacyRefundDrainObservation is local evidence only, not a refund receipt,
// a Redis acknowledgement, or evidence that database writes are fenced.
type LegacyRefundDrainObservation struct {
	Refund  LegacyRefundDrainActivity
	Cache   LegacyRefundDrainActivity
	Late    bool
	Unknown bool
}

// LegacyRefundDrain observes only non-durable refund callbacks and their
// existing token-cache children within this process.
type LegacyRefundDrain struct {
	mu     sync.Mutex
	sealed bool
	idle   chan struct{}
	state  LegacyRefundDrainObservation
}

// InstallLegacyRefundDrain installs one owner; normal startup publishes the
// paired refund owners and cache owner together. It must be installed before
// starting every legacy producer. It cannot adopt old queued work and cannot
// be uninstalled or replaced. The durable refund executor is independent.
func InstallLegacyRefundDrain() (*LegacyRefundDrain, error) {
	return processBillingRefundOwners.installLegacy()
}

func submitLegacyRefund(work func(enqueueCache func(func() error), markUnknown func())) {
	if o := processBillingRefundOwners.legacyOwner(); o != nil {
		o.submitRoot(gopool.Go, work)
		return
	}
	gopool.Go(func() { work(nil, nil) })
}

func (o *LegacyRefundDrain) submitRoot(executor func(func()), work func(func(func() error), func())) {
	// Access is guarded by o.mu. A child registered by a running root may
	// appear after sealing. A child that escapes the root is late but still
	// scheduled, as is a late root, so this never abandons legacy work.
	running := false
	o.submit(executor, nil, func() bool {
		o.mu.Lock()
		running = true
		o.mu.Unlock()
		defer func() {
			o.mu.Lock()
			running = false
			o.mu.Unlock()
		}()
		work(func(run func() error) {
			o.submit(executor, &running, func() bool { return run() == nil })
		}, o.markUnknown)
		return true
	})
}

func (o *LegacyRefundDrain) submit(executor func(func()), parentRunning *bool, work func() bool) {
	o.mu.Lock()
	leg := &o.state.Refund
	if parentRunning != nil {
		leg = &o.state.Cache
		o.state.Late = o.state.Late || !*parentRunning
	} else {
		o.state.Late = o.state.Late || o.sealed
	}
	if !o.activeLocked() {
		o.idle = make(chan struct{})
	}
	leg.Scheduling++
	leg.Callbacks++
	o.mu.Unlock()

	scheduled := false
	defer func() { o.finish(&leg.Scheduling, scheduled) }()
	executor(func() {
		observed := false
		defer func() { o.finish(&leg.Callbacks, observed) }()
		observed = work()
	})
	scheduled = true
}

func (o *LegacyRefundDrain) activeLocked() bool {
	return o.state.Refund != (LegacyRefundDrainActivity{}) || o.state.Cache != (LegacyRefundDrainActivity{})
}

func (o *LegacyRefundDrain) finish(active *int, observed bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	*active -= 1
	o.state.Unknown = o.state.Unknown || !observed
	if !o.activeLocked() {
		close(o.idle)
	}
}

func (o *LegacyRefundDrain) markUnknown() {
	o.mu.Lock()
	o.state.Unknown = true
	o.mu.Unlock()
}

// Drain seals the observation after the caller has stopped and joined all
// producers. It does not cancel queued work or prevent a future submission.
// A timed-out waiter does not consume the observation or prove completion.
func (o *LegacyRefundDrain) Drain(ctx context.Context) (LegacyRefundDrainObservation, error) {
	if o == nil || processBillingRefundOwners.legacyOwner() != o {
		return LegacyRefundDrainObservation{}, errLegacyRefundDrainOwner
	}
	return o.drain(ctx)
}

func (o *LegacyRefundDrain) drain(ctx context.Context) (LegacyRefundDrainObservation, error) {
	if ctx == nil {
		return LegacyRefundDrainObservation{}, errLegacyRefundDrainUnbounded
	}
	if _, ok := ctx.Deadline(); !ok {
		return LegacyRefundDrainObservation{}, errLegacyRefundDrainUnbounded
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sealed = true
	for o.activeLocked() && ctx.Err() == nil {
		idle := o.idle
		o.mu.Unlock()
		select {
		case <-idle:
		case <-ctx.Done():
		}
		o.mu.Lock()
	}
	if err := ctx.Err(); err != nil {
		return o.state, err
	}
	if o.state.Late || o.state.Unknown {
		return o.state, errLegacyRefundDrainUnclean
	}
	return o.state, nil
}
