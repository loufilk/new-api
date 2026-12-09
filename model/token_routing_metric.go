package model

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TokenRoutingMetric contains aggregate route health only: no user, key,
// prompt, response, URL or upstream credential. It is not an accounting fact.
type TokenRoutingMetric struct {
	ID             int    `gorm:"primaryKey"`
	ChannelID      int    `gorm:"uniqueIndex:idx_token_route_bucket,priority:1"`
	ModelName      string `gorm:"size:128;uniqueIndex:idx_token_route_bucket,priority:2"`
	Group          string `gorm:"size:64;uniqueIndex:idx_token_route_bucket,priority:3"`
	BucketTs       int64  `gorm:"uniqueIndex:idx_token_route_bucket,priority:4;index"`
	RequestCount   int64
	SuccessCount   int64
	TotalLatencyMs int64
}

type routeMetricKey struct {
	db           *gorm.DB
	channel      int
	model, group string
	bucket       int64
}

type routeMetricSample struct {
	ctx              context.Context
	success, latency int64
}

type routeMetricBatch struct {
	samples map[*routeMetricSample]struct{}
	done    chan struct{}
	cancel  context.CancelFunc
	err     error
}

// Presence means one writer owns the bucket; a nil value means nobody is
// waiting behind it. Unrelated databases, routes and time buckets stay independent.
var routeMetricWrites = struct {
	sync.Mutex
	pending map[routeMetricKey]*routeMetricBatch
}{pending: make(map[routeMetricKey]*routeMetricBatch)}

func RecordTokenRoutingMetric(ctx context.Context, channelID int, modelName, group string, success bool, latency time.Duration) error {
	if channelID <= 0 || modelName == "" || group == "" || group == "auto" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now().Unix()
	key := routeMetricKey{DB, channelID, modelName, group, now - now%1800}
	var successes, ms int64
	if success {
		successes = 1
		ms = max(0, latency.Milliseconds())
	}
	routeMetricWrites.Lock()
	batch, writing := routeMetricWrites.pending[key]
	if !writing {
		routeMetricWrites.pending[key] = nil
		routeMetricWrites.Unlock()
		err := key.write(ctx, 1, successes, ms)
		routeMetricWrites.Lock()
		if routeMetricWrites.pending[key] == nil {
			delete(routeMetricWrites.pending, key)
		} else {
			go key.drain()
		}
		routeMetricWrites.Unlock()
		return err
	}
	if batch == nil {
		batch = &routeMetricBatch{samples: make(map[*routeMetricSample]struct{}), done: make(chan struct{})}
		routeMetricWrites.pending[key] = batch
	}
	sample := &routeMetricSample{ctx, successes, ms}
	batch.samples[sample] = struct{}{}
	routeMetricWrites.Unlock()
	select {
	case <-batch.done:
		if err := ctx.Err(); err != nil {
			return err
		}
		return batch.err
	case <-ctx.Done():
		routeMetricWrites.Lock()
		delete(batch.samples, sample)
		if len(batch.samples) == 0 && batch.cancel != nil {
			batch.cancel()
		}
		routeMetricWrites.Unlock()
		return ctx.Err()
	}
}

// A contended bucket drains overlapping observations together. Each caller
// waits for its own write result. Cancellation before dispatch excludes that
// sample; once dispatched the shared SQL is cancelled when its last caller leaves.
func (key routeMetricKey) drain() {
	for {
		routeMetricWrites.Lock()
		batch := routeMetricWrites.pending[key]
		if batch == nil {
			delete(routeMetricWrites.pending, key)
			routeMetricWrites.Unlock()
			return
		}
		routeMetricWrites.pending[key] = nil
		var ctx context.Context
		var count, successes, ms int64
		for sample := range batch.samples {
			if sample.ctx.Err() != nil {
				continue
			}
			if ctx == nil {
				ctx, batch.cancel = context.WithCancel(context.WithoutCancel(sample.ctx))
			}
			count++
			successes += sample.success
			ms += sample.latency
		}
		routeMetricWrites.Unlock()
		if count > 0 {
			batch.err = key.write(ctx, count, successes, ms)
			batch.cancel()
		}
		close(batch.done)
	}
}

