package model

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
)

var speedBillingCounters struct {
	enqueued, applied, duplicates, fallback, failures, lost, deadLetters       atomic.Int64
	holdFailOpen, lastHoldError, pending, queueLength, lastCommit, commitNanos atomic.Int64
	batchCount, eventCount, releaseErrors, subscriptionPeriodSkips             atomic.Int64
}

type SpeedBillingMetrics struct {
	Enabled                 bool  `json:"enabled"`
	ConsumerRunning         bool  `json:"consumer_running"`
	Enqueued                int64 `json:"enqueued"`
	Applied                 int64 `json:"applied"`
	Duplicates              int64 `json:"duplicates"`
	DirectFallbacks         int64 `json:"direct_fallbacks"`
	Failures                int64 `json:"failures"`
	Lost                    int64 `json:"lost"`
	DeadLetters             int64 `json:"dead_letters"`
	HoldFailOpen            int64 `json:"hold_fail_open"`
	HoldReleaseErrors       int64 `json:"hold_release_errors"`
	Pending                 int64 `json:"pending"`
	StreamLength            int64 `json:"stream_length"`
	LastCommitUnix          int64 `json:"last_commit_unix"`
	CommittedBatches        int64 `json:"committed_batches"`
	CommittedEvents         int64 `json:"committed_events"`
	CommitDurationNS        int64 `json:"commit_duration_ns"`
	SubscriptionPeriodSkips int64 `json:"subscription_period_skips"`
}

func SpeedBillingStatus() SpeedBillingMetrics {
	r := activeSpeedBilling.Load()
	return SpeedBillingMetrics{Enabled: common.SpeedBillingEnabled(), ConsumerRunning: r != nil && r.readsStream && !r.stopping.Load(),
		Enqueued: speedBillingCounters.enqueued.Load(), Applied: speedBillingCounters.applied.Load(), Duplicates: speedBillingCounters.duplicates.Load(),
		DirectFallbacks: speedBillingCounters.fallback.Load(), Failures: speedBillingCounters.failures.Load(), Lost: speedBillingCounters.lost.Load(),
		DeadLetters: speedBillingCounters.deadLetters.Load(), HoldFailOpen: speedBillingCounters.holdFailOpen.Load(),
		HoldReleaseErrors: speedBillingCounters.releaseErrors.Load(), Pending: speedBillingCounters.pending.Load(),
		StreamLength: speedBillingCounters.queueLength.Load(), LastCommitUnix: speedBillingCounters.lastCommit.Load(),
		CommittedBatches: speedBillingCounters.batchCount.Load(), CommittedEvents: speedBillingCounters.eventCount.Load(),
		CommitDurationNS: speedBillingCounters.commitNanos.Load(), SubscriptionPeriodSkips: speedBillingCounters.subscriptionPeriodSkips.Load()}
}

// RecordSpeedBillingLoss is explicit about the selected availability tradeoff:
// the request completed but neither queueing nor direct persistence succeeded.
func RecordSpeedBillingLoss(event SpeedBillingEvent, err error) {
	speedBillingCounters.lost.Add(1)
	common.SysError(fmt.Sprintf("speed billing event lost: request_id=%s event_id=%s user_id=%d quota=%d at=%d error=%s",
		event.RequestID, event.EventID, event.UserID, event.Quota, time.Now().Unix(), common.MaskSensitiveLogInfo(err.Error())))
}
