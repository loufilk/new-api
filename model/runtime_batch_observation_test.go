package model

import (
	"context"
	"testing"
	"time"
)

func TestRuntimeBatchObservationIdentityAndRepeatedStart(t *testing.T) {
	if _, err := NewRuntimeBatchObservation(0); err == nil {
		t.Fatal("zero generation")
	}
	o, err := NewRuntimeBatchObservation(7)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := o.witness.snapshot(8); ok {
		t.Fatal("wrong generation")
	}
	if o.start() != nil || o.start() == nil {
		t.Fatal("repeated start")
	}
	if !o.invalid {
		t.Fatal("lost invalid state")
	}
}
func TestRuntimeBatchObservationEarlierUncertaintySurvivesEmptyFinal(t *testing.T) {
	o, _ := NewRuntimeBatchObservation(7)
	_ = o.start()
	o.final = true
	o.witness.observe(func(c *batchWriteCounts) { c.detached = 1 })
	o.witness.observe(func(*batchWriteCounts) {})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if o.finalObservation(ctx) == nil {
		t.Fatal("empty observation cleared uncertainty")
	}
}
func TestRuntimeBatchObservationRejectsUnboundedOrCancelledBeforeMutation(t *testing.T) {
	o, _ := NewRuntimeBatchObservation(7)
	_ = o.start()
	if FlushRuntimeDataWithBatchObservation(context.Background(), o) == nil || o.final {
		t.Fatal("unbounded context altered state")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	cancel()
	if FlushRuntimeDataWithBatchObservation(ctx, o) == nil || o.final {
		t.Fatal("cancelled context altered state")
	}
}
func TestRuntimeBatchReportRejectsIncompleteCounters(t *testing.T) {
	for _, r := range []batchWriterDrainReport{{ActiveBatches: 1}, {Interrupted: true}, {CounterOverflow: true}, {Uncertain: 1}, {Detached: 1}} {
		if cleanRuntimeBatchReport(r) {
			t.Fatal("accepted partial report")
		}
	}
	if !cleanRuntimeBatchReport(batchWriterDrainReport{}) {
		t.Fatal("empty completed preflush observation")
	}
}
