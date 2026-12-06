package model

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// These tests run only with the existing explicitly selected disposable
// PostgreSQL fixture. A connection-local table keeps retention away from every
// persistent log row, even when the rest of the package shares the fixture.
func setupLogRetentionPostgresFixture(t *testing.T) *gorm.DB {
	t.Helper()
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" ||
		!common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires disposable PostgreSQL 18.6 TEST_MODEL_POSTGRES_DSN")
	}
	pool, err := DB.DB()
	require.NoError(t, err)
	conn, err := pool.Conn(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })

	db, err := gorm.Open(postgres.New(postgres.Config{
		Conn: conn, PreferSimpleProtocol: true,
	}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	var version int
	require.NoError(t, db.Raw("SHOW server_version_num").Scan(&version).Error)
	require.Equal(t, 180006, version, "this regression is pinned to PostgreSQL 18.6")

	require.NoError(t, db.Exec("CREATE TEMP TABLE logs (LIKE public.logs INCLUDING ALL)").Error)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, db.WithContext(ctx).Exec("DROP TABLE IF EXISTS pg_temp.logs").Error)
	})
	var shadows bool
	require.NoError(t, db.Raw("SELECT to_regclass('logs') = to_regclass('pg_temp.logs')").Scan(&shadows).Error)
	require.True(t, shadows, "retention must resolve only the connection-local fixture")

	previous := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = previous })
	return db
}

func TestLogRetentionPostgresBoundedStableBatches(t *testing.T) {
	db := setupLogRetentionPostgresFixture(t)
	rows := []Log{
		{Id: 1, CreatedAt: 90}, {Id: 2, CreatedAt: 80}, {Id: 3, CreatedAt: 80},
		{Id: 4, CreatedAt: 95}, {Id: 5, CreatedAt: 99},
		{Id: 6, CreatedAt: 100}, {Id: 7, CreatedAt: 101},
	}
	require.NoError(t, db.Create(&rows).Error)
	before := LogStatisticsEpoch(0)
	n, err := DeleteOldLogBatch(t.Context(), 100, 2)
	require.NoError(t, err)
	require.EqualValues(t, 2, n, "the PostgreSQL DELETE must honor the batch size")
	var ids []int
	require.NoError(t, db.Model(&Log{}).Order("id ASC").Pluck("id", &ids).Error)
	require.Equal(t, []int{1, 4, 5, 6, 7}, ids, "oldest created_at, then id, determines the batch")
	require.Equal(t, before[0]+1, LogStatisticsEpoch(0)[0])

	for _, expected := range []int64{2, 1, 0} {
		epoch := LogStatisticsEpoch(0)
		n, err = DeleteOldLogBatch(t.Context(), 100, 2)
		require.NoError(t, err)
		require.Equal(t, expected, n)
		if expected == 0 {
			require.Equal(t, epoch, LogStatisticsEpoch(0), "an empty pass must not invalidate statistics")
		} else {
			require.Equal(t, epoch[0]+1, LogStatisticsEpoch(0)[0])
		}
	}
	ids = nil
	require.NoError(t, db.Model(&Log{}).Order("id ASC").Pluck("id", &ids).Error)
	require.Equal(t, []int{6, 7}, ids, "the cutoff is exclusive and newer logs survive")
}

func TestLogRetentionPostgresDefaultBatchLimit(t *testing.T) {
	for _, limit := range []int{0, -1} {
		t.Run(map[int]string{0: "zero", -1: "negative"}[limit], func(t *testing.T) {
			db := setupLogRetentionPostgresFixture(t)
			rows := make([]Log, 103)
			for i := range rows {
				rows[i] = Log{Id: i + 1, CreatedAt: 99}
			}
			rows[101].CreatedAt = 100
			rows[102].CreatedAt = 101
			require.NoError(t, db.Create(&rows).Error)
			n, err := DeleteOldLogBatch(t.Context(), 100, limit)
			require.NoError(t, err)
			require.EqualValues(t, 100, n, "nonpositive limits retain the existing default of 100")
			n, err = DeleteOldLogBatch(t.Context(), 100, limit)
			require.NoError(t, err)
			require.EqualValues(t, 1, n)
			var ids []int
			require.NoError(t, db.Model(&Log{}).Order("id ASC").Pluck("id", &ids).Error)
			require.Equal(t, []int{102, 103}, ids)
		})
	}
}

func TestLogRetentionPostgresCancellationDoesNotClaimDeletion(t *testing.T) {
	db := setupLogRetentionPostgresFixture(t)
	rows := []Log{{Id: 1, CreatedAt: 99}, {Id: 2, CreatedAt: 99}, {Id: 3, CreatedAt: 100}}
	require.NoError(t, db.Create(&rows).Error)
	before := LogStatisticsEpoch(0)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	n, err := DeleteOldLogBatch(ctx, 100, 1)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, n)
	require.Equal(t, before, LogStatisticsEpoch(0))

	// Hit cancellation after the entry guard and after GORM opened the real
	// transaction, but before the DELETE can succeed. No SQL result is faked.
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	const hook = "test:log-retention-cancel-before-delete"
	reached := false
	require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "logs" {
			reached = true
			cancel()
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Delete().Remove(hook) })
	n, err = DeleteOldLogBatch(ctx, 100, 1)
	require.True(t, reached)
	require.Error(t, err)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	require.Zero(t, n)
	require.Equal(t, before, LogStatisticsEpoch(0))
	require.NoError(t, db.Callback().Delete().Remove(hook))
	var ids []int
	require.NoError(t, db.Model(&Log{}).Order("id ASC").Pluck("id", &ids).Error)
	require.Equal(t, []int{1, 2, 3}, ids, "both cancellation paths leave every fixture row intact")

	n, err = DeleteOldLogBatch(t.Context(), 100, 1)
	require.NoError(t, err)
	require.EqualValues(t, 1, n, "a fresh task can resume after cancellation")
}