func (key routeMetricKey) write(ctx context.Context, count, successes, ms int64) error {
	row := TokenRoutingMetric{ChannelID: key.channel, ModelName: key.model, Group: key.group, BucketTs: key.bucket, RequestCount: count, SuccessCount: successes, TotalLatencyMs: ms}
	return key.db.WithContext(ctx).Session(&gorm.Session{SkipDefaultTransaction: true}).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "channel_id"}, {Name: "model_name"}, {Name: "group"}, {Name: "bucket_ts"}},
		DoUpdates: clause.Assignments(map[string]any{
			"request_count":    gorm.Expr("token_routing_metrics.request_count + ?", count),
			"success_count":    gorm.Expr("token_routing_metrics.success_count + ?", successes),
			"total_latency_ms": gorm.Expr("token_routing_metrics.total_latency_ms + ?", ms),
		}),
	}).Create(&row).Error
}

func GetTokenRoutingMetrics(ctx context.Context, modelName string, groups []string) ([]TokenRoutingMetric, error) {
	if len(groups) == 0 {
		return nil, nil
	}
	var rows []TokenRoutingMetric
	err := DB.WithContext(ctx).Model(&TokenRoutingMetric{}).
		Select("channel_id, "+commonGroupCol+", SUM(request_count) AS request_count, SUM(success_count) AS success_count, SUM(total_latency_ms) AS total_latency_ms").
		Where("model_name = ? AND bucket_ts >= ?", modelName, time.Now().Add(-24*time.Hour).Unix()).
		Where(commonGroupCol+" IN ?", groups).Group("channel_id, " + commonGroupCol).Find(&rows).Error
	return rows, err
}

// RoutingCandidate is an internal channel/group pair, never a public response.
type RoutingCandidate struct {
	Channel *Channel
	Group   string
}

// GetTokenRoutingCandidates reads current enabled abilities from the primary
// database. Exact model bindings take precedence over normalized names, just
// like the legacy selector. Every request filter is applied before ranking.
func GetTokenRoutingCandidates(ctx context.Context, groups []string, modelName string, filters []dto.ChannelFilter) ([]RoutingCandidate, error) {
	if len(groups) == 0 {
		return nil, nil
	}
	names := []string{modelName}
	if normalized := ratio_setting.RoutingMatchModelName(modelName); normalized != "" && normalized != modelName {
		names = append(names, normalized)
	}
	var abilities []Ability
	if err := DB.WithContext(ctx).Where(commonGroupCol+" IN ? AND model IN ? AND enabled = ?", groups, names, true).Find(&abilities).Error; err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(abilities))
	for _, a := range abilities {
		ids = append(ids, a.ChannelId)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var channels []*Channel
	if err := DB.WithContext(ctx).Where("id IN ? AND status = ?", ids, common.ChannelStatusEnabled).Find(&channels).Error; err != nil {
		return nil, err
	}
	byID := make(map[int]*Channel, len(channels))
	for _, ch := range channels {
		// This is a fresh DB snapshot, so a fully drained multi-key pool is
		// ineligible before ranking; an authorized healthy pool may still serve.
		if ch.ChannelInfo.IsMultiKey {
			usable := false
			for i, key := range ch.GetKeys() {
				status, set := ch.ChannelInfo.MultiKeyStatusList[i]
				if strings.TrimSpace(key) != "" && (!set || status == common.ChannelStatusEnabled) {
					usable = true
					break
				}
			}
			if !usable {
				continue
			}
		}
		if ok, _ := ChannelSatisfiesFilters(ch, modelName, filters); ok {
			byID[ch.Id] = ch
		}
	}
	exact := map[string]bool{}
	for _, a := range abilities {
		if a.Model == modelName && byID[a.ChannelId] != nil {
			exact[a.Group] = true
		}
	}
	seen := map[string]map[int]bool{}
	candidates := make([]RoutingCandidate, 0, len(abilities))
	for _, a := range abilities {
		ch := byID[a.ChannelId]
		if ch == nil || (exact[a.Group] && a.Model != modelName) {
			continue
		}
		if seen[a.Group] == nil {
			seen[a.Group] = map[int]bool{}
		}
		if seen[a.Group][ch.Id] {
			continue
		}
		seen[a.Group][ch.Id] = true
		candidates = append(candidates, RoutingCandidate{Channel: ch, Group: a.Group})
	}
	return candidates, nil
}

func DeleteTokenRoutingMetricsBefore(cutoffTs int64) error {
	return DB.Where("bucket_ts < ?", cutoffTs).Delete(&TokenRoutingMetric{}).Error
}
