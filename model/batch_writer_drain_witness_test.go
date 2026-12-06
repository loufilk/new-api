package model

import (
	"errors"
	"maps"
	"math"
	"testing"

	"gorm.io/gorm"
)

func TestBatchWriterDrainWitnessCountsOriginalAttempts(t *testing.T) {
	const generation = 81
	w := newBatchWriterDrainWitness(generation)
	stores := make([]map[int]int, BatchUpdateTypeCount)
	stores[BatchUpdateTypeUserQuota] = map[int]int{1: 3} // retired, no SQL
	stores[BatchUpdateTypeTokenQuota] = map[int]int{1: 3, 2: 5, 3: 7, 4: 9}
	stores[BatchUpdateTypeChannelUsedQuota] = map[int]int{1: 5, 2: 9}
	stores[BatchUpdateTypeUsedQuota] = map[int]int{1: 7, 2: 11}
	stores[BatchUpdateTypeRequestCount] = map[int]int{1: 2, 3: 3}
	ack := &gorm.DB{RowsAffected: 1}
	unknown := &gorm.DB{RowsAffected: 1, Error: errors.New("synthetic unknown write")}
	tokens, channels, users := map[int]int{}, map[int]int{}, map[int]int{}
	w.observe(func(counts *batchWriteCounts) {
		applyDetachedBatch(stores, batchWriteAttempts{
			token: func(id, quota int) *gorm.DB {
				tokens[id]++
				switch id {
				case 1:
					return ack
				case 2:
					return unknown
				case 3:
					return &gorm.DB{}
				default:
					return &gorm.DB{RowsAffected: 2}
				}
			},
			channel: func(id, quota int) *gorm.DB {
				channels[id]++
				if id == 1 {
					return ack
				}
				return nil
			},
			user: func(id, quota, count int) *gorm.DB {
				users[id]++
				if quota != stores[BatchUpdateTypeUsedQuota][id] || count != stores[BatchUpdateTypeRequestCount][id] {
					t.Fatalf("user %d did not get the original combined deltas", id)
				}
				if id == 2 {
					return unknown
				}
				return ack
			},
		}, counts)
	})
	// An empty final flush cannot erase uncertainty in an earlier observed batch.
	w.observe(func(*batchWriteCounts) {})
	got, ok := w.snapshot(generation)
	want := batchWriterDrainReport{Generation: generation, Samples: 2, Detached: 10, Applied: 4, Uncertain: 6}
	if !ok || got != want {
		t.Fatalf("witness = %+v, %t; want %+v", got, ok, want)
	}
	if !maps.Equal(tokens, map[int]int{1: 1, 2: 1, 3: 1, 4: 1}) ||
		!maps.Equal(channels, map[int]int{1: 1, 2: 1}) || !maps.Equal(users, map[int]int{1: 1, 2: 1, 3: 1}) {
		t.Fatal("the witness must not change, retry, or requeue the original attempts")
	}
	if _, ok := w.snapshot(generation + 1); ok || newBatchWriterDrainWitness(0) != nil {
		t.Fatal("an observation cannot be bound to a missing or different generation")
	}
}

func TestBatchWriterDrainWitnessDoesNotHideInterruptedWork(t *testing.T) {
	w := newBatchWriterDrainWitness(42)
	stopped := errors.New("synthetic interrupted attempt")
	func() {
		defer func() {
			if recover() != stopped {
				t.Error("witness must preserve the original interruption")
			}
		}()
		w.observe(func(counts *batchWriteCounts) {
			if got, _ := w.snapshot(42); got.ActiveBatches != 1 || got.Samples != 0 {
				t.Errorf("in-flight observation = %+v", got)
			}
			counts.detached = 2
			counts.record(&gorm.DB{RowsAffected: 1})
			panic(stopped)
		})
	}()
	got, _ := w.snapshot(42)
	if got.ActiveBatches != 0 || got.Samples != 1 || got.Detached != 2 || got.Applied != 1 || got.Uncertain != 1 || !got.Interrupted {
		t.Fatalf("interrupted observation = %+v", got)
	}
}

func TestBatchWriterDrainWitnessCountersCannotWrap(t *testing.T) {
	w := newBatchWriterDrainWitness(42)
	w.report.Detached = math.MaxUint64
	w.report.Uncertain = math.MaxUint64
	w.observe(func(counts *batchWriteCounts) { counts.detached = 1 })
	got, _ := w.snapshot(42)
	if !got.CounterOverflow || got.Detached != math.MaxUint64 || got.Uncertain != math.MaxUint64 {
		t.Fatalf("overflow observation = %+v", got)
	}
}
