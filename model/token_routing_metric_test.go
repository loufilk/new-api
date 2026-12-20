package model

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestTokenRoutingMetricPostgresAtomicCountersAndCancellation(t *testing.T) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires disposable PostgreSQL fixture")
	}
	require.NoError(t, DB.AutoMigrate(&TokenRoutingMetric{}))
	const channelID = 95401
	const modelName = "route-metric-regression"
	const group = "route-metric-regression"
	bucket := time.Now().Unix()
	bucket -= bucket % 1800
	require.NoError(t, DB.Where("channel_id = ?", channelID).Delete(&TokenRoutingMetric{}).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Where("channel_id = ?", channelID).Delete(&TokenRoutingMetric{}).Error)
	})

	// Concurrent upserts must preserve every count. Failed attempts count toward
	// request volume but not success latency; negative success latency is zero.
	samples := []struct {
		success bool
		latency time.Duration
	}{
		{true, 123 * time.Millisecond},
		{true, -10 * time.Millisecond},
		{false, 250 * time.Millisecond},
		{true, 20 * time.Millisecond},
	}
	errs := make(chan error, len(samples))
	var workers sync.WaitGroup
	for _, sample := range samples {
		workers.Go(func() {
			successCount := int64(0)
			latencyMs := int64(0)
			if sample.success {
				successCount = 1
				latencyMs = max(0, sample.latency.Milliseconds())
			}
			errs <- RecordTokenRoutingMetric(t.Context(), channelID, modelName, group, bucket, 1, successCount, latencyMs)
		})
	}
	workers.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	rows, err := GetTokenRoutingMetrics(t.Context(), modelName, []string{group})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 4, rows[0].RequestCount)
	assert.EqualValues(t, 3, rows[0].SuccessCount)
	assert.EqualValues(t, 143, rows[0].TotalLatencyMs)

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	err = RecordTokenRoutingMetric(cancelled, channelID, modelName, group, bucket, 1, 1, 1000)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, RecordTokenRoutingMetric(t.Context(), 0, modelName, group, bucket, 1, 1, 1000))
	require.NoError(t, RecordTokenRoutingMetric(t.Context(), channelID, "", group, bucket, 1, 1, 1000))
	require.NoError(t, RecordTokenRoutingMetric(t.Context(), channelID, modelName, "", bucket, 1, 1, 1000))
	require.NoError(t, RecordTokenRoutingMetric(t.Context(), channelID, modelName, "auto", bucket, 1, 1, 1000))
	unchanged, err := GetTokenRoutingMetrics(t.Context(), modelName, []string{group})
	require.NoError(t, err)
	assert.Equal(t, rows, unchanged, "cancelled and invalid observations must not alter route health")
}

func TestTokenRoutingMetricPostgresBatchUpsertOverlapAndChunkBoundary(t *testing.T) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires disposable PostgreSQL fixture")
	}
	require.NoError(t, DB.AutoMigrate(&TokenRoutingMetric{}))
	const channelID = 95402
	const group = "route-metric-batch-regression"
	bucket := time.Now().Unix()
	bucket -= bucket % 1800
	require.NoError(t, DB.Where("channel_id = ?", channelID).Delete(&TokenRoutingMetric{}).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Where("channel_id = ?", channelID).Delete(&TokenRoutingMetric{}).Error)
	})

	totalRows := TokenRoutingMetricBatchSize + 5
	firstBatch := make([]TokenRoutingMetric, 0, totalRows)
	for i := range totalRows {
		firstBatch = append(firstBatch, TokenRoutingMetric{
			ChannelID:      channelID,
			ModelName:      fmt.Sprintf("batch-model-%03d", i),
			Group:          group,
			BucketTs:       bucket,
			RequestCount:   2,
			SuccessCount:   1,
			TotalLatencyMs: 50,
		})
	}
	require.NoError(t, RecordTokenRoutingMetrics(t.Context(), firstBatch))

	secondBatch := []TokenRoutingMetric{
		{ChannelID: channelID, ModelName: "batch-model-000", Group: group, BucketTs: bucket, RequestCount: 3, SuccessCount: 2, TotalLatencyMs: 70},
		{ChannelID: channelID, ModelName: fmt.Sprintf("batch-model-%03d", totalRows-1), Group: group, BucketTs: bucket, RequestCount: 4, SuccessCount: 4, TotalLatencyMs: 80},
	}
	require.NoError(t, RecordTokenRoutingMetrics(t.Context(), secondBatch))

	var count int64
	require.NoError(t, DB.Model(&TokenRoutingMetric{}).Where("channel_id = ? AND "+commonGroupCol+" = ?", channelID, group).Count(&count).Error)
	require.EqualValues(t, totalRows, count)

	firstRows, err := GetTokenRoutingMetrics(t.Context(), "batch-model-000", []string{group})
	require.NoError(t, err)
	require.Len(t, firstRows, 1)
	assert.EqualValues(t, 5, firstRows[0].RequestCount)
	assert.EqualValues(t, 3, firstRows[0].SuccessCount)
	assert.EqualValues(t, 120, firstRows[0].TotalLatencyMs)

	lastRows, err := GetTokenRoutingMetrics(t.Context(), fmt.Sprintf("batch-model-%03d", totalRows-1), []string{group})
	require.NoError(t, err)
	require.Len(t, lastRows, 1)
	assert.EqualValues(t, 6, lastRows[0].RequestCount)
	assert.EqualValues(t, 5, lastRows[0].SuccessCount)
	assert.EqualValues(t, 130, lastRows[0].TotalLatencyMs)
}

