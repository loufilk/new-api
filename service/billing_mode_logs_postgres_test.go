package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBillingModeLogsKeepOriginalProjectionPostgres(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.BillingFinalization{}, &model.Midjourney{}, &model.QuotaData{}, &model.QuotaDataFlushCursor{}))
	require.NoError(t, model.MigrateSpeedBilling(model.DB))
	previousConfig, previousRedis := common.SpeedBillingConfigSnapshot(), common.RedisEnabled
	previousExport, previousLogs := common.DataExportEnabled, common.LogConsumeEnabled
	common.RedisEnabled, common.DataExportEnabled, common.LogConsumeEnabled = false, true, true
	model.CacheQuotaDataLock.Lock()
	previousCache := model.CacheQuotaData
	model.CacheQuotaData = make(map[string]*model.QuotaData)
	model.CacheQuotaDataLock.Unlock()
	t.Cleanup(func() {
		require.NoError(t, common.SetSpeedBillingConfig(previousConfig))
		common.RedisEnabled, common.DataExportEnabled, common.LogConsumeEnabled = previousRedis, previousExport, previousLogs
		model.CacheQuotaDataLock.Lock()
		model.CacheQuotaData = previousCache
		model.CacheQuotaDataLock.Unlock()
	})
	cfg := common.DefaultSpeedBillingConfig()
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	stopLogs, err := model.StartSpeedLogWriter(context.Background())
	require.NoError(t, err)
	require.NotNil(t, stopLogs)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, stopLogs(ctx))
	})
	user, token, channel := seedReceiptActors(t, 0, 0)
	const modelName = "mode-switch-log-projection"
	for i, scenario := range []struct {
		mode  string
		task  bool
		quota int
	}{
		{common.BillingModeStrict, false, 11},
		{common.BillingModeSpeedFirst, false, 13},
		{common.BillingModeStrict, true, 17},
		{common.BillingModeSpeedFirst, true, 19},
	} {
		requestID := fmt.Sprintf("mode-log-%d-%d", user.Id, i)
		c := billingModeRequestContext(t, scenario.mode)
		c.Set("id", user.Id)
		c.Set("username", user.Username)
		c.Set(common.RequestIdKey, requestID)
		cfg.Enabled = scenario.mode == common.BillingModeStrict
		require.NoError(t, common.SetSpeedBillingConfig(cfg))
		operationID := "task:submit:" + requestID
		if scenario.mode == common.BillingModeSpeedFirst {
			operationID = "speed:settle:" + requestID
			_, err := model.SettleSpeedBillingBatch(t.Context(), []model.SpeedBillingEvent{{EventID: operationID, RequestID: requestID,
				UserID: user.Id, TokenID: token.Id, ChannelID: channel.Id, FundingSource: BillingSourceWallet,
				ModelName: modelName, Quota: scenario.quota, CreatedAt: time.Now().Unix()}})
			require.NoError(t, err)
		}
		if scenario.task {
			model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{BillingMode: scenario.mode, UserId: user.Id,
				Username: user.Username, TokenName: token.Name, RequestID: requestID, OperationID: operationID,
				TokenId: token.Id, ChannelId: channel.Id, ModelName: modelName, Quota: scenario.quota, LogType: model.LogTypeConsume})
		} else {
			model.RecordConsumeLog(c, user.Id, model.RecordConsumeLogParams{TokenId: token.Id, ChannelId: channel.Id,
				ModelName: modelName, Quota: scenario.quota, TokenName: token.Name})
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, stopLogs(ctx))
	model.SaveQuotaDataCache()
	rows, err := model.GetQuotaDataByUserIdWithContext(t.Context(), user.Id, 0, time.Now().Add(time.Hour).Unix())
	require.NoError(t, err)
	var quota, count int
	for _, row := range rows {
		quota += row.Quota
		count += row.Count
	}
	assert.Equal(t, 60, quota, "each request keeps exactly one dashboard producer across a mode change")
	assert.Equal(t, 4, count)
	var legacyTotals struct{ Quota, Count int }
	require.NoError(t, model.DB.Model(&model.QuotaData{}).Select("COALESCE(SUM(quota), 0) AS quota, COALESCE(SUM(count), 0) AS count").Where("user_id = ?", user.Id).Scan(&legacyTotals).Error)
	assert.Equal(t, 28, legacyTotals.Quota)
	assert.Equal(t, 2, legacyTotals.Count)
	stat, err := model.SumUsedQuotaAt(model.LOG_DB, model.LogFilter{UserId: user.Id, ModelName: modelName}, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 60, stat.Quota, "speed display logs must also stay outside the legacy log statistics")
}
