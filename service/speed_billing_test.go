package service

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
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

func TestInterruptedBillingUsageRejectsEstimatedAndNonNativeBuckets(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	wire := &dto.Usage{PromptTokens: 99, BillingUsage: &dto.BillingUsage{Source: dto.BillingUsageSourceOAIChat, Estimated: true, OpenAIUsage: &dto.Usage{PromptTokens: 99}}}
	require.Nil(t, InterruptedBillingUsage(info, wire))
	require.Nil(t, MergeInterruptedOpenAIUsage(nil, wire, false))
	foreign := &dto.Usage{InputTokens: 99, BillingUsage: &dto.BillingUsage{Source: dto.BillingUsageSourceOAIChat, OpenAIUsage: &dto.Usage{PromptTokens: 99}}}
	require.Nil(t, MergeInterruptedOpenAIUsage(nil, foreign, false))
	partial := MergeInterruptedOpenAIUsage(nil, &dto.Usage{PromptTokens: 11, OutputTokens: 99, UsageSemantic: dto.BillingUsageSemanticAnthropic,
		BillingUsage: &dto.BillingUsage{Source: dto.BillingUsageSourceOAIChat, OpenAIUsage: &dto.Usage{PromptTokens: 95}}}, false)
	require.NotNil(t, partial)
	require.Same(t, partial, MergeInterruptedOpenAIUsage(partial, wire, false))
	require.Nil(t, partial.BillingUsage)
	require.Equal(t, dto.BillingUsageSemanticOpenAI, partial.UsageSemantic)
	require.Equal(t, 11, partial.PromptTokens)
	require.Zero(t, partial.CompletionTokens)
	require.Same(t, partial, InterruptedBillingUsage(info, partial))
	responses := MergeInterruptedOpenAIUsage(nil, &dto.Usage{InputTokens: 12, CompletionTokens: 99}, true)
	require.NotNil(t, responses)
	require.Equal(t, 12, responses.PromptTokens)
	require.Zero(t, responses.CompletionTokens)
}

func TestInterruptedBillingUsageFixedPriceProvesUnconditionalBase(t *testing.T) {
	for _, tc := range []struct {
		name, expr         string
		fixed, invalidHash bool
	}{
		{"pure literal", `tier("request", fixed(0.0001))`, true, false},
		{"hybrid on omitted token bucket", `p > 0 ? tier("tokens", p * 2) : tier("request", fixed(0.0001))`, false, false},
		{"time conditional", `hour("UTC") > 4 ? tier("day", fixed(0.0002)) : tier("night", fixed(0.0001))`, false, false},
		{"hash mismatch", `tier("request", fixed(0.0001))`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hash := billingexpr.ExprHashString(tc.expr)
			if tc.invalidHash {
				hash = billingexpr.ExprHashString(`tier("different", fixed(0.0002))`)
			}
			info := &relaycommon.RelayInfo{BillingOutputObserved: true, TieredBillingSnapshot: &billingexpr.BillingSnapshot{BillingMode: "tiered_expr", ExprString: tc.expr, ExprHash: hash}}
			require.Equal(t, tc.fixed, InterruptedBillingUsage(info, &dto.Usage{}) != nil)
			require.False(t, info.SpeedBillingToolFeesOnly)
			info.SetBillableToolCount("search", 1)
			require.NotNil(t, InterruptedBillingUsage(info, &dto.Usage{}))
			require.Equal(t, !tc.fixed, info.SpeedBillingToolFeesOnly)
		})
	}
}

func TestInterruptedPartialPriceRequiresReportedControllingBucket(t *testing.T) {
	expr := `p > 0 ? tier("tokens", p * 2) : tier("request", fixed(0.0001))`
	for _, tc := range []struct {
		name       string
		wire       dto.Usage
		wantCharge bool
	}{
		{"positive noncontrolling completion cannot stand in for input", dto.Usage{CompletionTokens: 3}, false},
		{"reported positive input is sufficient for p-only tariff", dto.Usage{PromptTokens: 7}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{TieredBillingSnapshot: &billingexpr.BillingSnapshot{BillingMode: "tiered_expr", ExprString: expr, ExprHash: billingexpr.ExprHashString(expr)}}
			usage := info.InterruptedOpenAIWireUsage(MergeInterruptedOpenAIUsage(nil, &tc.wire, false), true)
			result := InterruptedBillingUsage(info, usage)
			if tc.wantCharge {
				require.Same(t, usage, result)
				require.Equal(t, 7, result.PromptTokens)
			} else {
				require.Nil(t, result)
				info.SetBillableToolCount("check_stock", 1)
				require.Equal(t, &dto.Usage{}, InterruptedBillingUsage(info, usage))
				require.True(t, info.SpeedBillingToolFeesOnly, "observed tool can be priced, not unknown base")
			}
		})
	}
}
