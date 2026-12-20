package service

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
)

const (
	tokenRoutingMetricBucket = int64(30 * time.Minute / time.Second)
	// tokenRoutingMetricMaxKeys bounds the in-memory aggregate map so wildcard or
	// prefix model names and database outages cannot grow memory without limit.
	// Each map entry costs ~200 bytes (48B key struct + ~64B model/group strings +
	// 24B counters + map bucket overhead), so 16384 keys stay around ~3.2 MiB.
	tokenRoutingMetricMaxKeys = 16384
	// Failed rows older than 2 buckets (1 hour) are dropped on merge-back so
	// persistently failing rows are not retried forever.
	tokenRoutingMetricMaxRetryAge = 2 * tokenRoutingMetricBucket
	// Keep a full database outage to at most 3 extra single-row statements per flush.
	tokenRoutingMetricMaxConsecutiveRowErrorsOutage = 3
	// Bound a flush in which an outage begins mid-flush while still stepping
	// over a short run of refused rows.
	tokenRoutingMetricMaxConsecutiveRowErrorsAfterSuccess = 16
)

var (
	tokenRoutingMetricKeyCap       = tokenRoutingMetricMaxKeys
	recordTokenRoutingMetricsBatch = model.RecordTokenRoutingMetrics
	recordTokenRoutingMetricRow    = model.RecordTokenRoutingMetric
)

type tokenRoutingMetricKey struct {
	channelID int
	model     string
	group     string
	bucket    int64
}

type tokenRoutingMetricAggregate struct {
	requestCount   int64
	successCount   int64
	totalLatencyMs int64
}

var tokenRoutingMetricAggregates = struct {
	sync.Mutex
	rows    map[tokenRoutingMetricKey]tokenRoutingMetricAggregate
	dropped int64
}{rows: make(map[tokenRoutingMetricKey]tokenRoutingMetricAggregate)}

func recordTokenRoutingObservation(channelID int, modelName, group string, success bool, latency time.Duration) {
	if channelID <= 0 || modelName == "" || group == "" || group == "auto" {
		return
	}
	if len(modelName) > model.TokenRoutingMetricMaxModelNameLen && utf8.RuneCountInString(modelName) > model.TokenRoutingMetricMaxModelNameLen {
		return
	}
	if len(group) > model.TokenRoutingMetricMaxGroupLen && utf8.RuneCountInString(group) > model.TokenRoutingMetricMaxGroupLen {
		return
	}
	if strings.IndexByte(modelName, 0) >= 0 || !utf8.ValidString(modelName) {
		return
	}
	if strings.IndexByte(group, 0) >= 0 || !utf8.ValidString(group) {
		return
	}
	now := time.Now().Unix()
	key := tokenRoutingMetricKey{channelID: channelID, model: modelName, group: group, bucket: now - now%tokenRoutingMetricBucket}
	tokenRoutingMetricAggregates.Lock()
	row, exists := tokenRoutingMetricAggregates.rows[key]
	if !exists && len(tokenRoutingMetricAggregates.rows) >= tokenRoutingMetricKeyCap {
		tokenRoutingMetricAggregates.dropped++
		tokenRoutingMetricAggregates.Unlock()
		return
	}
	row.requestCount++
	if success {
		row.successCount++
		row.totalLatencyMs += max(0, latency.Milliseconds())
	}
	tokenRoutingMetricAggregates.rows[key] = row
	tokenRoutingMetricAggregates.Unlock()
}

