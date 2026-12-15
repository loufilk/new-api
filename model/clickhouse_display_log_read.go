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

type displayLogPageReadObservation struct {
	at      time.Time
	elapsed time.Duration
}

// One epoch per successfully initialized local display-log pool. A request that
// started in a previous epoch cannot publish a result in the new one.
type displayLogPageReadEpoch struct {
	db         *gorm.DB
	pool       *sql.DB
	last       atomic.Pointer[displayLogPageReadObservation]
	lastFailed atomic.Pointer[displayLogPageReadObservation]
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
func (epoch *displayLogPageReadEpoch) observe(ctx context.Context, at time.Time, elapsed time.Duration) {
	if ctx.Err() == nil && elapsed >= 0 {
		epoch.observeTime(at, elapsed, &epoch.last)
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
	epoch.observeTime(at, 0, &epoch.lastFailed)
}

func (epoch *displayLogPageReadEpoch) observeTime(at time.Time, elapsed time.Duration, slot *atomic.Pointer[displayLogPageReadObservation]) {
	if epoch != currentDisplayLogPageReadEpoch(epoch.db) {
		return
	}
	observation := displayLogPageReadObservation{at: at, elapsed: elapsed}
	for {
		previous := slot.Load()
		if previous != nil && !at.After(previous.at) {
			return
		}
		if slot.CompareAndSwap(previous, &observation) {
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
	success, failure, _ = RecentClickHouseDisplayLogPageReadStatus(now)
	return success, failure
}

// RecentClickHouseDisplayLogPageReadStatus adds the successful page's SQL elapsed
// milliseconds (including pool waits and optional count), not a live health check.
// Timestamp and duration always come from one observation.
func RecentClickHouseDisplayLogPageReadStatus(now time.Time) (success, failure *time.Time, durationMS *int64) {
	return RecentClickHouseDisplayLogPageReadEvidence(now).status()
}

// Each lifetime is the remaining freshness of its own local observation, not
// a fresh five-minute allowance from the time the status response is sent.
type ClickHouseDisplayLogPageReadEvidence struct {
	SuccessAt          *time.Time
	FailureAt          *time.Time
	DurationMS         *int64
	SuccessRemainingMS *int64
	FailureRemainingMS *int64
}

func RecentClickHouseDisplayLogPageReadEvidence(now time.Time) ClickHouseDisplayLogPageReadEvidence {
	epoch := currentDisplayLogPageReadEpoch(LOG_DB)
	if epoch == nil {
		return ClickHouseDisplayLogPageReadEvidence{}
	}
	return epoch.recentEvidence(now, epoch.last.Load(), epoch.lastFailed.Load())
}

func (e ClickHouseDisplayLogPageReadEvidence) status() (success, failure *time.Time, durationMS *int64) {
	return e.SuccessAt, e.FailureAt, e.DurationMS
}

func (epoch *displayLogPageReadEpoch) recentEvidence(now time.Time, lastSuccess, lastFailure *displayLogPageReadObservation) ClickHouseDisplayLogPageReadEvidence {
	var evidence ClickHouseDisplayLogPageReadEvidence
	evidence.SuccessAt, evidence.SuccessRemainingMS = recentDisplayLogPageReadTime(now, lastSuccess)
	evidence.FailureAt, evidence.FailureRemainingMS = recentDisplayLogPageReadTime(now, lastFailure)
	if epoch != currentDisplayLogPageReadEpoch(epoch.db) {
		return ClickHouseDisplayLogPageReadEvidence{}
	}
	if evidence.SuccessAt != nil {
		ms := lastSuccess.elapsed.Milliseconds()
		evidence.DurationMS = &ms
	}
	return evidence
}

func recentDisplayLogPageReadTime(now time.Time, last *displayLogPageReadObservation) (*time.Time, *int64) {
	if last == nil {
		return nil, nil
	}
	// Use the original in-process time (including its monotonic reading)
	// for expiry; convert to a separate UTC value only for serialization.
	if age := now.Sub(last.at); age >= 0 && age < displayLogPageReadMaxAge {
		at := last.at.UTC()
		remaining := (displayLogPageReadMaxAge - age).Milliseconds()
		return &at, &remaining
	}
	return nil, nil
}
