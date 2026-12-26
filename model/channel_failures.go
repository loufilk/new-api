package model

import (
	"cmp"
	"context"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
)

type FailureCount struct {
	ErrorKind string `json:"error_kind"`
	Count     int64  `json:"count"`
}

type ChannelFailureSummary struct {
	ChannelID                int            `json:"channel_id"`
	Requests                 int64          `json:"requests"`
	Failures                 int64          `json:"failures"`
	TopErrors                []FailureCount `json:"top_errors"`
	LastFailureAt            *int64         `json:"last_failure_at"`
	UpstreamBalanceExhausted bool           `json:"upstream_balance_exhausted"`
}

// ChannelFailures only reads the indexed half-hour routing buckets. Rows
// predating cause counters still contribute failures under "other".
func ChannelFailures(ctx context.Context, start, end int64) ([]ChannelFailureSummary, error) {
	var ids []int
	db := DB.WithContext(ctx)
	if err := db.Model(&Channel{}).Where("type <> ?", constant.ChannelTypeRetiredCline).Order("id").Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	var rows []TokenRoutingMetric
	const columns = `
  channel_id,
  SUM(request_count) AS request_count,
  SUM(success_count) AS success_count,
  SUM(excluded_failures) AS excluded_failures,
  MAX(last_failure_at) AS last_failure_at,
  MAX(balance_exhausted_at) AS balance_exhausted_at,
  SUM(failure_balance) AS failure_balance,
  SUM(failure_key_quota) AS failure_key_quota,
  SUM(failure_key) AS failure_key,
  SUM(failure_key_restricted) AS failure_key_restricted,
  SUM(failure_model) AS failure_model,
  SUM(failure_rate_limit) AS failure_rate_limit,
  SUM(failure_context) AS failure_context,
  SUM(failure_content) AS failure_content,
  SUM(failure_request) AS failure_request,
  SUM(failure_upstream) AS failure_upstream,
  SUM(failure_timeout) AS failure_timeout,
  SUM(failure_canceled) AS failure_canceled,
  SUM(failure_other) AS failure_other`
	if err := db.Model(&TokenRoutingMetric{}).Select(columns).Where("bucket_ts >= ? AND bucket_ts <= ?", start, end).Group("channel_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	byID := make(map[int]TokenRoutingMetric, len(rows))
	for _, row := range rows {
		byID[row.ChannelID] = row
	}
	out := make([]ChannelFailureSummary, 0, len(ids))
	for _, id := range ids {
		row := byID[id]
		item := ChannelFailureSummary{ChannelID: id, Requests: row.RequestCount + row.ExcludedFailures, TopErrors: []FailureCount{}, UpstreamBalanceExhausted: row.BalanceExhaustedAt > 0}
		item.Failures = max(0, item.Requests-row.SuccessCount)
		if row.LastFailureAt > 0 {
			item.LastFailureAt = common.GetPointer(row.LastFailureAt)
		}
		counts := []FailureCount{
			{"balance", row.FailureBalance},
			{"key_quota", row.FailureKeyQuota},
			{"key", row.FailureKey},
			{"key_restricted", row.FailureKeyRestricted},
			{"model", row.FailureModel},
			{"rate_limit", row.FailureRateLimit},
			{"context", row.FailureContext},
			{"content", row.FailureContent},
			{"request", row.FailureRequest},
			{"upstream", row.FailureUpstream},
			{"timeout", row.FailureTimeout},
			{"canceled", row.FailureCanceled},
		}
		other := item.Failures
		for _, count := range counts {
			if count.Count > 0 {
				item.TopErrors = append(item.TopErrors, count)
				other -= count.Count
			}
		}
		if other > 0 {
			item.TopErrors = append(item.TopErrors, FailureCount{"other", other})
		}
		slices.SortFunc(item.TopErrors, func(a, b FailureCount) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.ErrorKind, b.ErrorKind))
		})
		item.TopErrors = item.TopErrors[:min(len(item.TopErrors), 3)]
		out = append(out, item)
	}
	return out, nil
}
