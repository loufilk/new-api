package model

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestUserAuthCacheHydrationDrainOwnsQueuedCallback(t *testing.T) {
	owner := &UserAuthCacheHydrationDrain{done: make(chan struct{})}
	if err := owner.drain(context.Background()); !errors.Is(err, errUserAuthCacheHydrationUnbounded) {
		t.Fatalf("unbounded drain = %v", err)
	}
	var queued func()
	called := false
	owner.submit(func(work func()) { queued = work }, func() { called = true })
	if queued == nil || called {
		t.Fatal("invalid drain sealed admission or work stopped being asynchronous")
	}

	stop, cancel := context.WithTimeout(context.Background(), time.Minute)
	cancel()
	if err := owner.drain(stop); !errors.Is(err, context.Canceled) {
		t.Fatalf("abandoned wait = %v", err)
	}
	select {
	case <-owner.done:
		t.Fatal("the producer returned but its queued callback has not run")
	default:
	}
	expired, release := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer release()
	if err := owner.drain(expired); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired wait = %v", err)
	}
	queued()
	ctx, finish := context.WithTimeout(context.Background(), time.Minute)
	defer finish()
	if err := owner.drain(ctx); err != nil || !called {
		t.Fatalf("joined wait: called=%v, err=%v", called, err)
	}

	owner.submit(func(func()) { t.Fatal("a late callback reached its executor") }, func() {
		t.Fatal("late callback ran")
	})
	if err := owner.drain(ctx); !errors.Is(err, errUserAuthCacheHydrationUnclean) {
		t.Fatalf("late submit did not invalidate a later observation: %v", err)
	}
}

func TestUserAuthCacheHydrationDrainOwnsExecutorReturn(t *testing.T) {
	owner := &UserAuthCacheHydrationDrain{done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	stopped, stop := context.WithCancel(ctx)
	stop()
	owner.submit(func(work func()) {
		work()
		if err := owner.drain(stopped); !errors.Is(err, context.Canceled) {
			t.Fatalf("abandoned wait = %v", err)
		}
		select {
		case <-owner.done:
			t.Fatal("inline callback returning did not finish its executor")
		default:
		}
	}, func() {})
	if err := owner.drain(ctx); err != nil {
		t.Fatalf("wait after scheduling returned = %v", err)
	}
}

func TestUserAuthCacheHydrationDrainKeepsPanicAndFailsClosed(t *testing.T) {
	for _, fail := range []string{"callback", "executor"} {
		t.Run(fail, func(t *testing.T) {
			owner := &UserAuthCacheHydrationDrain{done: make(chan struct{})}
			var queued func()
			run := func(fn func()) (panicked any) {
				defer func() { panicked = recover() }()
				fn()
				return nil
			}
			panicValue := errors.New("original panic")
			p := run(func() {
				owner.submit(func(work func()) {
					queued = work
					if fail == "executor" {
						panic(panicValue)
					}
				}, func() {
					if fail == "callback" {
						panic(panicValue)
					}
				})
			})
			if fail == "callback" {
				if p != nil || queued == nil {
					t.Fatalf("unexpected scheduling result: panic=%v", p)
				}
				p = run(queued)
			} else {
				// The scheduling error did not prove the callback wasn't queued.
				// Until it actually returns, the owner must still account for it.
				stopped, stop := context.WithTimeout(context.Background(), time.Minute)
				stop()
				if err := owner.drain(stopped); !errors.Is(err, context.Canceled) {
					t.Fatalf("abandoned wait = %v", err)
				}
				select {
				case <-owner.done:
					t.Fatal("executor panic was mistaken for callback completion")
				default:
				}
				queued()
			}
			if p != panicValue {
				t.Fatalf("panic propagation changed: got %v", p)
			}
			ctx, finish := context.WithTimeout(context.Background(), time.Minute)
			defer finish()
			if err := owner.drain(ctx); !errors.Is(err, errUserAuthCacheHydrationUnclean) {
				t.Fatalf("panic did not invalidate the trial: %v", err)
			}
		})
	}
}
