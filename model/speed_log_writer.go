package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// SpeedLogSnapshot measures display-log delivery independently of accounting.
// Failed and dropped rows are never reported as written. This queue contains
// already redacted log rows, not credentials or upstream request bodies.
type SpeedLogSnapshot struct {
	Accepted      uint64 `json:"accepted"`
	Written       uint64 `json:"written"`
	Dropped       uint64 `json:"dropped"`
	Failed        uint64 `json:"failed"`
	Batches       uint64 `json:"batches"`
	FailedBatches uint64 `json:"failed_batches"`
	Pending       int64  `json:"pending"`
	Bytes         int64  `json:"buffered_bytes"`
	LastErrorAt   int64  `json:"last_error_at"`
}

type speedLogCounters struct {
	accepted, written, dropped, failed, batches, failedBatches atomic.Uint64
	pending, bytes, lastErrorAt, lastErrorReportedAt           atomic.Int64
}

var speedLogs speedLogCounters

func SpeedLogMetrics() SpeedLogSnapshot {
	return SpeedLogSnapshot{Accepted: speedLogs.accepted.Load(), Written: speedLogs.written.Load(),
		Dropped: speedLogs.dropped.Load(), Failed: speedLogs.failed.Load(), Batches: speedLogs.batches.Load(),
		FailedBatches: speedLogs.failedBatches.Load(), Pending: speedLogs.pending.Load(), Bytes: speedLogs.bytes.Load(),
		LastErrorAt: speedLogs.lastErrorAt.Load()}
}

type speedLogRow struct {
	log   Log
	bytes int64
}

type speedLogWriter struct {
	db, mainDB        *gorm.DB
	queue             chan speedLogRow
	done              chan struct{}
	mu                sync.RWMutex
	closed            bool
	batchSize         int
	interval, timeout time.Duration
	maxBytes          int64
	work              context.Context
	cancel            context.CancelFunc
}

var activeSpeedLogWriter atomic.Pointer[speedLogWriter]

// StartSpeedLogWriter installs a bounded, non-blocking producer and one bulk
// writer. Its returned stop function closes admission and drains accepted rows.
// Log storage never becomes a synchronous dependency of a relay settlement.
func StartSpeedLogWriter(parent context.Context) (func(context.Context) error, error) {
	if !common.SpeedBillingRuntimeEnabled() {
		return nil, nil
	}
	if parent == nil || parent.Err() != nil || LOG_DB == nil {
		return nil, errors.New("speed log writer requires a live parent and log database")
	}
	settings := []struct {
		name             string
		value, low, high int
	}{
		{"SPEED_LOG_QUEUE_CAPACITY", 32768, 1, 262144},
		{"SPEED_LOG_BATCH_SIZE", 512, 1, 2048},
		{"SPEED_LOG_FLUSH_MS", 100, 1, 5000},
		{"SPEED_LOG_WRITE_TIMEOUT_MS", 2000, 10, 30000},
		{"SPEED_LOG_BUFFER_MIB", 64, 1, 1024},
	}
	for i := range settings {
		if raw := os.Getenv(settings[i].name); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < settings[i].low || value > settings[i].high {
				return nil, fmt.Errorf("%s is outside the supported range", settings[i].name)
			}
			settings[i].value = value
		}
	}
	work, cancel := context.WithCancel(context.Background())
	w := &speedLogWriter{db: LOG_DB, mainDB: DB, queue: make(chan speedLogRow, settings[0].value), done: make(chan struct{}),
		batchSize: settings[1].value, interval: time.Duration(settings[2].value) * time.Millisecond,
		timeout: time.Duration(settings[3].value) * time.Millisecond, maxBytes: int64(settings[4].value) * 1024 * 1024,
		work: work, cancel: cancel}
	if !activeSpeedLogWriter.CompareAndSwap(nil, w) {
		cancel()
		return nil, errors.New("speed log writer already started")
	}
	go w.run()
	go func() {
		select {
		case <-parent.Done():
			w.closeAdmission()
		case <-w.done:
		}
	}()
	return w.stop, nil
}

func (w *speedLogWriter) closeAdmission() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.queue)
	}
	w.mu.Unlock()
}

func (w *speedLogWriter) stop(ctx context.Context) error {
	if ctx == nil {
		return errors.New("speed log drain requires a context")
	}
	w.closeAdmission()
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		w.cancel()
		return ctx.Err()
	}
}

func enqueueSpeedLog(log *Log) {
	w := activeSpeedLogWriter.Load()
	if w == nil || log == nil {
		speedLogs.dropped.Add(1)
		return
	}
	// Strings are immutable; copying the complete row detaches it from callers.
	// A byte budget also bounds unusually large model/error metadata, instead of
	// treating a fixed count of potentially huge rows as a memory bound.
	row := speedLogRow{log: *log}
	row.bytes = int64(512 + len(log.Content) + len(log.Other) + len(log.Username) + len(log.TokenName) +
		len(log.ModelName) + len(log.ChannelName) + len(log.Group) + len(log.Ip) + len(log.RequestId) + len(log.UpstreamRequestId))
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed || row.bytes > 1024*1024 {
		speedLogs.dropped.Add(1)
		return
	}
	for {
		before := speedLogs.bytes.Load()
		if row.bytes > w.maxBytes-before {
			speedLogs.dropped.Add(1)
			return
		}
		if speedLogs.bytes.CompareAndSwap(before, before+row.bytes) {
			break
		}
	}
	speedLogs.pending.Add(1)
	select {
	case w.queue <- row:
		speedLogs.accepted.Add(1)
	default:
		speedLogs.pending.Add(-1)
		speedLogs.bytes.Add(-row.bytes)
		speedLogs.dropped.Add(1)
	}
}

