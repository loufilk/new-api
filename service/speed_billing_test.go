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
	"gorm.io/gorm"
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
	model.InvalidateSpeedBillingAccount(user.Id)
	t.Cleanup(func() { model.InvalidateSpeedBillingAccount(user.Id) })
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
	captureSpeedBillingUsage(info, &dto.Usage{PromptTokens: common.MaxQuota + 1, CompletionTokens: 8,
		PromptTokensDetails: dto.InputTokenDetails{CachedTokens: common.MaxQuota + 2, CacheWriteTokens: common.MaxQuota + 3}})
	require.NoError(t, session.Settle(1400))
	require.NoError(t, session.Settle(1400))
	require.Eventually(t, func() bool {
		var receipt model.SpeedBillingReceipt
		return model.DB.Where("event_id = ?", "speed:settle:"+info.RequestId).First(&receipt).Error == nil && receipt.Quota == 1400
	}, 5*time.Second, 10*time.Millisecond)
	var settled model.SpeedBillingReceipt
	require.NoError(t, model.DB.Where("event_id = ?", "speed:settle:"+info.RequestId).First(&settled).Error)
	require.EqualValues(t, common.MaxQuota, settled.PromptTokens, "provider statistics must not discard a valid charge")
	require.EqualValues(t, common.MaxQuota, settled.CacheReadTokens)
	require.EqualValues(t, common.MaxQuota, settled.CacheCreationTokens)
	var after model.User
	require.NoError(t, model.DB.First(&after, user.Id).Error)
	require.Equal(t, user.Quota-1400, after.Quota)
	require.Equal(t, 1, after.RequestCount)
	require.Negative(t, after.QuotaPaid)
	var count int64
	require.NoError(t, model.DB.Model(&model.SpeedBillingReceipt{}).Where("request_id = ?", info.RequestId).Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func TestSpeedSessionSubscriptionSelectionPostgres(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.BillingFinalization{}, &model.Midjourney{}, &model.Model{}, &model.Ability{}, &model.Vendor{}))
	oldRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = oldRedis })
	user, token, _ := seedReceiptActors(t, 100, 0)
	t.Cleanup(func() { model.InvalidateSpeedBillingAccount(user.Id) })
	subs := []model.UserSubscription{
		{UserId: user.Id, AmountTotal: 100, AmountUsed: 90, Status: "active", EndTime: time.Now().Add(time.Hour).Unix(), AllowWalletOverflow: true},
		{UserId: user.Id, AmountTotal: 100, AmountUsed: 0, Status: "active", EndTime: time.Now().Add(2 * time.Hour).Unix(), AllowWalletOverflow: true},
	}
	require.NoError(t, model.DB.Session(&gorm.Session{SkipHooks: true}).Create(&subs).Error)
	newSession := func(request string) (*BillingSession, *relaycommon.RelayInfo) {
		t.Helper()
		model.InvalidateSpeedBillingAccount(user.Id)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: token.Id, TokenUnlimited: true, RequestId: request, OriginModelName: "speed-model"}
		info.UserSetting.BillingPreference = "subscription_first"
		session, apiErr := newSpeedBillingSession(c, info, 50, false)
		require.Nil(t, apiErr)
		return session, info
	}
	_, info := newSession("speed-second-subscription")
	require.Equal(t, BillingSourceSubscription, info.BillingSource)
	require.Equal(t, subs[1].Id, info.SubscriptionId, "the first nearly empty allowance must not hide a funded second one")
	require.NoError(t, model.DB.Model(&model.UserSubscription{}).Where("user_id = ?", user.Id).Update("amount_used", 100).Error)
	_, info = newSession("speed-overflow-wallet")
	require.Equal(t, BillingSourceWallet, info.BillingSource)
	require.Zero(t, info.SubscriptionId)
	require.NoError(t, model.DB.Model(&model.UserSubscription{}).Where("id = ?", subs[0].Id).Update("allow_wallet_overflow", false).Error)
	model.InvalidateSpeedBillingAccount(user.Id)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info = &relaycommon.RelayInfo{UserId: user.Id, TokenId: token.Id, TokenUnlimited: true, RequestId: "speed-overflow-blocked", OriginModelName: "speed-model"}
	info.UserSetting.BillingPreference = "subscription_first"
	_, apiErr := newSpeedBillingSession(c, info, 50, false)
	require.NotNil(t, apiErr, "any active subscription that forbids wallet overflow keeps that policy")
}

