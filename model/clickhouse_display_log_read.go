package model

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const displayLogPageReadMaxAge = 5 * time.Minute

// One epoch per successfully initialized local display-log pool. A request that
// started in a previous epoch cannot publish a result in the new one.
type displayLogPageReadEpoch struct {
	db         *gorm.DB
	pool       *sql.DB
	last       atomic.Pointer[time.Time]
	lastFailed atomic.Pointer[time.Time]
}

var displayLogPageReads atomic.Pointer[displayLogPageReadEpoch]

func currentDisplayLogPageReadEpoch(db *gorm.DB) *displayLogPageReadEpoch {
	epoch := displayLogPageReads.Load()
	if epoch == nil || db == nil || db != epoch.db || db != LOG_DB || db == DB ||
		!common.UsingLogDatabase(common.DatabaseTypeClickHouse) || db.Config == nil ||
		db.Config.DryRun || db.Dialector == nil || db.Dialector.Name() != string(common.DatabaseTypeClickHouse) ||
		epoch.pool == nil || db.Config.ConnPool != epoch.pool || db.Statement == nil || db.Statement.ConnPool != epoch.pool {
		return nil
	}
	return epoch
}

// observe follows a successful existing admin log-page read. There is no
// additional query, or attempt to store the returned rows or any error.
func (epoch *displayLogPageReadEpoch) observe(ctx context.Context, at time.Time) {
	if ctx.Err() == nil {
		epoch.observeTime(at, &epoch.last)
	}
}

// observeFailure tracks an unsuccessful read attempt, including a deadline,
// but not cancellation. Use the caller's state when it can distinguish a
// deadline from cancellation even if the driver cannot. Never retain the error.
func (epoch *displayLogPageReadEpoch) observeFailure(ctx context.Context, err error, at time.Time) {
	ctxErr := ctx.Err()
	if err == nil || errors.Is(ctxErr, context.Canceled) ||
		(!errors.Is(ctxErr, context.DeadlineExceeded) && errors.Is(err, context.Canceled)) {
		return
	}
	epoch.observeTime(at, &epoch.lastFailed)
}

func (epoch *displayLogPageReadEpoch) observeTime(at time.Time, slot *atomic.Pointer[time.Time]) {
	if epoch != currentDisplayLogPageReadEpoch(epoch.db) {
		return
	}
	for {
		previous := slot.Load()
		if previous != nil && !at.After(*previous) {
			return
		}
		if slot.CompareAndSwap(previous, &at) {
			return
		}
	}
}

// LastSuccessfulClickHouseDisplayLogPageRead reports recent process-local
// evidence only. It does not assert current connectivity or billing health.
func LastSuccessfulClickHouseDisplayLogPageRead(now time.Time) *time.Time {
	success, _ := RecentClickHouseDisplayLogPageReads(now)
	return success
}

// RecentClickHouseDisplayLogPageReads returns historical success and failure
// from one current local pool epoch. Neither time diagnoses connectivity.
func RecentClickHouseDisplayLogPageReads(now time.Time) (success, failure *time.Time) {
	epoch := currentDisplayLogPageReadEpoch(LOG_DB)
	if epoch == nil {
		return nil, nil
	}
	return epoch.recentTimes(now, epoch.last.Load(), epoch.lastFailed.Load())
}

func (epoch *displayLogPageReadEpoch) recentTimes(now time.Time, lastSuccess, lastFailure *time.Time) (success, failure *time.Time) {
	success = recentDisplayLogPageReadTime(now, lastSuccess)
	failure = recentDisplayLogPageReadTime(now, lastFailure)
	if epoch != currentDisplayLogPageReadEpoch(epoch.db) {
		return nil, nil
	}
	return success, failure
}

func recentDisplayLogPageReadTime(now time.Time, last *time.Time) *time.Time {
	if last == nil {
		return nil
	}
	// Use the original in-process time (including its monotonic reading)
	// for expiry; convert to a separate UTC value only for serialization.
	if age := now.Sub(*last); age < 0 || age >= displayLogPageReadMaxAge {
		return nil
	}
	at := last.UTC()
	return &at
}
