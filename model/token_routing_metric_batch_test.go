package model

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTokenRoutingMetricPostgresOverlappingWrites(t *testing.T) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires disposable PostgreSQL fixture")
	}
	require.NoError(t, DB.AutoMigrate(&TokenRoutingMetric{}))
	const channel = 95403
	const name = "overlapping-route-observations"
	const group = "original"
	clearRows := func() { require.NoError(t, DB.Where("channel_id = ?", channel).Delete(&TokenRoutingMetric{}).Error) }
	clearRows()
	t.Cleanup(clearRows)

	// Pause just the first statement, leaving another slot usable in the SQL pool.
	entered, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	unlock := func() { unblock.Do(func() { close(release) }) }
	fail := errors.New("synthetic aggregate write failure")
	hook := DB.Callback().Create()
	const hookID = "test:blocked-route-observations"
	require.NoError(t, hook.Before("gorm:create").Register(hookID, func(tx *gorm.DB) {
		row, ok := tx.Statement.Dest.(*TokenRoutingMetric)
		if !ok || row.ChannelID != channel || row.Group != group {
			return
		}
		if row.RequestCount == 1 && row.TotalLatencyMs == 1 {
			close(entered)
			select {
			case <-release:
			case <-tx.Statement.Context.Done():
				tx.AddError(tx.Statement.Context.Err())
			}
		}
		if row.RequestCount == 2 {
			tx.AddError(fail)
		}
	}))
	t.Cleanup(func() { require.NoError(t, hook.Remove(hookID)) })
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	var workers sync.WaitGroup
	defer func() { unlock(); workers.Wait() }()
	start := func(c context.Context, ms int, success bool) <-chan error {
		result := make(chan error, 1)
		workers.Go(func() {
			result <- RecordTokenRoutingMetric(c, channel, name, group, success, time.Duration(ms)*time.Millisecond)
		})
		return result
	}
	first := start(ctx, 1, true)
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	other, cancelOther := context.WithTimeout(ctx, time.Second)
	defer cancelOther()
	require.NoError(t, RecordTokenRoutingMetric(other, channel, name, "different", true, 5*time.Millisecond))
	skipped, cancelSkipped := context.WithCancel(ctx)
	defer cancelSkipped()
	stale := start(skipped, 20, true)
	second, third := start(ctx, 3, true), start(ctx, 9, false)
	waitFor := func(want int) {
		t.Helper()
		require.Eventually(t, func() bool {
			routeMetricWrites.Lock()
			defer routeMetricWrites.Unlock()
			for k, b := range routeMetricWrites.pending {
				if k.channel == channel && k.group == group && b != nil && len(b.samples) == want {
					return true
				}
			}
			return false
		}, time.Second, time.Millisecond)
	}
	waitFor(3)
	cancelSkipped()
	require.ErrorIs(t, <-stale, context.Canceled)
	waitFor(2)
	unlock()
	require.NoError(t, <-first)
	require.ErrorIs(t, <-second, fail)
	require.ErrorIs(t, <-third, fail)
	require.NoError(t, RecordTokenRoutingMetric(ctx, channel, name, group, true, 7*time.Millisecond))
	rows, err := GetTokenRoutingMetrics(ctx, name, []string{group, "different"})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	for _, r := range rows {
		if r.Group == group {
			require.EqualValues(t, 2, r.RequestCount)
			require.EqualValues(t, 2, r.SuccessCount)
			require.EqualValues(t, 8, r.TotalLatencyMs)
		} else {
			require.Equal(t, "different", r.Group)
			require.EqualValues(t, 5, r.TotalLatencyMs)
		}
	}
}
