package model

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func logPagePGFixture(t testing.TB) *gorm.DB {
	t.Helper()
	db := newUserBenefitConfigFixture(t)
	previous := LOG_DB
	LOG_DB = db
	t.Cleanup(func() { LOG_DB = previous })
	require.NoError(t, db.AutoMigrate(&Log{}))
	return db
}

func TestLogPageSnapshotAndOwnershipPostgres(t *testing.T) {
	db := logPagePGFixture(t)
	require.NoError(t, db.Create(&[]Log{{UserId: 4, RequestId: "old", CreatedAt: 10}, {UserId: 4, RequestId: "newest", CreatedAt: 5}, {UserId: 5, RequestId: "foreign", CreatedAt: 20}}).Error)
	const callback = "test:log-page-snapshot"
	once := true
	cb := db.Callback().Query()
	require.NoError(t, cb.After("gorm:query").Register(callback, func(tx *gorm.DB) {
		if once && tx.Statement.Table == "logs" {
			once = false
			require.NoError(t, db.Create(&Log{UserId: 4, RequestId: "concurrent", CreatedAt: 30}).Error)
		}
	}))
	t.Cleanup(func() { require.NoError(t, cb.Remove(callback)) })
	rows, total, err := GetUserLogsWithContext(t.Context(), 4, LogFilter{}, 0, 1)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "newest", rows[0].RequestId)
	assert.EqualValues(t, 2, total)
	assert.False(t, once)
	rows, total, err = GetAllLogsWithContext(t.Context(), LogFilter{UserId: 4}, 1, 10)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "old", rows[0].RequestId)
	assert.EqualValues(t, 3, total)
	rows, total, err = GetUserLogsWithContext(t.Context(), 4, LogFilter{UserId: 5}, 0, 10)
	require.NoError(t, err)
	assert.Empty(t, rows)
	assert.Zero(t, total)
	rows, total, err = GetUserLogsWithContext(t.Context(), 4, LogFilter{}, 20, 5)
	require.NoError(t, err)
	assert.Empty(t, rows)
	assert.EqualValues(t, 3, total)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rows, total, err = GetUserLogsWithContext(ctx, 4, LogFilter{}, 0, 5)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, rows)
	assert.Zero(t, total)
}

func BenchmarkFilteredLogPagePostgres(b *testing.B) {
	db := logPagePGFixture(b)
	require.NoError(b, db.Exec(`INSERT INTO logs(user_id,model_name,created_at) SELECT 4, CASE WHEN i=32001 THEN 'only-match' ELSE 'ordinary' END,i FROM generate_series(1,40000)i`).Error)
	require.NoError(b, db.Exec("ANALYZE logs").Error)
	for _, tc := range []struct {
		name, pattern string
		skip          bool
		want          int64
	}{
		{"one_match", "%match", false, 1}, {"full_page", "ordinary", false, 39999}, {"skip_count", "ordinary", true, -1},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				rows, total, err := GetAllLogsWithContext(b.Context(), LogFilter{UserId: 4, ModelName: tc.pattern, SkipTotal: tc.skip}, 0, 20)
				if err != nil || len(rows) == 0 || total != tc.want {
					b.Fatalf("unexpected result %d %d %v", len(rows), total, err)
				}
			}
		})
	}
}

func seedLogExport(t testing.TB, db *gorm.DB, n int) {
	t.Helper()
	previous := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = previous })
	require.NoError(t, db.AutoMigrate(&Channel{}))
	require.NoError(t, db.Exec("INSERT INTO channels(id,name,key) SELECT i,'route-'||i,'fixture' FROM generate_series(1,?)i", n).Error)
	require.NoError(t, db.Exec("INSERT INTO logs (user_id,channel_id,request_id) SELECT 4,i,'known' FROM generate_series(1,?)i", n).Error)
	require.NoError(t, db.Create(&Log{UserId: 4, ChannelId: n + 1, RequestId: "removed"}).Error)
}

func TestAdminLogExportSingleConnectionPostgres(t *testing.T) {
	db := logPagePGFixture(t)
	seedLogExport(t, db, 4)
	pool, err := db.DB()
	require.NoError(t, err)
	// These unused channels must not be loaded into the export name map.
	require.NoError(t, db.Exec("INSERT INTO channels(id,name,key) SELECT i,'unused','fixture' FROM generate_series(100,199)i").Error)
	fetched := int64(-1)
	const callback = "test:export-channel-metadata"
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "channels" {
			fetched = tx.RowsAffected
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Query().Remove(callback)) })
	pool.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	// Fail the regression promptly even if the previous implementation attempts
	// a detached second checkout and therefore ignores ctx's deadline.
	rescue := time.AfterFunc(5*time.Second, func() { pool.SetMaxOpenConns(2) })
	defer rescue.Stop()
	seen := map[string]int{}
	err = StreamAllLogs(ctx, LogFilter{UserId: 4}, common.RoleAdminUser, func(row *Log) error {
		seen[row.ChannelName]++
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"route-1": 1, "route-2": 1, "route-3": 1, "route-4": 1, "": 1}, seen)
	assert.Zero(t, pool.Stats().WaitCount)
	assert.EqualValues(t, 4, fetched)
}

func BenchmarkAdminLogExportPostgres(b *testing.B) {
	db := logPagePGFixture(b)
	seedLogExport(b, db, 512)
	b.ReportAllocs()
	for b.Loop() {
		seen, named := 0, 0
		err := StreamAllLogs(b.Context(), LogFilter{UserId: 4}, common.RoleAdminUser, func(row *Log) error {
			seen++
			if row.ChannelName != "" {
				named++
			}
			return nil
		})
		if err != nil || seen != 513 || named != 512 {
			b.Fatalf("unexpected export: %d rows, %d names, %v", seen, named, err)
		}
	}
}
