package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
)

const (
	billingSettlementRecoveryWorkerName  = "billing-settlement-recovery"
	billingSettlementRecoveryInterval    = 2 * time.Second
	billingSettlementRecoveryPassTimeout = 8 * time.Second
	billingSettlementRecoveryPassLimit   = 32
)

var (
	errSettlementRecoveryWaitDeadline = errors.New("local billing settlement recovery wait requires a deadline")
	errSettlementRecoveryNotAdmitted  = errors.New("local billing settlement recovery worker not admitted")
	errSettlementRecoveryWorkerExit   = errors.New("local billing settlement recovery worker failed")
)

// The existing combined master is the only production registration caller.
// Serialize admission once in this process, even if that caller is repeated.
// This is not a lease, a role switch, or evidence about any other process.
var masterBillingSettlementRecovery runtimeBillingSettlementRecovery

func startMasterBillingSettlementRecovery(group *lifecycle.Group) {
	masterBillingSettlementRecovery.start(group, RecoverBillingSettlements, func() {
		common.SysError("billing settlement recovery pass incomplete; inspect pending settlement evidence")
	})
}

// runtimeBillingSettlementRecovery owns only one local periodic registration.
// The existing application Group still owns the goroutine, panic supervision
// and forced cancellation of work. Never use this local join to close shared
// resources or to authorize another process to take over settlement.
// The zero value is unregistered; a handle must not be copied after use.
type runtimeBillingSettlementRecovery struct {
	mu             sync.Mutex
	done           chan struct{}
	schedule       context.Context
	cancelSchedule context.CancelFunc
	admitted       bool
	running        bool
	stopping       bool
	joined         bool
	lastPassFailed bool
	workerFailed   bool
}

type runtimeBillingSettlementRecoveryStatus struct {
	admitted, running, stopping, joined bool
	lastPassFailed, workerFailed        bool
}

// start reports local admission only. It rejects duplicate registrations,
// missing dependencies and a group that has already begun draining.
// pass must run synchronously through all work it owns before returning.
func (r *runtimeBillingSettlementRecovery) start(group *lifecycle.Group, pass func(context.Context, int) (int, error), reportIncomplete func()) bool {
	if group == nil || pass == nil || reportIncomplete == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done != nil || r.stopping {
		return false
	}
	r.done = make(chan struct{})
	r.admitted = group.Go(billingSettlementRecoveryWorkerName, func(schedule, work context.Context) {
		r.run(schedule, work, pass, reportIncomplete)
	})
	return r.admitted
}

func (r *runtimeBillingSettlementRecovery) run(parentSchedule, work context.Context, pass func(context.Context, int) (int, error), reportIncomplete func()) {
	schedule, cancel := context.WithCancel(parentSchedule)
	normalExit := false
	defer func() {
		cancel()
		r.mu.Lock()
		defer r.mu.Unlock()
		r.schedule = nil
		r.cancelSchedule = nil
		r.stopping = true
		r.joined = true
		r.workerFailed = !normalExit
		close(r.done)
		// Do not recover a panic. The parent Group must still observe its
		// original worker failure, without including the raw panic payload.
	}()

	r.mu.Lock()
	r.schedule = schedule
	r.cancelSchedule = cancel
	if r.stopping {
		cancel()
	}
	r.mu.Unlock()

	lifecycle.Periodic(schedule, work, func() time.Duration { return billingSettlementRecoveryInterval }, false, func(ctx context.Context) {
		r.mu.Lock()
		// Linearize local stop against admission of this pass. Once admitted,
		// let the pass finish with the parent's independent work context.
		if r.stopping || schedule.Err() != nil {
			r.mu.Unlock()
			return
		}
		r.running = true
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			r.running = false
			r.mu.Unlock()
		}()

		bounded, finish := context.WithTimeout(ctx, billingSettlementRecoveryPassTimeout)
		defer finish()
		_, err := pass(bounded, billingSettlementRecoveryPassLimit)
		incomplete := err != nil && ctx.Err() == nil
		r.mu.Lock()
		r.lastPassFailed = incomplete
		r.mu.Unlock()
		if incomplete {
			reportIncomplete()
		}
	})
	normalExit = true
}

// stopScheduling closes only this registration's admission. It neither
// drains the application's other workers nor cancels this worker's accepted
// pass. An uncooperative callback remains running after any wait deadline.
func (r *runtimeBillingSettlementRecovery) stopScheduling() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopping = true
	if r.cancelSchedule != nil {
		r.cancelSchedule()
	}
}

func (r *runtimeBillingSettlementRecovery) status() runtimeBillingSettlementRecoveryStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return runtimeBillingSettlementRecoveryStatus{
		admitted: r.admitted, running: r.running, joined: r.joined,
		stopping:       r.stopping || r.schedule != nil && r.schedule.Err() != nil,
		lastPassFailed: r.lastPassFailed, workerFailed: r.workerFailed,
	}
}

// wait reports the actual local loop/pass join, including post-cancellation
// failure recording and cache refresh in the synchronous pass. It does not
// stop scheduling or cancel work. The caller must supply a finite deadline.
// Prefer observed completion over a concurrent expiry of a valid deadline,
// consistent with the enclosing Group's wait semantics.
func (r *runtimeBillingSettlementRecovery) wait(ctx context.Context) error {
	if ctx == nil {
		return errSettlementRecoveryWaitDeadline
	}
	if _, ok := ctx.Deadline(); !ok {
		return errSettlementRecoveryWaitDeadline
	}
	r.mu.Lock()
	done, admitted := r.done, r.admitted
	r.mu.Unlock()
	if !admitted {
		return errSettlementRecoveryNotAdmitted
	}
	select {
	case <-done:
	case <-ctx.Done():
		select {
		case <-done:
		default:
			return ctx.Err()
		}
	}
	if r.status().workerFailed {
		return errSettlementRecoveryWorkerExit
	}
	return nil
}
