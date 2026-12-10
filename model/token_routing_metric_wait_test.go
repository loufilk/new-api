package model

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	routeMetricWaitWidth   = 100 * time.Microsecond
	routeMetricWaitBuckets = 1024
)

// Finite buckets have inclusive upper bounds; the final bucket is overflow.
// A worker owns its histogram exclusively until the batch workers have joined.
type routeMetricWaitHistogram [routeMetricWaitBuckets + 1]uint64

func (h *routeMetricWaitHistogram) observe(elapsed time.Duration) bool {
	if elapsed < 0 {
		return false
	}
	bucket := routeMetricWaitBuckets
	if elapsed <= routeMetricWaitWidth*routeMetricWaitBuckets {
		bucket = 0
		if elapsed > 0 {
			bucket = int((elapsed - 1) / routeMetricWaitWidth)
		}
	}
	h[bucket]++
	return true
}

func (h *routeMetricWaitHistogram) merge(other *routeMetricWaitHistogram) {
	for i, count := range other {
		h[i] += count
	}
}

func (h *routeMetricWaitHistogram) samples() uint64 {
	var total uint64
	for _, count := range h {
		total += count
	}
	return total
}

// upper returns the nearest-rank percentile bucket's inclusive upper bound.
// false means no observations, invalid percentile, or a rank in overflow.
func (h *routeMetricWaitHistogram) upper(percent int) (time.Duration, bool) {
	if percent < 1 || percent > 100 {
		return 0, false
	}
	total := h.samples()
	if total == 0 {
		return 0, false
	}
	// ceil(total * percent / 100), without overflowing the multiplication.
	p := uint64(percent)
	rank := total/100*p + (total%100*p+99)/100
	var cumulative uint64
	for i, count := range h[:routeMetricWaitBuckets] {
		cumulative += count
		if cumulative >= rank {
			return time.Duration(i+1) * routeMetricWaitWidth, true
		}
	}
	return 0, false
}

func TestTokenRoutingMetricCallerWaitHistogram(t *testing.T) {
	t.Run("boundaries and negative input", func(t *testing.T) {
		var h routeMetricWaitHistogram
		limit := time.Duration(routeMetricWaitBuckets) * routeMetricWaitWidth
		require.False(t, h.observe(-time.Nanosecond))
		for _, elapsed := range []time.Duration{0, 1, routeMetricWaitWidth, routeMetricWaitWidth + 1, limit, limit + 1} {
			require.True(t, h.observe(elapsed))
		}
		require.EqualValues(t, 6, h.samples())
		require.EqualValues(t, 3, h[0])
		require.EqualValues(t, 1, h[1])
		require.EqualValues(t, 1, h[routeMetricWaitBuckets-1])
		require.EqualValues(t, 1, h[routeMetricWaitBuckets])
	})

	t.Run("nearest rank and overflow", func(t *testing.T) {
		var h routeMetricWaitHistogram
		for _, p := range []int{0, 95, 101} {
			_, finite := h.upper(p)
			require.False(t, finite)
		}
		h[0], h[1], h[routeMetricWaitBuckets] = 95, 4, 1
		for _, sample := range []struct {
			p     int
			upper time.Duration
		}{{1, routeMetricWaitWidth}, {95, routeMetricWaitWidth}, {96, 2 * routeMetricWaitWidth}, {99, 2 * routeMetricWaitWidth}} {
			upper, finite := h.upper(sample.p)
			require.True(t, finite)
			require.Equal(t, sample.upper, upper)
		}
		_, finite := h.upper(100)
		require.False(t, finite)
		h[0], h[1], h[routeMetricWaitBuckets] = 19, 1, 0
		upper, finite := h.upper(99)
		require.True(t, finite)
		require.Equal(t, 2*routeMetricWaitWidth, upper)
		var edge routeMetricWaitHistogram
		require.True(t, edge.observe(routeMetricWaitWidth*routeMetricWaitBuckets))
		upper, finite = edge.upper(100)
		require.True(t, finite)
		require.Equal(t, routeMetricWaitWidth*routeMetricWaitBuckets, upper)
		edge = routeMetricWaitHistogram{}
		require.True(t, edge.observe(routeMetricWaitWidth*routeMetricWaitBuckets+1))
		_, finite = edge.upper(1)
		require.False(t, finite)
	})

	t.Run("merge conserves observations and rank is overflow safe", func(t *testing.T) {
		var a, b routeMetricWaitHistogram
		require.True(t, a.observe(0))
		require.True(t, b.observe(routeMetricWaitWidth+1))
		expected := a.samples() + b.samples()
		before := b
		a.merge(&b)
		require.Equal(t, expected, a.samples())
		require.Equal(t, before, b)
		require.EqualValues(t, 1, a[0])
		require.EqualValues(t, 1, a[1])
		var large routeMetricWaitHistogram
		large[0] = ^uint64(0)
		upper, finite := large.upper(99)
		require.True(t, finite)
		require.Equal(t, routeMetricWaitWidth, upper)
	})
}

