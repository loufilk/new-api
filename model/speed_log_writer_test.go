package model

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func setupSpeedLogPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires disposable loopback PostgreSQL 18.6/18.7")
	}
	require.True(t, common.UsingMainDatabase(common.DatabaseTypePostgreSQL))
	pool, err := DB.DB()
	require.NoError(t, err)
	conn, err := pool.Conn(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn, PreferSimpleProtocol: true}), &gorm.Config{
		DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.Exec("CREATE TEMP TABLE logs (LIKE public.logs INCLUDING ALL)").Error)
	t.Cleanup(func() { require.NoError(t, db.Exec("DROP TABLE IF EXISTS pg_temp.logs").Error) })
	previousDB, previousConfig := LOG_DB, common.SpeedBillingConfigSnapshot()
	LOG_DB = db
	require.NoError(t, common.SetSpeedBillingConfig(common.DefaultSpeedBillingConfig()))
	t.Cleanup(func() {
		LOG_DB = previousDB
		require.NoError(t, common.SetSpeedBillingConfig(previousConfig))
	})
	return db
}

func TestSpeedLogPostgresQueueDoesNotWaitForSinkAndDrains(t *testing.T) {
	db := setupSpeedLogPostgres(t)
	t.Setenv("SPEED_LOG_QUEUE_CAPACITY", "8")
	t.Setenv("SPEED_LOG_BATCH_SIZE", "1")
	t.Setenv("SPEED_LOG_FLUSH_MS", "5000")
	t.Setenv("SPEED_LOG_WRITE_TIMEOUT_MS", "2000")
	entered, release := make(chan struct{}), make(chan struct{})
	var first, releaseOnce sync.Once
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register("speed-log-block", func(tx *gorm.DB) {
		first.Do(func() {
			close(entered)
			select {
			case <-release:
			case <-tx.Statement.Context.Done():
			}
		})
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		_ = db.Callback().Create().Remove("speed-log-block")
	})
	before := SpeedLogMetrics()
	stop, err := StartSpeedLogWriter(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, stop(ctx))
	})
	row := Log{UserId: 3, Username: "synthetic-log", CreatedAt: 100, Type: LogTypeConsume, RequestId: "speed-blocked-first"}
	require.NoError(t, createLog(&row))
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("writer did not reach the blocked sink")
	}
	begin := time.Now()
	for range 64 {
		require.NoError(t, createLog(&row))
	}
	require.Less(t, time.Since(begin), 250*time.Millisecond, "relay enqueue must not wait for a database callback")
	during := SpeedLogMetrics()
	require.EqualValues(t, 9, during.Accepted-before.Accepted)
	require.EqualValues(t, 56, during.Dropped-before.Dropped)
	require.EqualValues(t, 9, during.Pending-before.Pending)
	releaseOnce.Do(func() { close(release) })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, stop(ctx))
	after := SpeedLogMetrics()
	require.EqualValues(t, 9, after.Written-before.Written)
	require.Equal(t, before.Pending, after.Pending)
	require.Equal(t, before.Bytes, after.Bytes)
	var count int64
	require.NoError(t, db.Model(&Log{}).Count(&count).Error)
	require.EqualValues(t, 9, count)
	// A closed writer drops explicitly rather than reintroducing synchronous SQL.
	require.NoError(t, createLog(&row))
	require.Equal(t, after.Dropped+1, SpeedLogMetrics().Dropped)
}

func TestBillingHotSwitchStartsLogWriterBeforeFirstSpeedRequest(t *testing.T) {
	db := setupSpeedLogPostgres(t)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.Enabled, cfg.HotSwitchEnabled = false, true
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	t.Setenv("SPEED_LOG_QUEUE_CAPACITY", "8")
	t.Setenv("SPEED_LOG_BATCH_SIZE", "8")
	t.Setenv("SPEED_LOG_FLUSH_MS", "5000")
	before := SpeedLogMetrics()
	stop, err := StartSpeedLogWriter(context.Background())
	require.NoError(t, err)
	require.NotNil(t, stop)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, stop(ctx))
	})
	require.NoError(t, createLogWithBillingMode(&Log{UserId: 3, Type: LogTypeConsume,
		CreatedAt: 100, RequestId: "hot-switch-first-speed-log"}, common.BillingModeSpeedFirst))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, stop(ctx))
	after := SpeedLogMetrics()
	require.Equal(t, before.Written+1, after.Written)
	require.Equal(t, before.Dropped, after.Dropped)
	var count int64
	require.NoError(t, db.Model(&Log{}).Where("request_id = ?", "hot-switch-first-speed-log").Count(&count).Error)
	require.EqualValues(t, 1, count)
	require.False(t, common.SpeedBillingEnabled(), "writing a pinned speed log must not change the startup baseline")
}

