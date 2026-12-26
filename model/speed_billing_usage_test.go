package model

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestSpeedBillingUsagePostgresProjectionAndExactStatistics(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	base := time.Now().Unix() / 900 * 900
	first, second, third := f.event("usage-first", 30), f.event("usage-second", 40), f.event("usage-third", 50)
	first.CreatedAt, second.CreatedAt, third.CreatedAt = base+1, base+800, base+901
	correction := first
	correction.EventID, correction.Quota, correction.Adjustment = first.EventID+":refund", -10, true
	correction.PromptTokens, correction.CompletionTokens = 0, 0
	correction.CacheReadTokens, correction.CacheCreationTokens = 0, 0
	_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{first, second, third, correction})
	require.NoError(t, err)
	legacy := QuotaData{UserID: f.user.Id, Username: f.user.Username, ModelName: first.ModelName,
		CreatedAt: base - 3600, UseGroup: first.Group, TokenID: f.key.Id, ChannelID: f.channel.Id, NodeName: "legacy-node",
		Count: 2, Quota: 7, TokenUsed: 11, CacheReadTokens: 3, CacheCreationTokens: 1}
	require.NoError(t, DB.Create(&legacy).Error)
	oldLog := Log{UserId: f.user.Id, Username: f.user.Username, CreatedAt: base - 3600, Type: LogTypeConsume,
		ModelName: first.ModelName, Quota: 7, TokenId: f.key.Id, ChannelId: f.channel.Id, Group: first.Group, PromptTokens: 11}
	require.NoError(t, LOG_DB.Create(&oldLog).Error)
	for _, event := range []SpeedBillingEvent{first, second, third} {
		other := NewLogOther()
		other.SetAdmin("accounting_mode", "speed_first")
		display := Log{UserId: event.UserID, Username: f.user.Username, CreatedAt: event.CreatedAt, Type: LogTypeConsume,
			ModelName: event.ModelName, Quota: event.Quota, TokenId: event.TokenID, ChannelId: event.ChannelID, Group: event.Group,
			PromptTokens: event.PromptTokens, CompletionTokens: event.CompletionTokens, RequestId: event.RequestID, Other: other.JSONString()}
		require.NoError(t, LOG_DB.Create(&display).Error)
	}
	// A renamed/default strict mode still reads committed speed history.
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.Enabled = false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	rows, err := GetQuotaDataByUserIdWithContext(t.Context(), f.user.Id, base-3600, base+1799)
	require.NoError(t, err)
	var quota, count, tokens int
	var cacheRead, cacheWrite int64
	for _, row := range rows {
		require.Equal(t, f.user.Id, row.UserID)
		require.Equal(t, f.user.Username, row.Username)
		quota, count, tokens = quota+row.Quota, count+row.Count, tokens+row.TokenUsed
		cacheRead, cacheWrite = cacheRead+row.CacheReadTokens, cacheWrite+row.CacheCreationTokens
	}
	require.Equal(t, 117, quota, "total and detail buckets must not both enter the dashboard")
	require.Equal(t, 5, count, "refund corrections do not count another request")
	require.Equal(t, 101, tokens)
	require.EqualValues(t, 12, cacheRead)
	require.EqualValues(t, 7, cacheWrite)
	byName, err := GetAllQuotaDatesWithContext(t.Context(), base-3600, base+1799, f.user.Username)
	require.NoError(t, err)
	require.Len(t, byName, len(rows))
	flow, err := GetFlowQuotaDataWithContext(t.Context(), base-3600, base+1799, f.user.Username, 0, common.RoleRootUser)
	require.NoError(t, err)
	var flowQuota int
	for _, row := range flow {
		flowQuota += row.Quota
		require.Equal(t, f.user.Id, row.UserID)
		require.Equal(t, f.key.Id, row.TokenID)
		require.Equal(t, f.channel.Id, row.ChannelID)
		require.Contains(t, []string{"legacy-node", "test-node"}, row.NodeName)
	}
	require.Equal(t, 117, flowQuota)
	filter := LogFilter{UserId: f.user.Id, ModelName: first.ModelName, StartTimestamp: base - 3600, EndTimestamp: base + 1799}
	stat, err := SumUsedQuotaAt(LOG_DB.WithContext(t.Context()), filter, time.Unix(base+920, 0))
	require.NoError(t, err)
	require.Equal(t, Stat{Quota: 117, Rpm: 1, Tpm: 30}, stat)
	// Partial 15-minute intervals must inspect exact receipt timestamps.
	filter.StartTimestamp, filter.EndTimestamp = base+2, base+900
	stat, err = SumUsedQuotaAt(LOG_DB.WithContext(t.Context()), filter, time.Unix(base+920, 0))
	require.NoError(t, err)
	require.Equal(t, 40, stat.Quota)
	// A dropped or pruned speed display log changes no authoritative totals.
	require.NoError(t, LOG_DB.Where("user_id = ? AND request_id IN ?", f.user.Id, []string{first.RequestID, second.RequestID, third.RequestID}).Delete(&Log{}).Error)
	filter.StartTimestamp, filter.EndTimestamp = base-3600, base+1799
	stat, err = SumUsedQuotaAt(LOG_DB.WithContext(t.Context()), filter, time.Unix(base+920, 0))
	require.NoError(t, err)
	require.Equal(t, Stat{Quota: 117, Rpm: 1, Tpm: 30}, stat)
	// Reconstruct successful requests from receipts and complete buckets.
	// Refunds and the now-pruned duplicate display rows must not count.
	filter.IncludeSelfCounts = true
	stat, err = SumUsedQuotaAt(LOG_DB.WithContext(t.Context()), filter, time.Unix(base+920, 0))
	require.NoError(t, err)
	require.EqualValues(t, 4, stat.Requests)
	edgeFilter := filter
	edgeFilter.StartTimestamp, edgeFilter.EndTimestamp = base+2, base+900
	edgeStat, err := SumUsedQuotaAt(LOG_DB.WithContext(t.Context()), edgeFilter, time.Unix(base+920, 0))
	require.NoError(t, err)
	require.EqualValues(t, 1, edgeStat.Requests)
	// Historical token-name and request filters retain their log-only meaning.
	filter.RequestId = first.RequestID
	stat, err = SumUsedQuotaAt(LOG_DB.WithContext(t.Context()), filter, time.Unix(base+920, 0))
	require.NoError(t, err)
	require.Zero(t, stat.Quota)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = GetQuotaDataByUserIdWithContext(canceled, f.user.Id, base-3600, base+1799)
	require.ErrorIs(t, err, context.Canceled)
}

func TestSpeedBillingUsagePostgresRetainedTotalsAndReceiptEdges(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	old := f.event("old-stat", 40)
	old.CreatedAt = time.Now().UTC().AddDate(0, -25, 0).Unix()
	_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{old})
	require.NoError(t, err)
	require.NoError(t, DB.Where("user_id = ? AND model_name <> ''", f.user.Id).Delete(&SpeedBillingUsageBucket{}).Error)
	for _, filter := range []LogFilter{{UserId: f.user.Id}, {UserId: f.user.Id, ModelName: old.ModelName}} {
		quota, err := sumSpeedUsageQuota(t.Context(), filter)
		require.NoError(t, err)
		require.EqualValues(t, 40, quota, "retained totals or receipts answer after detail retention")
	}
}
