package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/pkg/lifecycle"
)

// Callback fixtures only. These never call the real settlement pass. Running
// the service package still requires its existing isolated TestMain setup.
func TestRuntimeBillingSettlementRecoveryLocalDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		group := lifecycle.NewGroup()
		defer group.BeginDrain()
		var worker runtimeBillingSettlementRecovery
		var calls atomic.Int32
		type startedPass struct {
			ctx       context.Context
			limit     int
			startedAt time.Time
		}
		entered := make(chan startedPass, 1)
		release := make(chan struct{})
		var releaseOnce sync.Once
		finish := func() { releaseOnce.Do(func() { close(release) }) }
		defer finish()
		pass := func(ctx context.Context, limit int) (int, error) {
			if calls.Add(1) == 1 {
				entered <- startedPass{ctx, limit, time.Now()}
				<-release
			}
			return 0, nil
		}
		startTime := time.Now()
		if !worker.start(group, pass, func() {}) || worker.start(group, pass, func() {}) {
			t.Fatal("settlement runner must accept exactly one registration")
		}
		synctest.Wait()
		time.Sleep(2*time.Second - time.Nanosecond)
		synctest.Wait()
		if calls.Load() != 0 {
			t.Fatal("first pass fired before the existing two-second delay")
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		var started startedPass
		select {
		case started = <-entered:
		default:
			t.Fatal("first pass did not start at the existing delay")
		}
		deadline, ok := started.ctx.Deadline()
		if !ok || deadline.Sub(started.startedAt) != 8*time.Second || started.limit != 32 || started.startedAt.Sub(startTime) != 2*time.Second {
			t.Fatal("existing delay, pass deadline or row limit changed")
		}
		worker.stopScheduling()
		worker.stopScheduling()
		if status := worker.status(); !status.admitted || !status.running || !status.stopping || status.joined {
			t.Fatalf("expected locally draining, still-running pass: %+v", status)
		}
		if !group.Go("synthetic-other-worker", func(context.Context, context.Context) {}) {
			t.Fatal("local stop incorrectly drained the parent group")
		}
		short, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		defer cancel()
		if err := worker.wait(short); !errors.Is(err, context.DeadlineExceeded) || started.ctx.Err() != nil {
			t.Fatal("local wait timeout incorrectly cancelled or certified the pass")
		}
		finish()
		synctest.Wait()
		if err := worker.wait(short); err != nil {
			t.Fatalf("known join must take precedence over waiter deadline: %v", err)
		}
		joined := worker.status()
		if !joined.admitted || joined.running || !joined.stopping || !joined.joined || joined.workerFailed {
			t.Fatalf("unexpected local joined state: %+v", joined)
		}
		// Even an already completed runner must not legitimize a missing
		// bound. Use the joined state so this regression cannot hang if
		// the validation is accidentally removed.
		cancelOnly, stop := context.WithCancel(context.Background())
		stop()
		for _, invalid := range []context.Context{nil, context.Background(), cancelOnly} {
			if err := worker.wait(invalid); !errors.Is(err, errSettlementRecoveryWaitDeadline) || worker.status() != joined {
				t.Fatal("nil or deadline-free wait must reject without changing custody")
			}
		}
		time.Sleep(4 * time.Second)
		if calls.Load() != 1 || worker.start(group, pass, func() {}) {
			t.Fatal("stopped one-shot runner started additional work")
		}
	})
}

