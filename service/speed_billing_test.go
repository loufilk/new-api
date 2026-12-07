package service

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSpeedSessionHasNoRequestReservationPostgres(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.BillingFinalization{}, &model.UserSubscription{}, &model.Midjourney{}, &model.Model{}, &model.Ability{}, &model.Vendor{}))
	require.NoError(t, model.MigrateSpeedBilling(model.DB))
	old, oldRedis := common.SpeedBillingConfigSnapshot(), common.RedisEnabled
	common.RedisEnabled = false
	cfg := common.DefaultSpeedBillingConfig()
	cfg.Workers, cfg.FlushInterval = 1, time.Millisecond
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	t.Cleanup(func() { common.RedisEnabled = oldRedis; require.NoError(t, common.SetSpeedBillingConfig(old)) })
	user, token, channel := seedReceiptActors(t, 100, 50)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("token_quota", 10000)
	info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: token.Id, RequestId: "speed-session-test",
		OriginModelName: "speed-model", ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channel.Id}}
	info.UserSetting.BillingPreference = "wallet_only"
	session, apiErr := newSpeedBillingSession(c, info, 20, false)
	require.Nil(t, apiErr)
	info.Billing = session
	var unchanged model.User
	require.NoError(t, model.DB.First(&unchanged, user.Id).Error)
	require.Equal(t, user.Quota, unchanged.Quota, "request reservation is not a PG debit")
	var owners int64
	require.NoError(t, model.DB.Model(&model.BillingFinalization{}).Where("request_id = ?", info.RequestId).Count(&owners).Error)
	require.Zero(t, owners)
	stop, err := model.StartSpeedBilling(context.Background(), true)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, stop(ctx))
	})
	captureSpeedBillingUsage(info, &dto.Usage{PromptTokens: 12, CompletionTokens: 8})
	require.NoError(t, session.Settle(1400))
	require.NoError(t, session.Settle(1400))
	require.Eventually(t, func() bool {
		var receipt model.SpeedBillingReceipt
		return model.DB.Where("event_id = ?", "speed:settle:"+info.RequestId).First(&receipt).Error == nil && receipt.Quota == 1400
	}, 5*time.Second, 10*time.Millisecond)
	var after model.User
	require.NoError(t, model.DB.First(&after, user.Id).Error)
	require.Equal(t, user.Quota-1400, after.Quota)
	require.Equal(t, 1, after.RequestCount)
	require.Negative(t, after.QuotaPaid)
	var count int64
	require.NoError(t, model.DB.Model(&model.SpeedBillingReceipt{}).Where("request_id = ?", info.RequestId).Count(&count).Error)
	require.EqualValues(t, 1, count)
}
