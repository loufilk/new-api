package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// This is a metadata fixture; it never opens or queries a database.
type displayLogPageReadTestDialect struct {
	gorm.Dialector
	name string
}

func (d displayLogPageReadTestDialect) Name() string { return d.name }

func TestClickHouseDisplayLogPageReadEpoch(t *testing.T) {
	oldDB, oldLogDB, oldType, oldEpoch := DB, LOG_DB, common.LogDatabaseType(), displayLogPageReads.Load()
	t.Cleanup(func() {
		DB, LOG_DB = oldDB, oldLogDB
		common.SetLogDatabaseType(oldType)
		displayLogPageReads.Store(oldEpoch)
	})

	pool := &sql.DB{}
	db := &gorm.DB{
		Config: &gorm.Config{
			ConnPool:  pool,
			Dialector: displayLogPageReadTestDialect{name: string(common.DatabaseTypeClickHouse)},
		},
		Statement: &gorm.Statement{ConnPool: pool},
	}
	DB, LOG_DB = &gorm.DB{}, db
	common.SetLogDatabaseType(common.DatabaseTypeClickHouse)
	at := time.Date(2026, time.December, 10, 17, 0, 0, 0, time.UTC)
	now := at.Add(time.Second)
	ctx := context.Background()
	epoch := &displayLogPageReadEpoch{db: db, pool: pool}

	displayLogPageReads.Store(nil)
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	displayLogPageReads.Store(epoch)
	readErr := errors.New("synthetic read failure")
	lastFailedRead := func(now time.Time) *time.Time {
		_, failure := RecentClickHouseDisplayLogPageReads(now)
		return failure
	}
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	epoch.observe(canceled, at)
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))

	epoch.observe(ctx, at)
	result := LastSuccessfulClickHouseDisplayLogPageRead(now)
	require.NotNil(t, result)
	require.Equal(t, at, *result)
	require.Nil(t, lastFailedRead(now))
	epoch.observeFailure(canceled, readErr, at)
	require.Nil(t, lastFailedRead(now))
	failedAt := at.Add(time.Millisecond)
	epoch.observeFailure(ctx, readErr, failedAt)
	successResult, failedResult := RecentClickHouseDisplayLogPageReads(now)
	require.Equal(t, &at, successResult)
	require.Equal(t, &failedAt, failedResult)
	*failedResult = time.Time{}
	epoch.observeFailure(ctx, readErr, at)
	require.Equal(t, &failedAt, lastFailedRead(now))
	require.Equal(t, &at, LastSuccessfulClickHouseDisplayLogPageRead(now))
	require.Nil(t, lastFailedRead(failedAt.Add(-time.Nanosecond)))
	require.NotNil(t, lastFailedRead(failedAt.Add(displayLogPageReadMaxAge-time.Nanosecond)))
	require.Nil(t, lastFailedRead(failedAt.Add(displayLogPageReadMaxAge)))
	*result = time.Time{}
	epoch.observe(ctx, at.Add(-time.Second))
	require.Equal(t, &at, LastSuccessfulClickHouseDisplayLogPageRead(now))
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(at.Add(-time.Second)))
	require.NotNil(t, LastSuccessfulClickHouseDisplayLogPageRead(at.Add(displayLogPageReadMaxAge-time.Nanosecond)))
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(at.Add(displayLogPageReadMaxAge)))

	common.SetLogDatabaseType(common.DatabaseTypePostgreSQL)
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	require.Nil(t, lastFailedRead(now))
	common.SetLogDatabaseType(common.DatabaseTypeClickHouse)
	db.Config.DryRun = true
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	require.Nil(t, lastFailedRead(now))
	db.Config.DryRun = false
	db.Dialector = displayLogPageReadTestDialect{name: "postgres"}
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	require.Nil(t, lastFailedRead(now))
	db.Dialector = displayLogPageReadTestDialect{name: string(common.DatabaseTypeClickHouse)}
	db.Statement.ConnPool = &sql.DB{}
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	require.Nil(t, lastFailedRead(now))
	db.Statement.ConnPool = pool
	LOG_DB = DB
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	require.Nil(t, lastFailedRead(now))
	LOG_DB = db

	// Swap epochs after loading both slot pointers, but before validation.
	// Even if the same pool is reused, the previous pair must be discarded.
	oldSuccess, oldFailure := epoch.last.Load(), epoch.lastFailed.Load()
	require.Equal(t, &at, oldSuccess)
	require.Equal(t, &failedAt, oldFailure)
	reloaded := &displayLogPageReadEpoch{db: db, pool: pool}
	displayLogPageReads.Store(reloaded)
	staleSuccess, staleFailure := epoch.recentTimes(now, oldSuccess, oldFailure)
	require.Nil(t, staleSuccess)
	require.Nil(t, staleFailure)
	epoch.observe(ctx, now)
	epoch.observeFailure(ctx, readErr, now)
	require.Same(t, oldSuccess, epoch.last.Load())
	require.Same(t, oldFailure, epoch.lastFailed.Load())
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	require.Nil(t, lastFailedRead(now))
	reloaded.observe(ctx, now)
	require.Equal(t, &now, LastSuccessfulClickHouseDisplayLogPageRead(now))

	first, latest := now.Add(time.Second), now.Add(2*time.Second)
	var reads sync.WaitGroup
	reads.Go(func() { reloaded.observe(ctx, latest) })
	reads.Go(func() { reloaded.observe(ctx, first) })
	reads.Go(func() { reloaded.observeFailure(ctx, readErr, latest) })
	reads.Go(func() { reloaded.observeFailure(ctx, readErr, first) })
	reads.Wait()
	require.Equal(t, &latest, LastSuccessfulClickHouseDisplayLogPageRead(latest))
	require.Equal(t, &latest, lastFailedRead(latest))

	expired, cancelDeadline := context.WithDeadline(ctx, time.Unix(0, 0))
	t.Cleanup(cancelDeadline)
	require.ErrorIs(t, expired.Err(), context.DeadlineExceeded)
	wrappedCancel := fmt.Errorf("fixture: %w", context.Canceled)
	wrappedDeadline := fmt.Errorf("fixture: %w", context.DeadlineExceeded)
	for _, tc := range []struct {
		name string
		ctx  context.Context
		err  error
		want *time.Time
	}{
		{"ordinary read error", ctx, readErr, &at},
		{"caller canceled", canceled, readErr, nil},
		{"caller canceled with a driver deadline", canceled, wrappedDeadline, nil},
		{"wrapped cancellation with active caller", ctx, wrappedCancel, nil},
		{"caller deadline", expired, readErr, &at},
		{"caller deadline with a driver cancellation", expired, wrappedCancel, &at},
		{"wrapped deadline with active caller", ctx, wrappedDeadline, &at},
		{"no read error", ctx, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &displayLogPageReadEpoch{db: db, pool: pool}
			displayLogPageReads.Store(probe)
			probe.observeFailure(tc.ctx, tc.err, at)
			success, failure := RecentClickHouseDisplayLogPageReads(now)
			require.Nil(t, success)
			require.Equal(t, tc.want, failure)
		})
	}

	probe := &displayLogPageReadEpoch{db: db, pool: pool}
	displayLogPageReads.Store(probe)
	probe.observe(expired, at)
	success, failure := RecentClickHouseDisplayLogPageReads(now)
	require.Nil(t, success)
	require.Nil(t, failure)
}