func TestSpeedLogPostgresBulkFailureIsAccountedAndDoesNotRetry(t *testing.T) {
	db := setupSpeedLogPostgres(t)
	t.Setenv("SPEED_LOG_QUEUE_CAPACITY", "16")
	t.Setenv("SPEED_LOG_BATCH_SIZE", "16")
	t.Setenv("SPEED_LOG_FLUSH_MS", "5000")
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register("speed-log-fail", func(tx *gorm.DB) {
		tx.AddError(errors.New("synthetic sink unavailable"))
	}))
	t.Cleanup(func() { _ = db.Callback().Create().Remove("speed-log-fail") })
	before := SpeedLogMetrics()
	stop, err := StartSpeedLogWriter(context.Background())
	require.NoError(t, err)
	for range 10 {
		require.NoError(t, createLog(&Log{UserId: 1, Username: "synthetic-log", Type: LogTypeConsume, CreatedAt: 100}))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, stop(ctx))
	after := SpeedLogMetrics()
	require.EqualValues(t, 10, after.Failed-before.Failed)
	require.EqualValues(t, 1, after.FailedBatches-before.FailedBatches)
	require.Equal(t, before.Written, after.Written)
	require.Equal(t, before.Pending, after.Pending)
	require.Equal(t, before.Bytes, after.Bytes)
	var count int64
	require.NoError(t, db.Model(&Log{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestSpeedLogIPPreferenceUsesOwnedAuthenticationSnapshot(t *testing.T) {
	previous := common.SpeedBillingConfigSnapshot()
	require.NoError(t, common.SetSpeedBillingConfig(common.DefaultSpeedBillingConfig()))
	t.Cleanup(func() { require.NoError(t, common.SetSpeedBillingConfig(previous)) })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("id", 91)
	require.False(t, shouldRecordRequestLogIP(c, 91))
	common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{RecordIpLog: true})
	require.True(t, shouldRecordRequestLogIP(c, 91))
	require.False(t, shouldRecordRequestLogIP(c, 92))
	require.False(t, shouldRecordRequestLogIP(nil, 91))
}

func TestSpeedUsageLogsDoNotDuplicateLegacyStatistics(t *testing.T) {
	previousConfig := common.SpeedBillingConfigSnapshot()
	previousExport, previousLog := common.DataExportEnabled, common.LogConsumeEnabled
	require.NoError(t, common.SetSpeedBillingConfig(common.DefaultSpeedBillingConfig()))
	common.DataExportEnabled, common.LogConsumeEnabled = true, true
	CacheQuotaDataLock.Lock()
	previousCache := CacheQuotaData
	CacheQuotaData = make(map[string]*QuotaData)
	CacheQuotaDataLock.Unlock()
	t.Cleanup(func() {
		require.NoError(t, common.SetSpeedBillingConfig(previousConfig))
		common.DataExportEnabled, common.LogConsumeEnabled = previousExport, previousLog
		CacheQuotaDataLock.Lock()
		CacheQuotaData = previousCache
		CacheQuotaDataLock.Unlock()
	})
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	c.Set("id", 91)
	c.Set("username", "synthetic-speed-user")
	RecordConsumeLog(c, 91, RecordConsumeLogParams{ModelName: "synthetic", Quota: 7, PromptTokens: 8, CompletionTokens: 9})
	RecordTaskBillingLog(RecordTaskBillingLogParams{UserId: 91, ModelName: "synthetic", Quota: 7, LogType: LogTypeConsume, OperationID: "speed:task:synthetic"})
	CacheQuotaDataLock.Lock()
	count := len(CacheQuotaData)
	CacheQuotaDataLock.Unlock()
	require.Zero(t, count, "speed events already own the PG usage bucket")
}