// Explicit diagnostic only: the original benchmark remains unchanged. Clock and
// histogram overhead can affect this workload's coalescing and scheduling.
// Caller wait includes application batching, scheduling and PG, not SQL alone.
func BenchmarkTokenRoutingMetricPostgresCallerWait(b *testing.B) {
	if os.Getenv("QA_TOKEN_ROUTING_CALLER_WAIT") != "1" {
		b.Skip("requires explicit caller-wait diagnostic opt-in")
	}
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		b.Skip("requires disposable PostgreSQL")
	}
	require.NotNil(b, DB)
	require.Equal(b, "postgres", DB.Dialector.Name())
	require.NoError(b, DB.AutoMigrate(&TokenRoutingMetric{}))
	for _, workers := range []int{1, 32, 128} {
		b.Run(fmt.Sprint(workers), func(b *testing.B) {
			if b.N > 64 {
				b.Fatal("caller-wait diagnostic requires a bounded -benchtime, for example 3x (maximum 64x)")
			}
			const id = 95404
			const name = "load-metric-wait"
			db := DB.Session(&gorm.Session{})
			require.NoError(b, db.Where("channel_id = ?", id).Delete(&TokenRoutingMetric{}).Error)
			b.Cleanup(func() { require.NoError(b, db.Where("channel_id = ?", id).Delete(&TokenRoutingMetric{}).Error) })
			var writes atomic.Int64
			callbacks := db.Callback().Create()
			const callback = "benchmark:count-metric-wait-inserts"
			require.NoError(b, callbacks.Before("gorm:create").Register(callback, func(tx *gorm.DB) {
				if _, ok := tx.Statement.Dest.(*TokenRoutingMetric); ok {
					writes.Add(1)
				}
			}))
			b.Cleanup(func() { require.NoError(b, callbacks.Remove(callback)) })
			histograms := make([]routeMetricWaitHistogram, workers)
			var count atomic.Int64
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				var group sync.WaitGroup
				start := make(chan struct{})
				for w := 0; w < workers; w++ {
					histogram := &histograms[w]
					group.Go(func() {
						<-start
						for n := 0; n < 256/workers; n++ {
							started := time.Now()
							err := RecordTokenRoutingMetric(b.Context(), id, name, "g", true, 3*time.Millisecond)
							elapsed := time.Since(started)
							if !histogram.observe(elapsed) {
								b.Error("negative monotonic caller wait")
								return
							}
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
				if b.Failed() {
					b.FailNow()
				}
			}
			b.StopTimer()
			var combined routeMetricWaitHistogram
			for i := range histograms {
				combined.merge(&histograms[i])
			}
			rows, err := GetTokenRoutingMetrics(b.Context(), name, []string{"g"})
			require.NoError(b, err)
			require.Len(b, rows, 1)
			require.EqualValues(b, b.N*256, count.Load())
			require.Equal(b, count.Load(), rows[0].RequestCount)
			require.Equal(b, count.Load(), rows[0].SuccessCount)
			require.Equal(b, count.Load()*3, rows[0].TotalLatencyMs)
			require.EqualValues(b, count.Load(), combined.samples())
			b.ReportMetric(float64(writes.Load())/float64(b.N), "upserts/op")
			b.ReportMetric(float64(combined.samples())/float64(b.N), "caller-samples/op")
			b.ReportMetric(float64(combined[routeMetricWaitBuckets])/float64(b.N), "caller-overflow/op")
			b.ReportMetric(float64(routeMetricWaitWidth.Nanoseconds()), "caller-bucket-width-ns")
			b.ReportMetric(float64((routeMetricWaitWidth*routeMetricWaitBuckets).Nanoseconds()), "caller-overflow-threshold-ns")
			for _, p := range []int{95, 99} {
				if upper, finite := combined.upper(p); finite {
					b.ReportMetric(float64(upper.Nanoseconds()), fmt.Sprintf("caller-p%d-upper-ns", p))
				} else {
					b.ReportMetric(1, fmt.Sprintf("caller-p%d-overflow", p))
				}
			}
		})
	}
}