func TestSpeedRealtimeRetryKeepsObservedUsageOnce(t *testing.T) {
	oldRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = oldRedis })
	info := &relaycommon.RelayInfo{UserId: 1, RequestId: "speed-realtime-retry", OriginModelName: "speed-realtime",
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 1}}
	info.PriceData.UsePrice, info.PriceData.ModelPrice = true, 50/common.QuotaPerUnit
	info.PriceData.GroupRatioInfo.GroupRatio = 1
	s := &BillingSession{relayInfo: info, speed: &speedBillingSession{balance: 1, tokenUnlimited: true,
		event: model.SpeedBillingEvent{UserID: 1, RequestID: info.RequestId, FundingSource: BillingSourceWallet}}}
	usage := realtimeTextUsage(20)
	require.ErrorIs(t, s.reserveObservedRealtime(usage, 50), model.ErrSpeedBillingInsufficientBalance)
	require.ErrorIs(t, s.reserveObservedRealtime(usage, 50), model.ErrSpeedBillingInsufficientBalance)
	require.Equal(t, 20, s.realtime.usage.InputTokens)
	require.Equal(t, 50, s.realtime.actual)
	require.Zero(t, info.WssPostConsumeSequence)
	s.speed.balance = 100
	require.NoError(t, s.reserveObservedRealtime(usage, 50))
	require.Equal(t, 20, s.realtime.usage.InputTokens)
	require.EqualValues(t, 1, info.WssPostConsumeSequence)
	require.NoError(t, s.reserveObservedRealtime(usage, 50), "a new equal-sized response is a separate observation")
	require.Equal(t, 40, s.realtime.usage.InputTokens)
	require.EqualValues(t, 2, info.WssPostConsumeSequence)
}

func TestInterruptedBillingUsageEvidence(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	require.Nil(t, InterruptedBillingUsage(info, &dto.Usage{TotalTokens: 12}))
	cache := &dto.Usage{PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 12}}
	require.Nil(t, InterruptedBillingUsage(info, cache))
	cache.UsageSemantic = dto.BillingUsageSemanticAnthropic
	require.Same(t, cache, InterruptedBillingUsage(info, cache))
	info.RecordRequestInferredToolCall("web_search")
	require.Nil(t, InterruptedBillingUsage(info, nil))
	info.SetBillableToolCount("web_search", 1)
	require.Equal(t, &dto.Usage{}, InterruptedBillingUsage(info, nil))
}

func TestInterruptedBillingUsageNeverFallsBackToUnpricedReservation(t *testing.T) {
	for _, audio := range []bool{false, true} {
		c := testGinContext(t)
		info := &relaycommon.RelayInfo{
			SpeedBillingInterrupted: true, FinalPreConsumedQuota: 321,
			TieredBillingSnapshot: makeSnapshot("invalid +-+ expr", 1, 50, 100),
		}
		s := &BillingSession{relayInfo: info, preConsumedQuota: 321, speed: &speedBillingSession{
			event: model.SpeedBillingEvent{RequestID: "failed-expression"},
		}}
		info.Billing = s
		usage := &dto.Usage{PromptTokens: 7, TotalTokens: 7}
		if audio {
			PostAudioConsumeQuota(c, info, usage, nil)
		} else {
			PostTextConsumeQuota(c, info, usage, nil)
		}
		require.True(t, s.refunded)
		require.False(t, s.settled)
		require.Zero(t, s.speed.event.Quota)
	}
}