// FlushTokenRoutingMetrics swaps the current observations before writing so
// request handlers never wait on database I/O. Rows are sorted into canonical
// key order before chunking. Failed chunks fall back to single-row writes
// (stopping after 3 consecutive failures while nothing has succeeded, 16
// consecutive failures otherwise, or on a done context). An individually failed
// row is dropped as refused only when a later statement in the same flush
// succeeds; rows with no later success and untried rows are merged back up to
// the key cap and age limit. Returns an error only if rows remain pending.
func FlushTokenRoutingMetrics(ctx context.Context) error {
	tokenRoutingMetricAggregates.Lock()
	pending := tokenRoutingMetricAggregates.rows
	tokenRoutingMetricAggregates.rows = make(map[tokenRoutingMetricKey]tokenRoutingMetricAggregate)
	droppedForCap := tokenRoutingMetricAggregates.dropped
	tokenRoutingMetricAggregates.dropped = 0
	capLimit := tokenRoutingMetricKeyCap
	tokenRoutingMetricAggregates.Unlock()

	if len(pending) == 0 {
		if droppedForCap > 0 {
			common.SysError(common.LogText("token routing metrics dropped %d observations: %d over the limit of %d keys, %d from buckets older than one hour, %d refused by the database", droppedForCap, droppedForCap, capLimit, 0, 0))
		}
		return nil
	}

	batch := make([]model.TokenRoutingMetric, 0, len(pending))
	for key, row := range pending {
		batch = append(batch, model.TokenRoutingMetric{
			ChannelID:      key.channelID,
			ModelName:      key.model,
			Group:          key.group,
			BucketTs:       key.bucket,
			RequestCount:   row.requestCount,
			SuccessCount:   row.successCount,
			TotalLatencyMs: row.totalLatencyMs,
		})
	}
	slices.SortFunc(batch, func(a, b model.TokenRoutingMetric) int {
		if c := cmp.Compare(a.BucketTs, b.BucketTs); c != 0 {
			return c
		}
		if c := cmp.Compare(a.ChannelID, b.ChannelID); c != 0 {
			return c
		}
		if c := strings.Compare(a.ModelName, b.ModelName); c != 0 {
			return c
		}
		return strings.Compare(a.Group, b.Group)
	})

	var pendingRefused []model.TokenRoutingMetric
	var untried []model.TokenRoutingMetric
	var flushErr error
	var droppedForRefused int64
	anySucceeded := false
	singleWritten := 0

	if model.DB == nil {
		flushErr = errors.New("token routing metrics database is unavailable")
		untried = batch
	} else {
		aborted := false
		for start := 0; start < len(batch); start += model.TokenRoutingMetricBatchSize {
			end := min(start+model.TokenRoutingMetricBatchSize, len(batch))
			chunk := batch[start:end]
			if aborted || ctx.Err() != nil {
				untried = append(untried, chunk...)
				if flushErr == nil {
					flushErr = ctx.Err()
				}
				continue
			}
			err := recordTokenRoutingMetricsBatch(ctx, chunk)
			if err == nil {
				anySucceeded = true
				for _, row := range pendingRefused {
					droppedForRefused += row.RequestCount
				}
				pendingRefused = pendingRefused[:0]
				continue
			}
			if flushErr == nil {
				flushErr = err
			}
			if ctx.Err() != nil {
				aborted = true
				untried = append(untried, chunk...)
				continue
			}
			consecutiveErrors := 0
			for i, row := range chunk {
				if ctx.Err() != nil {
					aborted = true
					untried = append(untried, chunk[i:]...)
					break
				}
				rowErr := recordTokenRoutingMetricRow(ctx, row.ChannelID, row.ModelName, row.Group, row.BucketTs, row.RequestCount, row.SuccessCount, row.TotalLatencyMs)
				if rowErr == nil {
					anySucceeded = true
					singleWritten++
					consecutiveErrors = 0
					for _, failedRow := range pendingRefused {
						droppedForRefused += failedRow.RequestCount
					}
					pendingRefused = pendingRefused[:0]
					continue
				}
				pendingRefused = append(pendingRefused, row)
				consecutiveErrors++
				stopLimit := tokenRoutingMetricMaxConsecutiveRowErrorsOutage
				if anySucceeded {
					stopLimit = tokenRoutingMetricMaxConsecutiveRowErrorsAfterSuccess
				}
				if consecutiveErrors >= stopLimit {
					aborted = true
					untried = append(untried, chunk[i+1:]...)
					break
				}
			}
		}
	}

	var droppedForAge int64
	toMerge := append(pendingRefused, untried...)
	mergedBack := 0
	if len(toMerge) > 0 {
		now := time.Now().Unix()
		minBucket := now - now%tokenRoutingMetricBucket - tokenRoutingMetricMaxRetryAge
		tokenRoutingMetricAggregates.Lock()
		for _, row := range toMerge {
			if row.BucketTs < minBucket {
				droppedForAge += row.RequestCount
				continue
			}
			key := tokenRoutingMetricKey{
				channelID: row.ChannelID,
				model:     row.ModelName,
				group:     row.Group,
				bucket:    row.BucketTs,
			}
			current, exists := tokenRoutingMetricAggregates.rows[key]
			if !exists && len(tokenRoutingMetricAggregates.rows) >= tokenRoutingMetricKeyCap {
				droppedForCap += row.RequestCount
				continue
			}
			current.requestCount += row.RequestCount
			current.successCount += row.SuccessCount
			current.totalLatencyMs += row.TotalLatencyMs
			tokenRoutingMetricAggregates.rows[key] = current
			mergedBack++
		}
		tokenRoutingMetricAggregates.Unlock()
	}

	if flushErr != nil {
		common.SysError(common.LogText("token routing metrics flush failed: %s (%d rows written singly)", common.MaskSensitiveLogInfo(flushErr.Error()), singleWritten))
	}
	if totalDropped := droppedForCap + droppedForAge + droppedForRefused; totalDropped > 0 {
		common.SysError(common.LogText("token routing metrics dropped %d observations: %d over the limit of %d keys, %d from buckets older than one hour, %d refused by the database", totalDropped, droppedForCap, capLimit, droppedForAge, droppedForRefused))
	}
	if mergedBack > 0 {
		return flushErr
	}
	return nil
}

// DrainTokenRoutingMetrics flushes observations after request workers have
// joined during graceful shutdown.
func DrainTokenRoutingMetrics(ctx context.Context) error {
	return FlushTokenRoutingMetrics(ctx)
}

func RunTokenRoutingMetricFlush(schedule, work context.Context) {
	lifecycle.Periodic(schedule, work, func() time.Duration { return time.Second }, false, func(ctx context.Context) {
		_ = FlushTokenRoutingMetrics(ctx)
	})
}
