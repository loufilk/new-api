package model

import (
	"context"
	"errors"
	"math"

	"github.com/QuantumNous/new-api/common"
	"sync"

	"gorm.io/gorm"
)

// A detached unit is one intended database update: the two user counters for
// the same user are one update. An entry in the retired wallet slot has no
// allowed update and is kept as an uncertain unit, never applied.
type batchWriteCounts struct {
	detached uint64
	applied  uint64
}

func (c *batchWriteCounts) countDetached(stores []map[int]int) {
	for i, store := range stores {
		if i != BatchUpdateTypeRequestCount {
			c.detached += uint64(len(store))
			continue
		}
		for id := range store {
			if _, exists := stores[BatchUpdateTypeUsedQuota][id]; !exists {
				c.detached++
			}
		}
	}
}

func (c *batchWriteCounts) record(result *gorm.DB) {
	if c != nil && result != nil && result.Error == nil && result.RowsAffected == 1 {
		c.applied++
	}
}

// batchWriterDrainReport is process-local evidence about *observed* batches
// under the caller-supplied generation. It is never a handoff receipt. No
// status combination can attest that all producers joined, the DB fenced a
// role, a pending obligation was resolved, or there were no unobserved writes.
// Counts cover only completed observations (possibly interrupted by a panic).
type batchWriterDrainReport struct {
	Generation, Samples, ActiveBatches uint64
	Detached, Applied, Uncertain       uint64
	Interrupted, CounterOverflow       bool
}

type batchWriterDrainWitness struct {
	mu     sync.Mutex
	report batchWriterDrainReport
}

func newBatchWriterDrainWitness(generation uint64) *batchWriterDrainWitness {
	if generation == 0 {
		return nil
	}
	return &batchWriterDrainWitness{report: batchWriterDrainReport{Generation: generation}}
}

func (w *batchWriterDrainWitness) observe(run func(*batchWriteCounts)) {
	w.mu.Lock()
	w.report.ActiveBatches++
	w.mu.Unlock()

	var counts batchWriteCounts
	returned := false
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		r := &w.report
		r.ActiveBatches--
		// Survives unwinding, but leaves panic propagation unchanged. Even
		// if detaching itself was interrupted, no successful handoff follows.
		r.Interrupted = r.Interrupted || !returned || counts.applied > counts.detached
		r.add(&r.Samples, 1)
		r.add(&r.Detached, counts.detached)
		r.add(&r.Applied, counts.applied)
		if counts.applied <= counts.detached {
			r.add(&r.Uncertain, counts.detached-counts.applied)
		}
	}()
	run(&counts)
	returned = true
}

func (r *batchWriterDrainReport) add(target *uint64, n uint64) {
	if n > math.MaxUint64-*target {
		*target = math.MaxUint64
		r.CounterOverflow = true
		return
	}
	*target += n
}

func (w *batchWriterDrainWitness) snapshot(expectedGeneration uint64) (batchWriterDrainReport, bool) {
	if w == nil || expectedGeneration == 0 {
		return batchWriterDrainReport{}, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.report.Generation != expectedGeneration {
		return batchWriterDrainReport{}, false
	}
	return w.report, true
}

// RuntimeBatchObservation labels only batches run by the optional worker
// wrapper. It cannot cover InitBatchUpdater, direct calls, historical queue
// overflow, unregistered writers or other processes, and is not a DB fence.
type RuntimeBatchObservation struct {
	mu                      sync.Mutex
	witness                 *batchWriterDrainWitness
	generation              uint64
	started, final, invalid bool
}

func NewRuntimeBatchObservation(generation uint64) (*RuntimeBatchObservation, error) {
	if generation == 0 {
		return nil, errors.New("runtime batch observation requires a generation")
	}
	return &RuntimeBatchObservation{witness: newBatchWriterDrainWitness(generation), generation: generation}, nil
}
func (o *RuntimeBatchObservation) start() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.started || o.final || o.invalid {
		o.invalid = true
		return errors.New("runtime batch observation cannot be restarted")
	}
	o.started = true
	return nil
}
func (o *RuntimeBatchObservation) observeBatch(final bool) {
	o.mu.Lock()
	if !o.started || (o.final && !final) {
		o.invalid = true
	}
	o.mu.Unlock()
	batchUpdateWithDrainWitness(o.witness)
}
func cleanRuntimeBatchReport(r batchWriterDrainReport) bool {
	return r.ActiveBatches == 0 && !r.Interrupted && !r.CounterOverflow && r.Uncertain == 0 && r.Detached == r.Applied
}

// FlushRuntimeDataWithBatchObservation follows all joined local producers.
// It uses original SQL attempts once, never retries unknown results. Legacy
// SQL may outlive ctx; outer waiters must leave resources available.
func FlushRuntimeDataWithBatchObservation(ctx context.Context, o *RuntimeBatchObservation) error {
	if ctx == nil || o == nil {
		return errors.New("runtime batch observation is not initialized")
	}
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("runtime batch observation requires a deadline")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	o.mu.Lock()
	if !o.started || o.final || o.invalid {
		o.invalid = true
		o.mu.Unlock()
		return errors.New("runtime batch observation state is invalid")
	}
	o.final = true
	o.mu.Unlock()
	before, ok := o.witness.snapshot(o.generation)
	if !ok || !cleanRuntimeBatchReport(before) {
		return errors.New("runtime batch observation has earlier incomplete work")
	}
	if common.BatchUpdateEnabled {
		o.observeBatch(true)
	} else {
		o.witness.observe(func(*batchWriteCounts) {})
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if common.DataExportEnabled {
		if err := saveQuotaDataCache(ctx); err != nil {
			return err
		}
	}
	return o.finalObservation(ctx)
}
func (o *RuntimeBatchObservation) finalObservation(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	o.mu.Lock()
	invalid := o.invalid || !o.started || !o.final
	o.mu.Unlock()
	r, ok := o.witness.snapshot(o.generation)
	if invalid || !ok || r.Samples == 0 || !cleanRuntimeBatchReport(r) {
		return errors.New("runtime batch observation is uncertain")
	}
	// Sequential queue snapshot only; caller must already have joined producers.
	for i := range BatchUpdateTypeCount {
		batchUpdateLocks[i].Lock()
		pending := len(batchUpdateStores[i])
		batchUpdateLocks[i].Unlock()
		if pending != 0 {
			return errors.New("runtime batch observation has pending entries")
		}
	}
	return nil
}
