package main

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func observationFixture(calls *[]string, fail string) *runtimeWriterObservation {
	step := func(name string) func(context.Context) error {
		return func(context.Context) error {
			*calls = append(*calls, name)
			if fail == name {
				return errors.New("synthetic")
			}
			return nil
		}
	}
	return &runtimeWriterObservation{joinAdditional: step("additional"), legacy: step("legacy+cache"), immediate: step("immediate"), hydration: step("hydration"), metrics: step("metrics"), finalBatch: step("batch"), stopProfiler: step("profiler")}
}
func TestScopedWriterObservationOrderAndNoRetry(t *testing.T) {
	var calls []string
	o := observationFixture(&calls, "")
	if !o.beginShutdown() {
		t.Fatal("initial shutdown")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := o.finish(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"additional", "legacy+cache", "immediate", "hydration", "metrics", "batch", "profiler"}
	if !reflect.DeepEqual(calls, want) || !o.localCompletion() {
		t.Fatalf("order/completion: %v", calls)
	}
	if err := o.finish(ctx); err == nil || o.localCompletion() {
		t.Fatal("repeat must poison trial")
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatal("repeated finalization")
	}
}
func TestScopedWriterObservationFailureStopsBeforeFlush(t *testing.T) {
	for _, failure := range []string{"additional", "legacy+cache", "immediate", "hydration", "metrics", "batch"} {
		t.Run(failure, func(t *testing.T) {
			var calls []string
			o := observationFixture(&calls, failure)
			o.beginShutdown()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if o.finish(ctx) == nil || o.localCompletion() {
				t.Fatal("false success")
			}
			if calls[len(calls)-1] != failure {
				t.Fatalf("continued past failure %v", calls)
			}
			n := len(calls)
			_ = o.finish(ctx)
			if len(calls) != n {
				t.Fatal("retry")
			}
		})
	}
}
func TestScopedWriterObservationInvalidAndCancelledContext(t *testing.T) {
	var calls []string
	o := observationFixture(&calls, "")
	o.beginShutdown()
	if o.finish(context.Background()) == nil {
		t.Fatal("unbounded")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	cancel()
	if o.finish(ctx) == nil || len(calls) != 0 || o.localCompletion() {
		t.Fatal("cancelled execution")
	}
}
func TestScopedWriterObservationExplicitInvalidation(t *testing.T) {
	var calls []string
	o := observationFixture(&calls, "")
	o.beginShutdown()
	o.finalBatch = func(context.Context) error { o.invalidate(); return nil }
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if o.finish(ctx) == nil || o.localCompletion() {
		t.Fatal("explicit invalidation lost")
	}
}
func TestScopedWriterObservationPanicRemainsFailure(t *testing.T) {
	var calls []string
	o := observationFixture(&calls, "")
	o.beginShutdown()
	o.legacy = func(context.Context) error { panic("synthetic") }
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	func() {
		defer func() {
			if recover() == nil {
				t.Error("panic swallowed")
			}
		}()
		_ = o.finish(ctx)
	}()
	if o.localCompletion() || len(calls) != 1 {
		t.Fatal("panic accepted or final flush ran")
	}
}
func TestScopedWriterObservationNeverApprovesPoolClose(t *testing.T) {
	var calls []string
	app := newApplicationRuntime()
	app.writerObservation = observationFixture(&calls, "")
	if app.Shutdown(&http.Server{}) {
		t.Fatal("local observation cannot authorize shared pool close")
	}
	if !app.writerObservation.localCompletion() {
		t.Fatal("local callbacks did not complete")
	}
	if app.Shutdown(&http.Server{}) {
		t.Fatal("repeated shutdown")
	}
}

func TestScopedWriterObservationTimeoutRetainsRunningWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls []string
		app := newApplicationRuntime()
		o := observationFixture(&calls, "")
		app.writerObservation = o
		entered, release, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
		o.finalBatch = func(context.Context) error { close(entered); <-release; close(returned); return nil }
		result := make(chan bool, 1)
		go func() { result <- app.Shutdown(&http.Server{}) }()
		<-entered
		if <-result {
			t.Fatal("timeout approved pool closure")
		}
		select {
		case <-returned:
			t.Fatal("work was cancelled or declared complete")
		default:
		}
		if o.localCompletion() {
			t.Fatal("timeout marked locally complete")
		}
		close(release)
		synctest.Wait()
		if o.localCompletion() {
			t.Fatal("late completion erased timeout")
		}
	})
}