func TestRuntimeBillingSettlementRecoveryParentDrainAndForcedWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		group := lifecycle.NewGroup()
		defer group.BeginDrain()
		defer group.ForceCancel()
		var worker runtimeBillingSettlementRecovery
		var logs atomic.Int32
		entered := make(chan context.Context, 1)
		cancelled := make(chan struct{})
		metadataReturned := make(chan struct{})
		var metadataOnce sync.Once
		finish := func() { metadataOnce.Do(func() { close(metadataReturned) }) }
		defer finish()
		if !worker.start(group, func(ctx context.Context, _ int) (int, error) {
			entered <- ctx
			<-ctx.Done()
			close(cancelled)
			// Model a synchronous tail surviving cancellation, as does
			// the real pass's bounded failure-metadata write.
			<-metadataReturned
			return 0, ctx.Err()
		}, func() { logs.Add(1) }) {
			t.Fatal("worker not admitted")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		var passCtx context.Context
		select {
		case passCtx = <-entered:
		default:
			t.Fatal("no pass entered")
		}
		group.BeginDrain()
		if !worker.status().stopping || passCtx.Err() != nil {
			t.Fatal("parent quiesce cancelled the accepted pass")
		}
		group.ForceCancel()
		synctest.Wait()
		select {
		case <-cancelled:
		default:
			t.Fatal("parent force cancellation did not reach work")
		}
		short, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		defer cancel()
		if err := worker.wait(short); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("cancellation mistaken for pass join: %v", err)
		}
		if err := group.Wait(short); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("parent failed to retain the still-running pass: %v", err)
		}
		finish()
		synctest.Wait()
		if err := worker.wait(short); err != nil {
			t.Fatalf("local join failed after complete return: %v", err)
		}
		if err := group.Wait(short); err != nil {
			t.Fatalf("parent join failed after complete return: %v", err)
		}
		if logs.Load() != 0 || worker.status().lastPassFailed {
			t.Fatal("parent work cancellation changed the legacy failure log rule")
		}
	})
}

func TestRuntimeBillingSettlementRecoveryFailureRemainsSupervised(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		group := lifecycle.NewGroup()
		defer group.BeginDrain()
		var worker runtimeBillingSettlementRecovery
		var calls, logs atomic.Int32
		if !worker.start(group, func(ctx context.Context, _ int) (int, error) {
			switch calls.Add(1) {
			case 1:
				<-ctx.Done()
				return 0, ctx.Err()
			case 2:
				return 1, nil
			default:
				panic("private fixture panic detail")
			}
		}, func() { logs.Add(1) }) {
			t.Fatal("worker not admitted")
		}
		time.Sleep(10 * time.Second) // first delay plus first pass timeout
		synctest.Wait()
		if logs.Load() != 1 || !worker.status().lastPassFailed || worker.status().joined {
			t.Fatal("pass timeout must log once, without ending the scheduler")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if calls.Load() != 2 || logs.Load() != 1 || worker.status().lastPassFailed {
			t.Fatal("pass failure prevented normal subsequent recovery")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		stop, cancel := context.WithTimeout(context.Background(), 0)
		defer cancel()
		if err := worker.wait(stop); !errors.Is(err, errSettlementRecoveryWorkerExit) {
			t.Fatalf("local wait hid terminal worker failure: %v", err)
		}
		if status := worker.status(); !status.joined || !status.workerFailed || status.running {
			t.Fatalf("unexpected terminal state: %+v", status)
		}
		group.BeginDrain()
		if err := group.Wait(stop); err == nil || err.Error() != "background worker billing-settlement-recovery panicked" {
			t.Fatalf("parent lost the legacy, sanitized worker failure: %v", err)
		}
	})
}

func TestRuntimeBillingSettlementRecoveryRejectedAdmissionIsNotJoin(t *testing.T) {
	group := lifecycle.NewGroup()
	group.BeginDrain()
	var late, stopped runtimeBillingSettlementRecovery
	pass := func(context.Context, int) (int, error) { panic("unadmitted pass ran") }
	stopped.stopScheduling()
	if late.start(group, pass, func() {}) || stopped.start(lifecycle.NewGroup(), pass, func() {}) {
		t.Fatal("draining parent or previously stopped local runner admitted work")
	}
	bounded, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, worker := range []*runtimeBillingSettlementRecovery{&late, &stopped} {
		if status := worker.status(); status.admitted || status.running || status.joined {
			t.Fatalf("unadmitted runner reported live or joined: %+v", status)
		}
		if err := worker.wait(bounded); !errors.Is(err, errSettlementRecoveryNotAdmitted) {
			t.Fatalf("unadmitted wait unexpectedly succeeded: %v", err)
		}
	}
}
