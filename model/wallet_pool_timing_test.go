package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type walletPoolNoIOConnector struct{ opened atomic.Int32 }

func (c *walletPoolNoIOConnector) Connect(context.Context) (driver.Conn, error) {
	c.opened.Add(1)
	return nil, errors.New("wallet pool timing must not open connections")
}

func (c *walletPoolNoIOConnector) Driver() driver.Driver { return c }

func (c *walletPoolNoIOConnector) Open(string) (driver.Conn, error) {
	c.opened.Add(1)
	return nil, errors.New("wallet pool timing must not open connections")
}

func TestWalletPoolTimingDoesNotBorrowOrQuery(t *testing.T) {
	connector := &walletPoolNoIOConnector{}
	pool := sql.OpenDB(connector)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	pool.SetMaxOpenConns(7)

	timing := newWalletPoolTiming(pool)
	require.NotNil(t, timing)
	beforeCallback := timing.report()
	require.NotNil(t, beforeCallback)
	assert.Nil(t, beforeCallback.AfterBegin, "BEGIN may fail before the callback")
	assert.Equal(t, "process_shared_sql_pool", beforeCallback.Scope)
	assert.Equal(t, 7, beforeCallback.BeforeBegin.MaxOpen)

	timing.enterTransaction()
	afterCallback := timing.report()
	require.NotNil(t, afterCallback.AfterBegin)
	assert.Equal(t, beforeCallback.BeforeBegin, *afterCallback.AfterBegin)
	assert.Equal(t, beforeCallback.BeforeBegin, afterCallback.AfterReturn)
	assert.Zero(t, connector.opened.Load())

	encoded, err := common.Marshal(afterCallback)
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, common.Unmarshal(encoded, &fields))
	assert.Len(t, fields, 4)
	for _, name := range []string{"before_begin", "after_begin", "after_return"} {
		values, ok := fields[name].(map[string]any)
		require.True(t, ok)
		assert.Len(t, values, 6, "fixed numeric schema, not request/SQL/error labels")
		for _, key := range []string{"max_open", "open", "in_use", "idle", "wait_count", "wait_duration_us"} {
			assert.Contains(t, values, key)
		}
	}
}

func TestWalletPoolTimingSkipsUnknownPoolAndTypedNil(t *testing.T) {
	var absent *sql.DB
	assert.Nil(t, newWalletPoolTiming(nil))
	assert.Nil(t, newWalletPoolTiming(absent))
	// A wrapper may route BEGIN to a different pool. Never unwrap it and assume
	// its embedded DB is the transaction's pool, even if it exposes DB().
	wrapped := struct{ gorm.ConnPool }{}
	assert.Nil(t, newWalletPoolTiming(wrapped))
	var disabled *walletPoolTiming
	disabled.enterTransaction()
	assert.Nil(t, disabled.report())
}

func TestWalletPoolTimingPreservesPoolWideCounters(t *testing.T) {
	// Several concurrent callers can contribute more waiting time than the
	// sampled transaction's elapsed wall time. Preserve the absolute counters;
	// do not clamp, divide, subtract them from latency or attribute them to a Key.
	stats := sql.DBStats{
		MaxOpenConnections: 32, OpenConnections: 32, InUse: 31, Idle: 1,
		WaitCount: 120, WaitDuration: 15*time.Second + 321*time.Microsecond,
	}
	snapshot := walletPoolSnapshot(stats)
	assert.Equal(t, walletPoolTimingSnapshot{
		MaxOpen: 32, Open: 32, InUse: 31, Idle: 1,
		WaitCount: 120, WaitDurationUS: 15_000_321,
	}, snapshot)
}

func TestWalletPoolTimingRemainsNestedInTransactionReport(t *testing.T) {
	connector := &walletPoolNoIOConnector{}
	pool := sql.OpenDB(connector)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	poolTiming := newWalletPoolTiming(pool)
	now := time.Now()
	timing := &walletLockTiming{
		operation: "reservation", started: now, entered: now.Add(time.Millisecond),
		callbackReturned: now.Add(2 * time.Millisecond), poolTiming: poolTiming,
	}
	poolTiming.enterTransaction()
	report := timing.report(now.Add(3*time.Millisecond), false)
	require.NotNil(t, report.ProcessPool)
	require.NotNil(t, report.ProcessPool.AfterBegin)
	assert.False(t, report.CommitAcknowledged)
	assert.Nil(t, report.WalletLockQueryUS)
	assert.EqualValues(t, 3_000, report.TxReturnUS)
	assert.Equal(t, report.TxReturnUS, *report.PoolAndBeginUS+*report.TransactionCallbackUS+*report.CallbackToTxReturnUS)
	assert.Zero(t, connector.opened.Load())
	withoutPool := (&walletLockTiming{operation: "reservation", started: now}).report(now, false)
	assert.Nil(t, withoutPool.ProcessPool)
}
