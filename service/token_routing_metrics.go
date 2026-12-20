package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/lifecycle"
)

const tokenRoutingMetricBucket = int64(30 * time.Minute / time.Second)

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
	// The number of keys is bounded by channels, models and groups per bucket.
	// No separate cap is needed for this in-process aggregate.
	rows map[tokenRoutingMetricKey]tokenRoutingMetricAggregate
}{rows: make(map[tokenRoutingMetricKey]tokenRoutingMetricAggregate)}

func recordTokenRoutingObservation(channelID int, modelName, group string, success bool, latency time.Duration) {
	if channelID <= 0 || modelName == "" || group == "" || group == "auto" {
		return
	}
	now := time.Now().Unix()
	key := tokenRoutingMetricKey{channelID: channelID, model: modelName, group: group, bucket: now - now%tokenRoutingMetricBucket}
	tokenRoutingMetricAggregates.Lock()
	row := tokenRoutingMetricAggregates.rows[key]
	row.requestCount++
	if success {
		row.successCount++
		row.totalLatencyMs += max(0, latency.Milliseconds())
	}
	tokenRoutingMetricAggregates.rows[key] = row
	tokenRoutingMetricAggregates.Unlock()
}

// FlushTokenRoutingMetrics swaps the current observations before writing so
// request handlers never wait on database I/O. Failed rows are merged back.
func FlushTokenRoutingMetrics(ctx context.Context) error {
	tokenRoutingMetricAggregates.Lock()
	pending := tokenRoutingMetricAggregates.rows
	tokenRoutingMetricAggregates.rows = make(map[tokenRoutingMetricKey]tokenRoutingMetricAggregate)
	tokenRoutingMetricAggregates.Unlock()
	if len(pending) == 0 {
		return nil
	}

	var failed map[tokenRoutingMetricKey]tokenRoutingMetricAggregate
	var flushErr error
	for key, row := range pending {
		var err error
		if model.DB == nil {
			err = errors.New("token routing metrics database is unavailable")
		} else {
			err = model.RecordTokenRoutingMetric(ctx, key.channelID, key.model, key.group, key.bucket, row.requestCount, row.successCount, row.totalLatencyMs)
		}
		if err == nil {
			continue
		}
		if failed == nil {
			failed = make(map[tokenRoutingMetricKey]tokenRoutingMetricAggregate)
		}
		failed[key] = row
		if flushErr == nil {
			flushErr = err
		}
	}
	if len(failed) > 0 {
		tokenRoutingMetricAggregates.Lock()
		for key, row := range failed {
			current := tokenRoutingMetricAggregates.rows[key]
			current.requestCount += row.requestCount
			current.successCount += row.successCount
			current.totalLatencyMs += row.totalLatencyMs
			tokenRoutingMetricAggregates.rows[key] = current
		}
		tokenRoutingMetricAggregates.Unlock()
		common.SysError("token routing metrics flush failed: " + common.MaskSensitiveLogInfo(flushErr.Error()))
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
