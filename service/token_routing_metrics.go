package service

import (
	"context"
	"errors"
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
	tokenRoutingMetricMaxRetryAge             = 2 * tokenRoutingMetricBucket
	tokenRoutingMetricMaxConsecutiveRowErrors = 3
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
// request handlers never wait on database I/O. Failed chunks fall back to
// single-row writes (stopping after 3 consecutive failures or a done context)
// and remaining failed rows are merged back up to the key cap and age limit.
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
			common.SysError(common.LogText("token routing metrics dropped %d observations: %d over the limit of %d keys, %d from buckets older than one hour", droppedForCap, droppedForCap, capLimit, 0))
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

	var failed []model.TokenRoutingMetric
	var flushErr error
	if model.DB == nil {
		flushErr = errors.New("token routing metrics database is unavailable")
		failed = batch
	} else {
		aborted := false
		for start := 0; start < len(batch); start += model.TokenRoutingMetricBatchSize {
			end := min(start+model.TokenRoutingMetricBatchSize, len(batch))
			chunk := batch[start:end]
			if aborted || ctx.Err() != nil {
				failed = append(failed, chunk...)
				if flushErr == nil {
					flushErr = ctx.Err()
				}
				continue
			}
			err := recordTokenRoutingMetricsBatch(ctx, chunk)
			if err == nil {
				continue
			}
			if flushErr == nil {
				flushErr = err
			}
			if ctx.Err() != nil {
				aborted = true
				failed = append(failed, chunk...)
				continue
			}
			consecutiveErrors := 0
			for i, row := range chunk {
				if ctx.Err() != nil {
					aborted = true
					failed = append(failed, chunk[i:]...)
					break
				}
				rowErr := recordTokenRoutingMetricRow(ctx, row.ChannelID, row.ModelName, row.Group, row.BucketTs, row.RequestCount, row.SuccessCount, row.TotalLatencyMs)
				if rowErr == nil {
					consecutiveErrors = 0
					continue
				}
				failed = append(failed, row)
				consecutiveErrors++
				if consecutiveErrors >= tokenRoutingMetricMaxConsecutiveRowErrors {
					aborted = true
					failed = append(failed, chunk[i+1:]...)
					break
				}
			}
		}
	}

	var droppedForAge int64
	if len(failed) > 0 {
		now := time.Now().Unix()
		minBucket := now - now%tokenRoutingMetricBucket - tokenRoutingMetricMaxRetryAge
		tokenRoutingMetricAggregates.Lock()
		for _, row := range failed {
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
		}
		tokenRoutingMetricAggregates.Unlock()
		common.SysError("token routing metrics flush failed: " + common.MaskSensitiveLogInfo(flushErr.Error()))
	}
	if totalDropped := droppedForCap + droppedForAge; totalDropped > 0 {
		common.SysError(common.LogText("token routing metrics dropped %d observations: %d over the limit of %d keys, %d from buckets older than one hour", totalDropped, droppedForCap, capLimit, droppedForAge))
	}
	return flushErr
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
