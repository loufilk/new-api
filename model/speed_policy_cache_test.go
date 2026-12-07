package model

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSpeedPolicyCacheCoalescesAndSeparatesIdentities(t *testing.T) {
	cache := newSpeedPolicyCache[int]()
	database := &gorm.DB{}
	var calls atomic.Int64
	entered, release := make(chan struct{}), make(chan struct{})
	load := func(context.Context, *gorm.DB, int) (int, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return 7, nil
	}
	var workers sync.WaitGroup
	values, errs := make(chan int, 32), make(chan error, 32)
	for range 32 {
		workers.Go(func() {
			value, err := cache.get(t.Context(), database, 31, load)
			values <- value
			errs <- err
		})
	}
	<-entered
	close(release)
	workers.Wait()
	close(values)
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	for value := range values {
		require.Equal(t, 7, value)
	}
	require.EqualValues(t, 1, calls.Load())
	_, err := cache.get(t.Context(), database, 32, load)
	require.NoError(t, err)
	_, err = cache.get(t.Context(), &gorm.DB{}, 31, load)
	require.NoError(t, err)
	require.EqualValues(t, 3, calls.Load(), "different users and database handles must never share policy")
}

func TestSpeedPolicyCacheExpiryAndInvalidationNeverFallBackToStalePolicy(t *testing.T) {
	cache := newSpeedPolicyCache[int]()
	database := &gorm.DB{}
	value, err := cache.get(t.Context(), database, 4, func(context.Context, *gorm.DB, int) (int, error) { return 8, nil })
	require.NoError(t, err)
	require.Equal(t, 8, value)
	cache.mu.Lock()
	for key, entry := range cache.entries {
		entry.expires = time.Now().Add(-time.Second)
		cache.entries[key] = entry
	}
	cache.mu.Unlock()
	unavailable := errors.New("synthetic policy read failure")
	value, err = cache.get(t.Context(), database, 4, func(context.Context, *gorm.DB, int) (int, error) { return 0, unavailable })
	require.ErrorIs(t, err, unavailable)
	require.Zero(t, value)
	_, err = cache.get(t.Context(), database, 4, func(context.Context, *gorm.DB, int) (int, error) { return 9, nil })
	require.NoError(t, err)
	cache.invalidate()
	value, err = cache.get(t.Context(), database, 4, func(context.Context, *gorm.DB, int) (int, error) { return 10, nil })
	require.NoError(t, err)
	require.Equal(t, 10, value)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = cache.get(cancelled, database, 4, func(context.Context, *gorm.DB, int) (int, error) { return 0, nil })
	require.ErrorIs(t, err, context.Canceled)
}

func TestSpeedPolicyCacheInvalidationDoesNotPublishOldInFlightRead(t *testing.T) {
	cache := newSpeedPolicyCache[int]()
	database := &gorm.DB{}
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := cache.get(t.Context(), database, 4, func(context.Context, *gorm.DB, int) (int, error) {
			close(entered)
			<-release
			return 1, nil
		})
		done <- err
	}()
	<-entered
	cache.invalidate()
	close(release)
	require.NoError(t, <-done)
	value, err := cache.get(t.Context(), database, 4, func(context.Context, *gorm.DB, int) (int, error) { return 2, nil })
	require.NoError(t, err)
	require.Equal(t, 2, value)
}

func TestSpeedGroupConfigSnapshotAvoidsPrimaryReadsAndKeepsLocalFence(t *testing.T) {
	previousConfig := common.SpeedBillingConfigSnapshot()
	previousVersion, previousInitialized, previousInvalid := groupConfigAppliedVersion.Load(), groupConfigVersionInitialized.Load(), groupConfigRuntimeInvalid.Load()
	require.NoError(t, common.SetSpeedBillingConfig(common.DefaultSpeedBillingConfig()))
	previousDB := DB
	DB = nil // A snapshot read must not try to use the primary database.
	groupConfigAppliedVersion.Store(42)
	groupConfigVersionInitialized.Store(true)
	groupConfigRuntimeInvalid.Store(false)
	t.Cleanup(func() {
		DB = previousDB
		groupConfigAppliedVersion.Store(previousVersion)
		groupConfigVersionInitialized.Store(previousInitialized)
		groupConfigRuntimeInvalid.Store(previousInvalid)
		require.NoError(t, common.SetSpeedBillingConfig(previousConfig))
	})
	guard, err := BeginGroupConfigRead(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, 42, guard.Version)
	require.NoError(t, guard.Finish())
	groupConfigRuntimeInvalid.Store(true)
	_, err = BeginGroupConfigRead(t.Context())
	require.ErrorIs(t, err, ErrGroupConfigChanged)
	groupConfigRuntimeInvalid.Store(false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = BeginGroupConfigRead(ctx)
	require.ErrorIs(t, err, context.Canceled)
}

func TestSpeedCallInterceptionNegativeCachePostgres(t *testing.T) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires disposable loopback PostgreSQL 18.6/18.7")
	}
	require.NoError(t, DB.AutoMigrate(&UserCallInterception{}))
	previousConfig := common.SpeedBillingConfigSnapshot()
	require.NoError(t, common.SetSpeedBillingConfig(common.DefaultSpeedBillingConfig()))
	speedCallInterceptionCache.invalidate()
	t.Cleanup(func() {
		require.NoError(t, common.SetSpeedBillingConfig(previousConfig))
		speedCallInterceptionCache.invalidate()
	})
	userID := 799591
	require.NoError(t, DB.Where("user_id = ?", userID).Delete(&UserCallInterception{}).Error)
	t.Cleanup(func() { require.NoError(t, DB.Where("user_id = ?", userID).Delete(&UserCallInterception{}).Error) })
	var queries atomic.Int64
	require.NoError(t, DB.Callback().Query().After("gorm:query").Register("speed-interception-query-count", func(tx *gorm.DB) {
		if tx.Statement.Table == "user_call_interceptions" {
			queries.Add(1)
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove("speed-interception-query-count") })
	for range 50 {
		policy, err := GetUserCallInterception(userID)
		require.NoError(t, err)
		require.False(t, policy.Enabled)
		policy.Enabled = true // Callers must not mutate the shared cached value.
	}
	require.EqualValues(t, 1, queries.Load())
	require.NoError(t, DB.Create(&UserCallInterception{UserID: userID, Enabled: true, Reply: "synthetic reply", Revision: 1}).Error)
	speedCallInterceptionCache.invalidate()
	policy, err := GetUserCallInterception(userID)
	require.NoError(t, err)
	require.True(t, policy.Enabled)
	require.EqualValues(t, 2, queries.Load())
}
