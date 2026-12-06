package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRuntimeFinalizationExpiredResultCannotAuthorizeClosure(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	reportedFailure := errors.New("synthetic finalization failure")
	for _, result := range []error{nil, reportedFailure} {
		done := make(chan error, 1)
		done <- result
		err, inBudget := awaitRuntimeFinalization(ctx, done)
		if inBudget || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expired finalization was accepted: inBudget=%t err=%v result=%v", inBudget, err, result)
		}
	}
}

// Represents the scheduling window between the clock crossing the deadline
// and the context timer closing Done. The result branch is the only ready one.
type runtimeFinalizationDeadlineSignalPending struct {
	context.Context
	deadline time.Time
}

func (c runtimeFinalizationDeadlineSignalPending) Deadline() (time.Time, bool) {
	return c.deadline, true
}

func TestRuntimeFinalizationRejectsCompletionBeforeDeadlineSignal(t *testing.T) {
	ctx := runtimeFinalizationDeadlineSignalPending{Context: context.Background(), deadline: time.Now().Add(-time.Second)}
	done := make(chan error, 1)
	done <- nil
	err, inBudget := awaitRuntimeFinalization(ctx, done)
	if inBudget || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timer signaling lag allowed post-deadline closure: inBudget=%t err=%v", inBudget, err)
	}
}

func TestRuntimeFinalizationPreservesTimelyResult(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	failure := errors.New("synthetic finalization failure")
	for _, result := range []error{nil, failure} {
		done := make(chan error, 1)
		done <- result
		err, inBudget := awaitRuntimeFinalization(ctx, done)
		if !inBudget || err != result {
			t.Fatalf("timely finalization result changed: inBudget=%t err=%v result=%v", inBudget, err, result)
		}
	}
}
