package model

import (
	"context"
	"fmt"
	"gorm.io/gorm"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokenRoutingMetricPostgresAtomicCountersAndCancellation(t *testing.T) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires disposable PostgreSQL fixture")
	}
	require.NoError(t, DB.AutoMigrate(&TokenRoutingMetric{}))
	const channelID = 95401
	const modelName = "route-metric-regression"
	const group = "route-metric-regression"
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
			errs <- RecordTokenRoutingMetric(t.Context(), channelID, modelName, group, sample.success, sample.latency)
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
	err = RecordTokenRoutingMetric(cancelled, channelID, modelName, group, true, time.Second)
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, RecordTokenRoutingMetric(t.Context(), 0, modelName, group, true, time.Second))
	require.NoError(t, RecordTokenRoutingMetric(t.Context(), channelID, "", group, true, time.Second))
	require.NoError(t, RecordTokenRoutingMetric(t.Context(), channelID, modelName, "", true, time.Second))
	require.NoError(t, RecordTokenRoutingMetric(t.Context(), channelID, modelName, "auto", true, time.Second))
	unchanged, err := GetTokenRoutingMetrics(t.Context(), modelName, []string{group})
	require.NoError(t, err)
	assert.Equal(t, rows, unchanged, "cancelled and invalid observations must not alter route health")
}

// A batch of 256 observations is submitted by the specified number of callers.
// Check the stored totals after each run, even when SQL executes fewer statements.
func BenchmarkTokenRoutingMetricPostgres(b *testing.B) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		b.Skip("requires disposable PostgreSQL")
	}
	require.NoError(b, DB.AutoMigrate(&TokenRoutingMetric{}))
	for _, workers := range []int{1, 32, 128} {
		b.Run(fmt.Sprint(workers), func(b *testing.B) {
			const id = 95402
			db := DB.Session(&gorm.Session{})
			require.NoError(b, db.Where("channel_id = ?", id).Delete(&TokenRoutingMetric{}).Error)
			b.Cleanup(func() { require.NoError(b, db.Where("channel_id = ?", id).Delete(&TokenRoutingMetric{}).Error) })
			var writes atomic.Int64
			callbacks := db.Callback().Create()
			const callback = "benchmark:count-metric-inserts"
			require.NoError(b, callbacks.Before("gorm:create").Register(callback, func(tx *gorm.DB) {
				if _, ok := tx.Statement.Dest.(*TokenRoutingMetric); ok {
					writes.Add(1)
				}
			}))
			b.Cleanup(func() { require.NoError(b, callbacks.Remove(callback)) })
			var count atomic.Int64
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				var group sync.WaitGroup
				start := make(chan struct{})
				for w := 0; w < workers; w++ {
					group.Go(func() {
						<-start
						for n := 0; n < 256/workers; n++ {
							err := RecordTokenRoutingMetric(b.Context(), id, "load-metric", "g", true, 3*time.Millisecond)
							if err != nil {
								b.Error(err)
								return
							}
							count.Add(1)
						}
					})
				}
				close(start)
				group.Wait()
			}
			b.StopTimer()
			rows, err := GetTokenRoutingMetrics(b.Context(), "load-metric", []string{"g"})
			require.NoError(b, err)
			require.Len(b, rows, 1)
			require.EqualValues(b, b.N*256, count.Load())
			require.Equal(b, count.Load(), rows[0].RequestCount)
			require.Equal(b, count.Load(), rows[0].SuccessCount)
			require.Equal(b, count.Load()*3, rows[0].TotalLatencyMs)
			b.ReportMetric(float64(writes.Load())/float64(b.N), "upserts/op")
		})
	}
}
