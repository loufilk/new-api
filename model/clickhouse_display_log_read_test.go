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
	epoch.observe(canceled, at, 7*time.Millisecond)
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))

	epoch.observe(ctx, at, 7*time.Millisecond)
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
	pairedAt, pairedFailure, duration := RecentClickHouseDisplayLogPageReadStatus(now)
	require.Equal(t, &at, pairedAt)
	require.Equal(t, &failedAt, pairedFailure)
	require.NotNil(t, duration)
	require.EqualValues(t, 7, *duration)
	evidence := RecentClickHouseDisplayLogPageReadEvidence(now)
	require.NotNil(t, evidence.SuccessRemainingMS)
	require.NotNil(t, evidence.FailureRemainingMS)
	require.EqualValues(t, 299000, *evidence.SuccessRemainingMS)
	require.EqualValues(t, 299001, *evidence.FailureRemainingMS)
	*duration = 99
	epoch.observe(ctx, now, -time.Nanosecond)
	pairedAt, _, duration = RecentClickHouseDisplayLogPageReadStatus(now)
	require.Equal(t, &at, pairedAt)
	require.NotNil(t, duration)
	require.EqualValues(t, 7, *duration)
	*failedResult = time.Time{}
	epoch.observeFailure(ctx, readErr, at)
	require.Equal(t, &failedAt, lastFailedRead(now))
	require.Equal(t, &at, LastSuccessfulClickHouseDisplayLogPageRead(now))
	require.Nil(t, lastFailedRead(failedAt.Add(-time.Nanosecond)))
	require.NotNil(t, lastFailedRead(failedAt.Add(displayLogPageReadMaxAge-time.Nanosecond)))
	require.Nil(t, lastFailedRead(failedAt.Add(displayLogPageReadMaxAge)))
	*result = time.Time{}
	epoch.observe(ctx, at.Add(-time.Second), 99*time.Millisecond)
	require.Equal(t, &at, LastSuccessfulClickHouseDisplayLogPageRead(now))
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(at.Add(-time.Second)))
	require.NotNil(t, LastSuccessfulClickHouseDisplayLogPageRead(at.Add(displayLogPageReadMaxAge-time.Nanosecond)))
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(at.Add(displayLogPageReadMaxAge)))
	pairedAt, pairedFailure, duration = RecentClickHouseDisplayLogPageReadStatus(at.Add(displayLogPageReadMaxAge))
	require.Nil(t, pairedAt)
	require.Equal(t, &failedAt, pairedFailure)
	require.Nil(t, duration)
	evidence = RecentClickHouseDisplayLogPageReadEvidence(at.Add(displayLogPageReadMaxAge - time.Nanosecond))
	require.NotNil(t, evidence.SuccessAt)
	require.NotNil(t, evidence.SuccessRemainingMS)
	require.Zero(t, *evidence.SuccessRemainingMS, "fractional milliseconds must not extend the freshness window")
	evidence = RecentClickHouseDisplayLogPageReadEvidence(at.Add(displayLogPageReadMaxAge))
	require.Nil(t, evidence.SuccessRemainingMS)
	require.Nil(t, evidence.DurationMS)
	require.NotNil(t, evidence.FailureRemainingMS)
	require.EqualValues(t, 1, *evidence.FailureRemainingMS)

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
	require.NotNil(t, oldSuccess)
	require.NotNil(t, oldFailure)
	require.Equal(t, at, oldSuccess.at)
	require.Equal(t, failedAt, oldFailure.at)
	reloaded := &displayLogPageReadEpoch{db: db, pool: pool}
	displayLogPageReads.Store(reloaded)
	stale := epoch.recentEvidence(now, oldSuccess, oldFailure)
	require.Equal(t, ClickHouseDisplayLogPageReadEvidence{}, stale)
	epoch.observe(ctx, now, time.Millisecond)
	epoch.observeFailure(ctx, readErr, now)
	require.Same(t, oldSuccess, epoch.last.Load())
	require.Same(t, oldFailure, epoch.lastFailed.Load())
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	require.Nil(t, lastFailedRead(now))
	reloaded.observe(ctx, now, time.Millisecond)
	require.Equal(t, &now, LastSuccessfulClickHouseDisplayLogPageRead(now))

	first, latest := now.Add(time.Second), now.Add(2*time.Second)
	var reads sync.WaitGroup
	reads.Go(func() { reloaded.observe(ctx, latest, 37*time.Millisecond) })
	reads.Go(func() { reloaded.observe(ctx, first, 12*time.Millisecond) })
	reads.Go(func() { reloaded.observeFailure(ctx, readErr, latest) })
	reads.Go(func() { reloaded.observeFailure(ctx, readErr, first) })
	reads.Wait()
	pairedAt, pairedFailure, duration = RecentClickHouseDisplayLogPageReadStatus(latest)
	require.Equal(t, &latest, pairedAt)
	require.Equal(t, &latest, pairedFailure)
	require.NotNil(t, duration)
	require.EqualValues(t, 37, *duration)

	later := latest.Add(time.Second)
	reloaded.observe(ctx, later, time.Microsecond)
	pairedAt, _, duration = RecentClickHouseDisplayLogPageReadStatus(later)
	require.Equal(t, &later, pairedAt)
	require.NotNil(t, duration)
	require.Zero(t, *duration)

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
			success, failure, duration := RecentClickHouseDisplayLogPageReadStatus(now)
			require.Nil(t, success)
			require.Equal(t, tc.want, failure)
			require.Nil(t, duration)
		})
	}

	probe := &displayLogPageReadEpoch{db: db, pool: pool}
	displayLogPageReads.Store(probe)
	probe.observe(expired, at, 7*time.Millisecond)
	success, failure := RecentClickHouseDisplayLogPageReads(now)
	require.Nil(t, success)
	require.Nil(t, failure)
}
