package model

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestLogRefreshPostgresMixedUpstreamIDs(t *testing.T) {
	db := setupSpeedLogPostgres(t)
	t.Setenv("SPEED_LOG_BATCH_SIZE", "8")
	t.Setenv("SPEED_LOG_FLUSH_MS", "5000")
	before := SpeedLogMetrics()
	stop, err := StartSpeedLogWriter(t.Context())
	require.NoError(t, err)
	require.NotNil(t, stop)
	t.Cleanup(func() { require.NoError(t, stop(context.Background())) })

	joined := strings.Repeat("abcdefgh-0123-4567-89ab-cdef01234567, ", 4)
	values := []string{"normal", strings.Repeat("界", 128), joined + "a", joined + "b", "bad\x00id", "bad\xffid"}
	for i, id := range values {
		row := &Log{UserId: 7, Username: "fixture", Type: LogTypeConsume, CreatedAt: 100, UpstreamRequestId: id, Quota: i + 1}
		require.NoError(t, createLogWithBillingMode(row, common.BillingModeSpeedFirst))
	}
	require.NoError(t, stop(t.Context()))
	after := SpeedLogMetrics()
	assert.EqualValues(t, len(values), after.Written-before.Written)
	assert.Equal(t, before.Failed, after.Failed)

	for i, id := range values {
		filter := LogFilter{UserId: 7, UpstreamRequestId: id}
		rows, total, err := GetAllLogs(filter, 0, 10)
		require.NoError(t, err)
		require.EqualValues(t, 1, total)
		require.Len(t, rows, 1)
		assert.Equal(t, i+1, rows[0].Quota)
		if i < 2 {
			assert.Equal(t, id, rows[0].UpstreamRequestId)
		} else {
			assert.Regexp(t, "^sha256:[0-9a-f]{64}$", rows[0].UpstreamRequestId)
		}
	}

	strict := &Log{UserId: 9, Type: LogTypeError, UpstreamRequestId: joined + "a"}
	require.NoError(t, createLogWithBillingMode(strict, common.BillingModeStrict))
	var count int64
	require.NoError(t, db.Model(&Log{}).Where("upstream_request_id = ?", strict.UpstreamRequestId).Count(&count).Error)
	assert.EqualValues(t, 2, count)
}

func TestLogRefreshPostgresScopedAggregates(t *testing.T) {
	db := setupSpeedLogPostgres(t)
	require.NoError(t, db.Create(&[]Log{
		{UserId: 7, Type: LogTypeConsume, CreatedAt: 100, Quota: 11},
		{UserId: 7, Type: LogTypeConsume, CreatedAt: 199, Quota: 22, PromptTokens: 4, CompletionTokens: 9},
		{UserId: 9, Type: LogTypeConsume, CreatedAt: 100, Quota: 99},
	}).Error)
	require.NoError(t, db.Exec("SET max_parallel_workers_per_gather = 2").Error)
	t.Cleanup(func() { require.NoError(t, db.Exec("RESET max_parallel_workers_per_gather").Error) })
	// The extra scope only matches rows when the aggregate is actually
	// running without parallel workers on its own connection.
	filter := LogFilter{UserId: 7, StartTimestamp: 90, EndTimestamp: 110}
	sample := time.Unix(200, 0)
	check := func(conn *gorm.DB, want int) {
		query := conn.Where("current_setting('max_parallel_workers_per_gather') = '0'").Session(&gorm.Session{})
		total, err := logPageTotal(query.Where("user_id = ?", 7), false)
		require.NoError(t, err)
		assert.EqualValues(t, 2, total)
		stat, err := sumDisplayLogQuotaAt(query, filter, sample)
		require.NoError(t, err)
		assert.Equal(t, Stat{Quota: 11, Rpm: 1, Tpm: 13}, stat)
		rate, err := sumRecentDisplayLogRateAt(query, filter, sample)
		require.NoError(t, err)
		assert.Equal(t, Stat{Rpm: 1, Tpm: 13}, rate)
		var workers int
		require.NoError(t, conn.Raw("SHOW max_parallel_workers_per_gather").Scan(&workers).Error)
		assert.Equal(t, want, workers)
	}
	check(db, 2)
	tx := db.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	require.NoError(t, tx.Exec("SET LOCAL max_parallel_workers_per_gather = 1").Error)
	check(tx, 1)
	// A failed aggregate must also roll back the local setting, without
	// aborting a transaction owned by the caller.
	_, err := logPageTotal(tx.Where("missing_fixture_column = 1"), false)
	require.Error(t, err)
	check(tx, 1)
}