func TestTokenRoutingMetricBatchUpsertDryRunDialects(t *testing.T) {
	sqliteMem, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
	})
	require.NoError(t, err)
	memSQLDB, err := sqliteMem.DB()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = memSQLDB.Close()
	})

	previousDB := DB
	t.Cleanup(func() {
		DB = previousDB
	})

	rows := []TokenRoutingMetric{
		{ChannelID: 1, ModelName: "m1", Group: "g1", BucketTs: 1800, RequestCount: 2, SuccessCount: 1, TotalLatencyMs: 50},
		{ChannelID: 2, ModelName: "m2", Group: "g1", BucketTs: 1800, RequestCount: 3, SuccessCount: 3, TotalLatencyMs: 90},
	}

	cases := []struct {
		name      string
		dialector gorm.Dialector
		contains  []string
	}{
		{
			name:      "mysql",
			dialector: mysql.New(mysql.Config{Conn: memSQLDB, SkipInitializeWithVersion: true}),
			contains: []string{
				"ON DUPLICATE KEY UPDATE",
				"request_count + VALUES(request_count)",
				"success_count + VALUES(success_count)",
				"total_latency_ms + VALUES(total_latency_ms)",
			},
		},
		{
			name:      "postgres",
			dialector: postgres.New(postgres.Config{Conn: memSQLDB}),
			contains: []string{
				`ON CONFLICT ("channel_id","model_name","group","bucket_ts") DO UPDATE SET`,
				"token_routing_metrics.request_count + excluded.request_count",
				"token_routing_metrics.success_count + excluded.success_count",
				"token_routing_metrics.total_latency_ms + excluded.total_latency_ms",
			},
		},
		{
			name:      "sqlite",
			dialector: sqlite.Open(":memory:"),
			contains: []string{
				"ON CONFLICT (`channel_id`,`model_name`,`group`,`bucket_ts`) DO UPDATE SET",
				"token_routing_metrics.request_count + excluded.request_count",
				"token_routing_metrics.success_count + excluded.success_count",
				"token_routing_metrics.total_latency_ms + excluded.total_latency_ms",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(tc.dialector, &gorm.Config{
				DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
			})
			require.NoError(t, err)
			if tc.name == "sqlite" {
				if subSQLDB, err := db.DB(); err == nil {
					t.Cleanup(func() {
						_ = subSQLDB.Close()
					})
				}
			}
			var captured string
			require.NoError(t, db.Callback().Create().After("gorm:create").Register("capture_token_routing_sql", func(tx *gorm.DB) {
				captured = tx.Statement.SQL.String()
			}))
			DB = db
			require.NoError(t, RecordTokenRoutingMetrics(t.Context(), rows))
			require.NotEmpty(t, captured)
			for _, want := range tc.contains {
				assert.Contains(t, captured, want)
			}
		})
	}
}

func TestTokenRoutingMetricPostgresConcurrentOppositeOrderNoDeadlock(t *testing.T) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires disposable PostgreSQL fixture")
	}
	require.NoError(t, DB.AutoMigrate(&TokenRoutingMetric{}))
	const channelID = 95403
	const group = "route-metric-deadlock-regression"
	bucket := time.Now().Unix()
	bucket -= bucket % 1800
	require.NoError(t, DB.Where("channel_id = ?", channelID).Delete(&TokenRoutingMetric{}).Error)
	t.Cleanup(func() {
		require.NoError(t, DB.Where("channel_id = ?", channelID).Delete(&TokenRoutingMetric{}).Error)
	})

	const keyCount = TokenRoutingMetricBatchSize
	const iterations = 50
	forward := make([]TokenRoutingMetric, keyCount)
	reverse := make([]TokenRoutingMetric, keyCount)
	for i := range keyCount {
		row := TokenRoutingMetric{
			ChannelID:      channelID,
			ModelName:      fmt.Sprintf("deadlock-model-%03d", i),
			Group:          group,
			BucketTs:       bucket,
			RequestCount:   1,
			SuccessCount:   1,
			TotalLatencyMs: 10,
		}
		forward[i] = row
		reverse[keyCount-1-i] = row
	}

	start := make(chan struct{})
	errs := make(chan error, 2*iterations)
	var wg sync.WaitGroup
	for _, batch := range [][]TokenRoutingMetric{forward, reverse} {
		wg.Go(func() {
			<-start
			for range iterations {
				errs <- RecordTokenRoutingMetrics(t.Context(), batch)
			}
		})
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	var stored []TokenRoutingMetric
	require.NoError(t, DB.Where("channel_id = ? AND "+commonGroupCol+" = ?", channelID, group).Find(&stored).Error)
	require.Len(t, stored, keyCount)
	for _, row := range stored {
		assert.EqualValues(t, 2*iterations, row.RequestCount)
		assert.EqualValues(t, 2*iterations, row.SuccessCount)
		assert.EqualValues(t, 2*iterations*10, row.TotalLatencyMs)
	}
}
