package model

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
)

// StartRuntimeWorkers is called once by the application's composition root.
// A periodic callback is joined before its database can be closed.
func StartRuntimeWorkers(group *lifecycle.Group, frequency int) {
	startRuntimeWorkers(group, frequency, nil, true)
}

// StartProcessRuntimeWorkers retains local caches and buffers in every process,
// while durable shared accounting is admitted only by its explicit owner.
func StartProcessRuntimeWorkers(group *lifecycle.Group, frequency int, sharedAccounting bool) {
	startRuntimeWorkers(group, frequency, nil, sharedAccounting)
}

// StartRuntimeWorkersWithBatchObservation is an isolated-process seam. It
// requires the same serialized, once-only startup as the ordinary wrapper.
func StartRuntimeWorkersWithBatchObservation(group *lifecycle.Group, frequency int, owner *RuntimeBatchObservation) error {
	if group == nil || owner == nil {
		return errors.New("runtime batch observation requires a group and owner")
	}
	if err := owner.start(); err != nil {
		return err
	}
	startRuntimeWorkers(group, frequency, owner, true)
	return nil
}

func startRuntimeWorkers(group *lifecycle.Group, frequency int, owner *RuntimeBatchObservation, sharedAccounting bool) {
	if frequency <= 0 {
		frequency = 60
	}
	interval := time.Duration(frequency) * time.Second
	if sharedAccounting {
		group.Go("ordinary-referral-rewards", func(schedule, work context.Context) {
			lifecycle.Periodic(schedule, work, func() time.Duration { return 10 * time.Second }, true, func(ctx context.Context) {
				bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				if _, err := ProcessReferralRewardOutbox(bounded, 100); err != nil && ctx.Err() == nil {
					common.SysError("ordinary referral reward processing failed; durable events remain retryable")
				}
			})
		})
		group.Go("wallet-bonus-source-maintenance", func(schedule, work context.Context) {
			lifecycle.Periodic(schedule, work, func() time.Duration { return time.Minute }, true, func(ctx context.Context) {
				bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				if _, err := RunBonusSourceMaintenance(bounded, 100); err != nil && ctx.Err() == nil {
					common.SysError("wallet bonus source maintenance failed; balances remain unchanged on failed transactions")
				}
			})
		})
	}
	if common.MemoryCacheEnabled {
		group.Go("channel-cache", func(schedule, _ context.Context) { RunChannelCacheSync(schedule, frequency) })
	}
	group.Go("options", func(schedule, work context.Context) {
		lifecycle.Periodic(schedule, work, func() time.Duration { return interval }, false, loadOptionsFromDatabaseContext)
	})
	group.Go("quota-data", func(schedule, work context.Context) {
		lifecycle.Periodic(schedule, work, func() time.Duration { return time.Duration(common.DataExportInterval) * time.Minute }, true, func(ctx context.Context) {
			if common.DataExportEnabled {
				_ = saveQuotaDataCache(ctx)
			}
		})
	})
	if common.BatchUpdateEnabled {
		group.Go("batch-updater", func(schedule, work context.Context) {
			lifecycle.Periodic(schedule, work, func() time.Duration { return time.Duration(common.BatchUpdateInterval) * time.Second }, false, func(context.Context) {
				if owner == nil {
					batchUpdate()
				} else {
					owner.observeBatch(false)
				}
			})
		})
	}
	group.Go("group-config-subscriber", func(schedule, _ context.Context) { RunGroupConfigSubscriber(schedule) })
}

// FlushRuntimeData follows the join of local producers. Failed/ambiguous
// batches remain visible even after their in-memory maps have been detached.
// A nil result is not a writer-generation or cross-process drain receipt.
func FlushRuntimeData(ctx context.Context) error {
	if ctx == nil {
		return errors.New("runtime data flush requires a context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if common.BatchUpdateEnabled {
		batchUpdate()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	report, ok := runtimeBatchWrites.snapshot(1)
	if !ok || !cleanRuntimeBatchReport(report) {
		return errors.New("runtime batch writes are incomplete or uncertain; reconciliation is required")
	}
	for i := range BatchUpdateTypeCount {
		batchUpdateLocks[i].Lock()
		pending := len(batchUpdateStores[i])
		batchUpdateLocks[i].Unlock()
		if pending != 0 {
			return errors.New("runtime batch writes remain pending after final flush")
		}
	}
	if common.DataExportEnabled {
		return saveQuotaDataCache(ctx)
	}
	return nil
}