func (w *speedLogWriter) run() {
	defer close(w.done)
	defer w.cancel()
	defer activeSpeedLogWriter.CompareAndSwap(w, nil)
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	batch := make([]speedLogRow, 0, w.batchSize)
	for {
		select {
		case row, ok := <-w.queue:
			if !ok {
				w.writeBatch(batch)
				return
			}
			batch = append(batch, row)
			if len(batch) >= w.batchSize {
				w.writeBatch(batch)
				clear(batch)
				batch = batch[:0]
			}
		case <-ticker.C:
			if len(batch) > 0 {
				w.writeBatch(batch)
				clear(batch)
				batch = batch[:0]
			}
		case <-w.work.Done():
			w.closeAdmission()
			// A bounded shutdown timeout cancels an in-flight database write and
			// accounts for every remaining row without waiting on the sink again.
			for row := range w.queue {
				batch = append(batch, row)
				if len(batch) >= w.batchSize {
					w.finishBatch(batch, false)
					clear(batch)
					batch = batch[:0]
				}
			}
			w.finishBatch(batch, false)
			return
		}
	}
}

func (w *speedLogWriter) writeBatch(batch []speedLogRow) {
	if len(batch) == 0 {
		return
	}
	if w.work.Err() != nil {
		w.finishBatch(batch, false)
		return
	}
	rows := make([]Log, len(batch))
	for i := range batch {
		rows[i] = batch[i].log
	}
	w.completeDisplayNames(rows)
	ctx, cancel := context.WithTimeout(w.work, w.timeout)
	err := w.db.WithContext(ctx).Session(&gorm.Session{SkipDefaultTransaction: true}).CreateInBatches(&rows, len(rows)).Error
	cancel()
	speedLogs.batches.Add(1)
	if err != nil {
		speedLogs.failedBatches.Add(1)
		now := time.Now().Unix()
		speedLogs.lastErrorAt.Store(now)
		previous := speedLogs.lastErrorReportedAt.Load()
		if now-previous >= 5 && speedLogs.lastErrorReportedAt.CompareAndSwap(previous, now) {
			common.SysError("speed log batch write failed; display delivery counters record unconfirmed rows: " + common.MaskSensitiveLogInfo(err.Error()))
		}
	} else {
		users := make(map[int]struct{}, len(rows))
		for i := range rows {
			users[rows[i].UserId] = struct{}{}
		}
		for userID := range users {
			InvalidateLogStatistics(userID)
		}
	}
	// No retry after an ambiguous insert: display duplicates are avoided at
	// the cost of recording an unconfirmed batch as failed in this speed mode.
	w.finishBatch(batch, err == nil)
}

func (w *speedLogWriter) finishBatch(batch []speedLogRow, written bool) {
	if len(batch) == 0 {
		return
	}
	var bytes int64
	for i := range batch {
		bytes += batch[i].bytes
	}
	if written {
		speedLogs.written.Add(uint64(len(batch)))
	} else {
		speedLogs.failed.Add(uint64(len(batch)))
	}
	speedLogs.pending.Add(-int64(len(batch)))
	speedLogs.bytes.Add(-bytes)
}

// Task callbacks do not always carry display names. Resolve each missing ID at
// most once per batch; this optional enrichment never re-enters the relay path.
func (w *speedLogWriter) completeDisplayNames(rows []Log) {
	if w.mainDB == nil {
		return
	}
	userIDs, tokenIDs := make(map[int]struct{}), make(map[int]struct{})
	for i := range rows {
		if rows[i].Username == "" && rows[i].UserId > 0 {
			userIDs[rows[i].UserId] = struct{}{}
		}
		if rows[i].TokenName == "" && rows[i].TokenId > 0 {
			tokenIDs[rows[i].TokenId] = struct{}{}
		}
	}
	if len(userIDs)+len(tokenIDs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(w.work, min(w.timeout, 500*time.Millisecond))
	defer cancel()
	if len(userIDs) > 0 {
		ids := make([]int, 0, len(userIDs))
		for id := range userIDs {
			ids = append(ids, id)
		}
		var users []User
		if w.mainDB.WithContext(ctx).Select("id", "username").Where("id IN ?", ids).Find(&users).Error == nil {
			names := make(map[int]string, len(users))
			for i := range users {
				names[users[i].Id] = users[i].Username
			}
			for i := range rows {
				if rows[i].Username == "" {
					rows[i].Username = names[rows[i].UserId]
				}
			}
		}
	}
	if len(tokenIDs) > 0 {
		ids := make([]int, 0, len(tokenIDs))
		for id := range tokenIDs {
			ids = append(ids, id)
		}
		var tokens []Token
		if w.mainDB.WithContext(ctx).Select("id", "name").Where("id IN ?", ids).Find(&tokens).Error == nil {
			names := make(map[int]string, len(tokens))
			for i := range tokens {
				names[tokens[i].Id] = tokens[i].Name
			}
			for i := range rows {
				if rows[i].TokenName == "" {
					rows[i].TokenName = names[rows[i].TokenId]
				}
			}
		}
	}
}
