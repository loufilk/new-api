package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestEmptyStreamPostgresLogIsolation(t *testing.T) {
	dsn := os.Getenv("TEST_SERVICE_POSTGRES_DSN")
	if dsn == "" || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires disposable PostgreSQL")
	}
	oldLog, oldEnabled := model.LOG_DB, constant.ErrorLogEnabled
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { model.LOG_DB, constant.ErrorLogEnabled = oldLog, oldEnabled; _ = pool.Close() })
	// A separate connection and a transaction-local schema keep the log table
	// isolated from the main database, including when a test fails.
	tx := db.Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { tx.Rollback() })
	require.NoError(t, tx.Exec("CREATE SCHEMA empty_stream_test").Error)
	require.NoError(t, tx.Exec("SET LOCAL search_path = empty_stream_test").Error)
	require.NoError(t, tx.AutoMigrate(&model.Log{}))
	model.LOG_DB, constant.ErrorLogEnabled = tx, false
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx, err := common.PinRequestBillingMode(t.Context(), common.RequestBillingModeSnapshot{Mode: common.BillingModeStrict})
	require.NoError(t, err)
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/messages", nil)
	c.Set(common.RequestIdKey, "empty-stream-test")
	c.Set("id", 145089)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}, IsStream: true, StreamStatus: relaycommon.NewStreamStatus()}
	failure := types.NewErrorWithStatusCode(errors.New("no data"), types.ErrorCodeEmptyResponse, http.StatusBadGateway)
	RecordRelayErrorLog(c, 1, failure, info)
	info.StreamStatus.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
	info.StreamStatus.MarkNoEvent("sensitive diagnostic", 0)
	RecordRelayErrorLog(c, 1, failure, info)
	var logs []model.Log
	require.NoError(t, tx.Where("request_id = ?", "empty-stream-test").Find(&logs).Error)
	require.Len(t, logs, 1)
	require.Equal(t, model.LogTypeError, logs[0].Type)
	require.NotContains(t, logs[0].Other, "sensitive diagnostic")
	var fields map[string]any
	require.NoError(t, common.UnmarshalJsonStr(logs[0].Other, &fields))
	require.Equal(t, true, fields["empty_failure"])
	var n int64
	require.NoError(t, model.DB.Model(&model.Log{}).Where("request_id = ?", "empty-stream-test").Count(&n).Error)
	require.Zero(t, n)
}
