package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"maps"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// This driver fixture exercises database/sql's real cancellation/pool behavior
// without opening a database connection. It is not PostgreSQL qualification.
type optionContextRows struct {
	remaining []*Option
	finalErr  error
}

func (*optionContextRows) Columns() []string { return []string{"key", "value"} }
func (*optionContextRows) Close() error      { return nil }
func (r *optionContextRows) Next(dst []driver.Value) error {
	if len(r.remaining) == 0 {
		if r.finalErr != nil {
			return r.finalErr
		}
		return io.EOF
	}
	dst[0], dst[1] = r.remaining[0].Key, r.remaining[0].Value
	r.remaining = r.remaining[1:]
	return nil
}

func useOptionContextDB(t *testing.T, query func(context.Context, string, []driver.NamedValue) (driver.Rows, error)) *sql.DB {
	t.Helper()
	// Reuse the existing context-aware connector, whose only operation is QueryContext.
	pool := sql.OpenDB(&syncContextConnector{query: query})
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	previous := DB
	DB = db
	t.Cleanup(func() { DB = previous; require.NoError(t, pool.Close()) })
	return pool
}

func TestAllOptionContextPreservesReadAndLegacyWrapper(t *testing.T) {
	want := []*Option{{Key: "RetryTimes", Value: "2"}, {Key: "SystemName", Value: "snapshot"}}
	calls := 0
	useOptionContextDB(t, func(ctx context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
		calls++
		require.NoError(t, ctx.Err())
		_, bounded := ctx.Deadline()
		assert.False(t, bounded, "the compatibility wrapper must not introduce a deadline")
		return &optionContextRows{remaining: want}, nil
	})
	for _, read := range []func() ([]*Option, error){AllOption, func() ([]*Option, error) {
		return AllOptionContext(context.Background())
	}} {
		got, err := read()
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	assert.Equal(t, 2, calls)
}

func TestAllOptionContextRejectsPreCancelledOrExpiredRead(t *testing.T) {
	previous := DB
	DB = nil // An already-cancelled read must not even inspect the database handle.
	t.Cleanup(func() { DB = previous })
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, expire := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer expire()
	for _, ctx := range []context.Context{cancelled, expired} {
		options, err := AllOptionContext(ctx)
		require.ErrorIs(t, err, ctx.Err())
		assert.Nil(t, options)
	}
}

func TestAllOptionContextCancelsDriverQuery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	useOptionContextDB(t, func(got context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
		assert.Same(t, ctx, got)
		cancel()
		require.ErrorIs(t, got.Err(), context.Canceled)
		return nil, got.Err()
	})
	_, err := AllOptionContext(ctx)
	require.ErrorIs(t, err, context.Canceled)
}

func TestAllOptionContextDeadlineCancelsPoolWait(t *testing.T) {
	pool := useOptionContextDB(t, func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
		t.Error("an occupied pool must not dispatch the option query")
		return nil, errors.New("unexpected query")
	})
	pool.SetMaxOpenConns(1)
	occupied, err := pool.Conn(context.Background())
	require.NoError(t, err)
	defer occupied.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err = AllOptionContext(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, int64(1), pool.Stats().WaitCount)
}

func TestOptionReloadReadFailureDoesNotApplyPartialSnapshot(t *testing.T) {
	readErr := errors.New("option snapshot read failed")
	for _, mode := range []string{"query-error", "row-error", "pre-cancel", "pool-deadline", "cancel-after-read"} {
		t.Run(mode, func(t *testing.T) {
			common.OptionMapRWMutex.Lock()
			previousOptions := common.OptionMap
			common.OptionMap = map[string]string{"RetryTimes": "2", "snapshot-sentinel": "old"}
			wantOptions := maps.Clone(common.OptionMap)
			common.OptionMapRWMutex.Unlock()
			previousPolicy := requestPolicySnapshot.Load()
			previousInvalid := groupConfigRuntimeInvalid.Swap(false)
			previousVersion, previousInitialized := groupConfigAppliedVersion.Load(), groupConfigVersionInitialized.Load()
			previousMarket, previousBuckets := marketRuntime.Load(), groupRateLimitBuckets.Load()
			t.Cleanup(func() {
				common.OptionMapRWMutex.Lock()
				common.OptionMap = previousOptions
				common.OptionMapRWMutex.Unlock()
				requestPolicySnapshot.Store(previousPolicy)
				groupConfigRuntimeInvalid.Store(previousInvalid)
				groupConfigAppliedVersion.Store(previousVersion)
				groupConfigVersionInitialized.Store(previousInitialized)
				marketRuntime.Store(previousMarket)
				groupRateLimitBuckets.Store(previousBuckets)
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			pool := useOptionContextDB(t, func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				if mode == "pre-cancel" || mode == "pool-deadline" {
					t.Error("cancelled or pool-blocked reload must not reach the query")
					return nil, errors.New("unexpected query")
				}
				// Reading outside any of these locks could overwrite a newer unversioned write.
				for _, mu := range []interface {
					TryLock() bool
					Unlock()
				}{&requestPolicyOptionMutex, &groupConfigRuntimeMutex, &passkeyOptionMutex, &modelSquareOptionMu} {
					acquired := mu.TryLock()
					if acquired {
						mu.Unlock()
					}
					assert.False(t, acquired, "all option writer locks must cover the SELECT")
				}
				if mode == "query-error" {
					return nil, readErr
				}
				rows := &optionContextRows{remaining: []*Option{{Key: "RetryTimes", Value: "7"}, {Key: "snapshot-sentinel", Value: "new"}}}
				if mode == "row-error" {
					rows.finalErr = readErr
				}
				return rows, nil
			})
			wantErr := readErr
			switch mode {
			case "pre-cancel":
				cancel()
				wantErr = context.Canceled
			case "pool-deadline":
				pool.SetMaxOpenConns(1)
				occupied, err := pool.Conn(context.Background())
				require.NoError(t, err)
				defer occupied.Close()
				bounded, expire := context.WithTimeout(ctx, 20*time.Millisecond)
				defer expire()
				ctx = bounded
				wantErr = context.DeadlineExceeded
			case "cancel-after-read":
				// A completed query is not accepted if cancellation wins before the read returns.
				require.NoError(t, DB.Callback().Query().After("gorm:query").Register("fixture:cancel-option-read", func(*gorm.DB) { cancel() }))
				wantErr = context.Canceled
			}
			err := LoadOptionsFromDatabaseContext(ctx)
			require.ErrorIs(t, err, wantErr)
			common.OptionMapRWMutex.RLock()
			gotOptions := maps.Clone(common.OptionMap)
			common.OptionMapRWMutex.RUnlock()
			assert.Equal(t, wantOptions, gotOptions)
			assert.True(t, groupConfigRuntimeInvalid.Load(), "preserve existing failed-read fencing")
			assert.Equal(t, previousVersion, groupConfigAppliedVersion.Load())
			assert.Equal(t, previousInitialized, groupConfigVersionInitialized.Load())
			assert.Same(t, previousMarket, marketRuntime.Load())
			assert.Same(t, previousBuckets, groupRateLimitBuckets.Load())
			// The existing deferred refresh remains, but it derives only the old policy.
			assert.Equal(t, 2, CurrentRequestPolicy().RetryTimes)
		})
	}
}