func TestDailyQuotaSpeedSessionReservationAndCancel(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.TokenDailyUsage{}, &model.TokenDailyHold{}, &model.BillingFinalization{}, &model.UserSubscription{}, &model.Midjourney{}, &model.Model{}, &model.Ability{}, &model.Vendor{}))
	require.NoError(t, model.MigrateSpeedBilling(model.DB))
	old, oldRedis := common.SpeedBillingConfigSnapshot(), common.RedisEnabled
	common.RedisEnabled = false
	require.NoError(t, common.SetSpeedBillingConfig(common.DefaultSpeedBillingConfig()))
	t.Cleanup(func() { common.RedisEnabled = oldRedis; require.NoError(t, common.SetSpeedBillingConfig(old)) })
	user, token, channel := seedReceiptActors(t, 100, 50)
	model.InvalidateSpeedBillingAccount(user.Id)
	t.Cleanup(func() { model.InvalidateSpeedBillingAccount(user.Id) })
	require.NoError(t, model.DB.Model(&token).Updates(map[string]any{"daily_quota": 20, "expired_time": -1, "status": common.TokenStatusEnabled}).Error)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("token_quota", 10000)
	c.Set("token_daily_quota", 20)
	makeInfo := func(id string) *relaycommon.RelayInfo {
		info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: token.Id, TokenKey: token.Key, RequestId: id, OriginModelName: "speed-model", ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channel.Id}}
		info.UserSetting.BillingPreference = "wallet_only"
		return info
	}
	s, err := newSpeedBillingSession(c, makeInfo("daily-1"), 10, false)
	require.Nil(t, err)
	require.NoError(t, s.ReserveBeforeSubmit(20))
	_, err = newSpeedBillingSession(c, makeInfo("daily-2"), 1, false)
	require.NotNil(t, err)
	require.Equal(t, "daily_quota_exceeded", string(err.GetErrorCode()))
	s.Refund(c)
	s.Refund(c)
	retry, err := newSpeedBillingSession(c, makeInfo("daily-3"), 20, false)
	require.Nil(t, err)
	retry.Refund(c)
}

func TestDailyQuotaWalletAndKeyCommitTogetherPostgres(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	db := model.DB
	require.NoError(t, db.AutoMigrate(&model.TokenDailyUsage{}, &model.TokenDailyHold{}, &model.BillingFinalization{}, &model.UserSubscription{}, &model.Midjourney{}, &model.Ability{}, &model.Model{}, &model.Vendor{}, &model.ModelBonusEligibleAudit{}, &model.SubscriptionPlan{}))
	previous, redis := common.SpeedBillingConfigSnapshot(), common.RedisEnabled
	common.RedisEnabled = false
	cfg := common.DefaultSpeedBillingConfig()
	cfg.Enabled = false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	t.Cleanup(func() { common.RedisEnabled = redis; require.NoError(t, common.SetSpeedBillingConfig(previous)) })
	user, token, channel := seedReceiptActors(t, 0, 0)
	require.NoError(t, db.Model(token).Update("daily_quota", 100).Error)
	c := testGinContext(t)
	c.Set("token_quota", 2000)
	c.Set("token_daily_quota", 100)
	makeInfo := func(request string) *relaycommon.RelayInfo {
		return &relaycommon.RelayInfo{UserId: user.Id, TokenId: token.Id, TokenKey: token.Key, RequestId: request, TokenDailyQuota: 100, OriginModelName: "synthetic-wallet", ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channel.Id}, UserSetting: dto.UserSetting{BillingPreference: "wallet_only"}}
	}
	s, err := NewBillingSession(c, makeInfo("daily-strict"), 80)
	require.Nil(t, err)
	require.NoError(t, s.ReserveBeforeSubmit(100))
	_, err = NewBillingSession(c, makeInfo("daily-too-much"), 1)
	require.NotNil(t, err)
	require.Equal(t, "daily_quota_exceeded", string(err.GetErrorCode()))
	require.NoError(t, s.Settle(74))
	require.NoError(t, s.Settle(74))
	snapshot, loadErr := model.GetTokenByIds(token.Id, user.Id)
	require.NoError(t, loadErr)
	require.EqualValues(t, 74, snapshot.DailyUsedQuota)
	require.EqualValues(t, 74, snapshot.UsedQuota)
	require.Equal(t, token.RemainQuota-74, snapshot.RemainQuota)
	var current model.User
	require.NoError(t, db.First(&current, user.Id).Error)
	require.Equal(t, user.Quota-74, current.Quota)
	next, err := NewBillingSession(c, makeInfo("daily-last"), 26)
	require.Nil(t, err)
	require.NoError(t, next.Settle(26))
	require.ErrorIs(t, model.ValidateUserTokenQuota(token), model.ErrTokenDailyQuota)
}
