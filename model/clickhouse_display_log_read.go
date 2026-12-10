package model

import (
	"context"
	"database/sql"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const displayLogPageReadMaxAge = 5 * time.Minute

// One epoch per successfully initialized local display-log pool. A request that
// started in a previous epoch cannot publish a result in the new one.
type displayLogPageReadEpoch struct {
	db   *gorm.DB
	pool *sql.DB
	last atomic.Pointer[time.Time]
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
	if ctx.Err() != nil || epoch != currentDisplayLogPageReadEpoch(epoch.db) {
		return
	}
	for {
		previous := epoch.last.Load()
		if previous != nil && !at.After(*previous) {
			return
		}
		if epoch.last.CompareAndSwap(previous, &at) {
			return
		}
	}
}

// LastSuccessfulClickHouseDisplayLogPageRead reports recent process-local
// evidence only. It does not assert current connectivity or billing health.
func LastSuccessfulClickHouseDisplayLogPageRead(now time.Time) *time.Time {
	epoch := currentDisplayLogPageReadEpoch(LOG_DB)
	if epoch == nil {
		return nil
	}
	last := epoch.last.Load()
	if last == nil {
		return nil
	}
	// Use the original in-process time (including its monotonic reading)
	// for expiry; convert to a separate UTC value only for serialization.
	if age := now.Sub(*last); age < 0 || age >= displayLogPageReadMaxAge ||
		epoch != currentDisplayLogPageReadEpoch(LOG_DB) {
		return nil
	}
	at := last.UTC()
	return &at
}
