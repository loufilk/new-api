package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/localwriterowners"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/service"
)

var scopedWriterObservationAttempt atomic.Bool

// One isolated process only, never a durable handoff. The additional callback
// must name and join every producer outside built-in HTTP/worker/WS ownership.
// Merely supplying a function is not proof that this obligation was fulfilled.
type runtimeWriterObservation struct {
	mu                                                                              sync.Mutex
	shutdownStarted, finishing, invalid, locallyComplete                            bool
	batch                                                                           *model.RuntimeBatchObservation
	joinAdditional, legacy, immediate, hydration, metrics, finalBatch, stopProfiler func(context.Context) error
}

// Uncalled by normal startup. A fresh isolated process must construct this
// before any producer or extension registration. All three callback owners
// publish together or not at all. Owners cannot be uninstalled; a failed
// installation must discard this trial rather than fall back or retry.
func newApplicationRuntimeWithScopedWriterObservation(generation uint64, joinAdditionalProducers func(context.Context) error) (*applicationRuntime, error) {
	if generation == 0 || joinAdditionalProducers == nil {
		return nil, errors.New("scoped writer observation requires generation and producer join")
	}
	batch, err := model.NewRuntimeBatchObservation(generation)
	if err != nil {
		return nil, err
	}
	if !scopedWriterObservationAttempt.CompareAndSwap(false, true) {
		return nil, errors.New("scoped writer observation cannot reuse this process")
	}
	hydration, authBinding := model.PrepareUserAuthCacheHydrationDrain()
	immediate, legacy, refundBindings := service.PreparePairedBillingRefundDrains()
	app := newApplicationRuntime()
	app.writerObservation = &runtimeWriterObservation{
		batch: batch, joinAdditional: joinAdditionalProducers,
		legacy:    func(ctx context.Context) error { _, err := legacy.Drain(ctx); return err },
		immediate: immediate.Drain, hydration: hydration.Drain, metrics: func(ctx context.Context) error {
			return errors.Join(perfmetrics.Drain(ctx), service.DrainTokenRoutingMetrics(ctx))
		},
		finalBatch:   func(ctx context.Context) error { return model.FlushRuntimeDataWithBatchObservation(ctx, batch) },
		stopProfiler: func(context.Context) error { return common.StopPyroScope() },
	}
	// Publication is deliberately last: an occupied slot changes none of
	// the three owners, and no later fallible initialization can escape
	// with a partially installed observation.
	if err := localwriterowners.PublishProcess(refundBindings[0], refundBindings[1], authBinding); err != nil {
		return nil, errors.New("scoped writer observation initialization failed; discard process")
	}
	return app, nil
}
func (o *runtimeWriterObservation) invalidate() {
	o.mu.Lock()
	o.invalid = true
	o.locallyComplete = false
	o.mu.Unlock()
}
func (o *runtimeWriterObservation) beginShutdown() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.shutdownStarted {
		o.invalid = true
		o.locallyComplete = false
		return false
	}
	o.shutdownStarted = true
	return true
}

// finish runs after the built-in producers joined. Every stage shares one
// cleanup deadline; an uncooperative callback stays owned after timeout. A
// failure never falls through to ordinary flush or retries a batch. Even
// success is not a remote ACK, refund receipt, DB fence or exact settlement.
// Owners are sampled in their respective phases, not continuously. Unexpected
// legacy/hydration work after that owner's Drain returns need not invalidate
// this root observation. Immediate callbacks rejected after seal retain durable
// recovery ownership. Actual closure of every producer is a caller precondition.
func (o *runtimeWriterObservation) finish(ctx context.Context) error {
	return o.finishWithAdditionalBilling(ctx, nil)
}

// Additional billing owners drain after every producer/refund owner has
// joined, before metrics and the final legacy batch flush. They share the
// observation's cleanup budget and failure state.
func (o *runtimeWriterObservation) finishWithAdditionalBilling(ctx context.Context, billing func(context.Context) error) (err error) {
	if ctx == nil {
		return errors.New("scoped writer observation requires a deadline")
	}
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("scoped writer observation requires a deadline")
	}
	o.mu.Lock()
	if !o.shutdownStarted || o.finishing || o.invalid {
		o.invalid = true
		o.mu.Unlock()
		return errors.New("scoped writer observation state is invalid")
	}
	o.finishing = true
	o.mu.Unlock()
	returned := false
	defer func() {
		if !returned || err != nil {
			o.invalidate()
		}
	}()
	stages := []func(context.Context) error{o.joinAdditional, o.legacy, o.immediate, o.hydration}
	if billing != nil {
		stages = append(stages, billing)
	}
	stages = append(stages, o.metrics, o.finalBatch, o.stopProfiler)
	for _, stage := range stages {
		if e := ctx.Err(); e != nil {
			return e
		}
		o.mu.Lock()
		invalid := o.invalid
		o.mu.Unlock()
		if invalid {
			return errors.New("scoped writer observation was invalidated")
		}
		if stage == nil {
			return errors.New("scoped writer observation manifest is incomplete")
		}
		if e := stage(ctx); e != nil {
			return errors.New("scoped writer observation stage did not complete")
		}
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	o.mu.Lock()
	if o.invalid {
		o.mu.Unlock()
		return errors.New("scoped writer observation was invalidated")
	}
	o.locallyComplete = true
	o.mu.Unlock()
	returned = true
	return nil
}

// localCompletion reports phase returns only, not future callback silence,
// absence of durable recovery work, or permission to close shared pools.
func (o *runtimeWriterObservation) localCompletion() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.locallyComplete && !o.invalid
}
