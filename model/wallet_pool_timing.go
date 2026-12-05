package model

import (
	"database/sql"

	"gorm.io/gorm"
)

// walletPoolTiming observes only the same process-local database/sql pool used
// by this transaction. It never borrows a connection or executes SQL. Keep the
// pointer stable: consulting the mutable global DB at finish could compare two
// unrelated pools after replacement.
type walletPoolTiming struct {
	pool        *sql.DB
	beforeBegin walletPoolTimingSnapshot
	afterBegin  *walletPoolTimingSnapshot
}

// These are pool-wide snapshots, NOT this request's wait duration or a database
// gauge. Concurrent reservations, settlements, reports and other users of this
// pool all contribute to the counters. Sample windows overlap.
type walletPoolTimingReport struct {
	Scope       string                    `json:"scope"`
	BeforeBegin walletPoolTimingSnapshot  `json:"before_begin"`
	AfterBegin  *walletPoolTimingSnapshot `json:"after_begin,omitempty"`
	AfterReturn walletPoolTimingSnapshot  `json:"after_return"`
}

type walletPoolTimingSnapshot struct {
	MaxOpen        int   `json:"max_open"`
	Open           int   `json:"open"`
	InUse          int   `json:"in_use"`
	Idle           int   `json:"idle"`
	WaitCount      int64 `json:"wait_count"`
	WaitDurationUS int64 `json:"wait_duration_us"`
}

func newWalletPoolTiming(pool gorm.ConnPool) *walletPoolTiming {
	// PostgreSQL currently uses the direct *sql.DB with prepared statements
	// disabled. Do not unwrap unknown routers or call a connector hook: their
	// returned pool might differ from the pool which will execute the transaction.
	sqlPool, ok := pool.(*sql.DB)
	if !ok || sqlPool == nil {
		return nil
	}
	return &walletPoolTiming{pool: sqlPool, beforeBegin: walletPoolSnapshot(sqlPool.Stats())}
}

func (s *walletPoolTiming) enterTransaction() {
	if s != nil {
		snapshot := walletPoolSnapshot(s.pool.Stats())
		s.afterBegin = &snapshot
	}
}

func (s *walletPoolTiming) report() *walletPoolTimingReport {
	if s == nil {
		return nil
	}
	return &walletPoolTimingReport{
		Scope:       "process_shared_sql_pool",
		BeforeBegin: s.beforeBegin,
		AfterBegin:  s.afterBegin,
		AfterReturn: walletPoolSnapshot(s.pool.Stats()),
	}
}

func walletPoolSnapshot(stats sql.DBStats) walletPoolTimingSnapshot {
	return walletPoolTimingSnapshot{
		MaxOpen: stats.MaxOpenConnections, Open: stats.OpenConnections,
		InUse: stats.InUse, Idle: stats.Idle,
		WaitCount: stats.WaitCount, WaitDurationUS: stats.WaitDuration.Microseconds(),
	}
}
