package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
)

// Lifecycle-aware application entry points. The existing scheduler, claiming
// transactions, task creation and handler implementations remain unchanged.
// Legacy StartSystemTaskRunner remains available for embedded callers.

// RunSystemTaskRunner stops claiming on schedule cancellation, then joins all
// already-claimed handlers. Their lease heartbeat lives until each handler
// finishes, or work is cancelled by the forced-shutdown deadline.
func RunSystemTaskRunner(schedule, work context.Context) {
	if !common.IsMasterNode {
		return
	}
	runnerID := fmt.Sprintf("%s-%s", common.NodeName, common.GetRandomString(8))
	var active sync.WaitGroup
	defer active.Wait()
	ticker := time.NewTicker(systemTaskRunnerIdleInterval)
	defer ticker.Stop()
	var lastScheduler, lastCleanup time.Time
	runPass := func() {
		if schedule.Err() != nil {
			return
		}
		now := time.Now()
		if now.Sub(lastCleanup) >= systemTaskStaleLockInterval {
			lastCleanup = now
			if err := model.ExpireStaleSystemTaskLocks(common.GetTimestamp()); err != nil {
				logger.LogWarn(work, fmt.Sprintf("system task stale lock cleanup failed: %v", err))
			}
		}
		if schedule.Err() != nil {
			return
		}
		if now.Sub(lastScheduler) >= systemTaskSchedulerInterval {
			lastScheduler = now
			runSystemTaskScheduler()
		}
		runSystemTaskClaimPassContext(schedule, runnerID, func(task *model.SystemTask, handler SystemTaskHandler) {
			active.Add(1)
			go func() {
				defer active.Done()
				defer func() {
					if recover() != nil {
						failSystemTask(task, runnerID, errors.New("system task handler panicked"))
					}
				}()
				runWithLeaseHeartbeatContext(work, task, runnerID, func(ctx context.Context) { handler.Run(ctx, task, runnerID) })
			}()
		})
		// Sync tasks have no claim handler. Complete acknowledged revisions even
		// when there are no ordinary tasks for this worker to dispatch.
		if schedule.Err() == nil {
			ctx, cancel := context.WithTimeout(schedule, systemTaskRunnerIdleInterval)
			defer cancel()
			finishAppliedSyncTasksContext(ctx)
		}
	}
	runPass()
	for {
		select {
		case <-schedule.Done():
			return
		case <-ticker.C:
		case <-systemTaskWakeup:
		}
		runPass()
	}
}

func runSystemTaskClaimPassContext(ctx context.Context, runnerID string, dispatch func(*model.SystemTask, SystemTaskHandler)) {
	if ctx.Err() != nil {
		return
	}
	handlers := registeredSystemTaskHandlers()
	taskTypes := make([]string, 0, len(handlers))
	for _, handler := range handlers {
		taskTypes = append(taskTypes, handler.Type())
	}
	pendingTasks, err := model.FindEarliestPendingSystemTasksContext(ctx, taskTypes)
	if err != nil {
		if ctx.Err() == nil {
			logger.LogWarn(context.Background(), fmt.Sprintf("system task runner query failed: %v", err))
		}
		return
	}
	for _, handler := range handlers {
		if ctx.Err() != nil {
			return
		}
		task := pendingTasks[handler.Type()]
		if task == nil {
			continue
		}
		claimedTask, claimed, err := model.ClaimSystemTask(task.ID, handler.Type(), runnerID, systemTaskLockUntil())
		if err != nil {
			logger.LogWarn(context.Background(), fmt.Sprintf("system task claim failed: %v", err))
			continue
		}
		if !claimed {
			continue
		}
		dispatch(claimedTask, handler)
	}
}

func runWithLeaseHeartbeatContext(parent context.Context, task *model.SystemTask, runnerID string, fn func(ctx context.Context)) {
	interval := systemTaskLockTTL / 3
	if interval <= 0 {
		interval = systemTaskLockTTL
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	runManagedTaskLeaseHeartbeat(parent, ticker.C, func(ctx context.Context) error {
		return model.RenewSystemTaskLockContext(ctx, task.TaskID, runnerID, systemTaskLockUntil())
	}, fn)
}

// The handler owns its original work lifetime, including its terminal write.
// Stop heartbeats only after that function returns or the work context is
// cancelled. Cancellation is not a join or confirmed lease release.
func runManagedTaskLeaseHeartbeat(parent context.Context, ticks <-chan time.Time, renew func(context.Context) error, run func(context.Context)) {
	ctx, cancel := context.WithCancel(parent)
	heartbeatDone := make(chan struct{})
	defer func() {
		cancel() // Interrupt an in-flight renewal before joining it.
		<-heartbeatDone
	}()

	go func() {
		defer close(heartbeatDone)
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-ticks:
				if !ok || ctx.Err() != nil {
					return
				}
				if err := renew(ctx); err != nil {
					// No retry, release or readback based on an uncertain ACK.
					cancel()
					return
				}
			}
		}
	}()

	run(ctx)
}
