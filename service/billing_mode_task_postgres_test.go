package service

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBillingModeFreeTaskPersistsOriginalModePostgres(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.BillingFinalization{}, &model.Midjourney{}))
	require.NoError(t, model.MigrateSpeedBilling(model.DB))
	previous, previousRedis := common.SpeedBillingConfigSnapshot(), common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() {
		require.NoError(t, common.SetSpeedBillingConfig(previous))
		common.RedisEnabled = previousRedis
	})
	user, token, channel := seedReceiptActors(t, 0, 0)
	for _, mode := range []string{common.BillingModeStrict, common.BillingModeSpeedFirst} {
		t.Run(mode, func(t *testing.T) {
			c := billingModeRequestContext(t, mode)
			info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: token.Id, TokenKey: token.Key,
				RequestId: "free-mode-" + mode, OriginModelName: "free-mode-task", IsPlayground: true,
				ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channel.Id}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
			info.RequestBillingMode(c)
			cfg := common.DefaultSpeedBillingConfig()
			cfg.Enabled = mode == common.BillingModeStrict
			require.NoError(t, common.SetSpeedBillingConfig(cfg))
			task := &model.Task{UserId: user.Id, ChannelId: channel.Id, TaskID: "task-free-" + mode, Status: model.TaskStatusInProgress,
				PrivateData: model.TaskPrivateData{RequestId: info.RequestId}}
			require.NoError(t, PersistTaskBilling(info, task))
			require.NoError(t, PersistTaskBilling(info, task), "a repeated free handoff retains the same financial owner")
			var stored model.Task
			require.NoError(t, model.DB.First(&stored, task.ID).Error)
			assert.Equal(t, mode == common.BillingModeSpeedFirst, stored.HasSpeedBilling())
			version := 2
			opposite := common.BillingModeSpeedFirst
			if mode == common.BillingModeSpeedFirst {
				version, opposite = 3, common.BillingModeStrict
			}
			assert.Equal(t, version, stored.PrivateData.FinancialVersion)
			later := billingModeRequestContext(t, opposite)
			reloadedInfo := &relaycommon.RelayInfo{UserId: user.Id, OriginModelName: "free-mode-task", TaskRelayInfo: &relaycommon.TaskRelayInfo{}, ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channel.Id}}
			params := taskConsumptionLogParams(later, reloadedInfo, &stored)
			assert.Equal(t, mode, params.BillingMode, "a task's stored financial version owns its later log projection")
		})
	}
	var after model.User
	require.NoError(t, model.DB.First(&after, user.Id).Error)
	assert.Equal(t, user.Quota, after.Quota)
	assert.Equal(t, 2, after.RequestCount)
}

func TestBillingModeSessionFactoriesKeepOriginalModePostgres(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.BillingFinalization{}, &model.Midjourney{}, &model.Model{}, &model.Ability{}, &model.Vendor{}))
	require.NoError(t, model.MigrateSpeedBilling(model.DB))
	previous, previousRedis := common.SpeedBillingConfigSnapshot(), common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() {
		require.NoError(t, common.SetSpeedBillingConfig(previous))
		common.RedisEnabled = previousRedis
	})
	for _, mode := range []string{common.BillingModeStrict, common.BillingModeSpeedFirst} {
		for _, route := range []string{"text", "free_realtime", "midjourney"} {
			t.Run(mode+"/"+route, func(t *testing.T) {
				user, token, channel := seedReceiptActors(t, 0, 0)
				model.InvalidateSpeedBillingAccount(user.Id)
				t.Cleanup(func() { model.InvalidateSpeedBillingAccount(user.Id) })
				c := billingModeRequestContext(t, mode)
				c.Set("token_quota", token.RemainQuota)
				info := &relaycommon.RelayInfo{UserId: user.Id, UserQuota: user.Quota, TokenId: token.Id, TokenKey: token.Key,
					RequestId: fmt.Sprintf("factory-mode-%d", user.Id), OriginModelName: "factory-mode-model",
					ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channel.Id}}
				info.UserSetting.BillingPreference = "wallet_only"
				cfg := common.DefaultSpeedBillingConfig()
				cfg.Enabled = mode == common.BillingModeStrict
				require.NoError(t, common.SetSpeedBillingConfig(cfg))
				actual := 25
				switch route {
				case "text":
					session, apiErr := NewBillingSession(c, info, 20)
					require.Nil(t, apiErr)
					info.Billing = session
				case "free_realtime":
					info.PriceData.FreeModel = true
					info.RelayFormat = types.RelayFormatOpenAIRealtime
					require.Nil(t, PreConsumeFreeRealtimeBilling(c, info))
					actual = 0
				case "midjourney":
					require.NoError(t, ReserveMidjourneyBilling(c, info, 20))
				}
				assert.Equal(t, mode == common.BillingModeSpeedFirst, IsSpeedBillingSession(info))
				require.NoError(t, info.Billing.Settle(actual))
				require.NoError(t, info.Billing.Settle(actual))
				var after model.User
				var afterToken model.Token
				require.NoError(t, model.DB.First(&after, user.Id).Error)
				require.NoError(t, model.DB.First(&afterToken, token.Id).Error)
				assert.Equal(t, user.Quota-actual, after.Quota)
				assert.Equal(t, token.RemainQuota-actual, afterToken.RemainQuota)
				var speedReceipts, strictReceipts int64
				require.NoError(t, model.DB.Model(&model.SpeedBillingReceipt{}).Where("request_id = ?", info.RequestId).Count(&speedReceipts).Error)
				require.NoError(t, model.DB.Model(&model.BillingFinalization{}).Where("request_id = ?", info.RequestId).Count(&strictReceipts).Error)
				if mode == common.BillingModeSpeedFirst {
					assert.EqualValues(t, 1, speedReceipts)
					assert.Zero(t, strictReceipts)
				} else {
					assert.Zero(t, speedReceipts)
					assert.EqualValues(t, 1, strictReceipts)
				}
			})
		}
	}
}

func TestBillingModeViolationFeeKeepsOriginalRequestPostgres(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.BillingFinalization{}, &model.Midjourney{}, &model.Model{}, &model.Ability{}, &model.Vendor{}))
	require.NoError(t, model.MigrateSpeedBilling(model.DB))
	previous, previousRedis := common.SpeedBillingConfigSnapshot(), common.RedisEnabled
	previousLogs, previousReminder := common.LogConsumeEnabled, common.QuotaRemindEnabled
	previousUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	settings := model_setting.GetGrokSettings()
	previousSettings := *settings
	settings.ViolationDeductionEnabled, settings.ViolationDeductionAmount = true, 0.001
	common.RedisEnabled, common.LogConsumeEnabled, common.QuotaRemindEnabled = false, false, false
	t.Cleanup(func() {
		require.NoError(t, common.SetSpeedBillingConfig(previous))
		common.RedisEnabled, common.LogConsumeEnabled, common.QuotaRemindEnabled = previousRedis, previousLogs, previousReminder
		common.QuotaPerUnit = previousUnit
		*settings = previousSettings
	})
	for _, mode := range []string{common.BillingModeStrict, common.BillingModeSpeedFirst} {
		t.Run(mode, func(t *testing.T) {
			user, token, channel := seedReceiptActors(t, 0, 0)
			c := billingModeRequestContext(t, mode)
			info := &relaycommon.RelayInfo{UserId: user.Id, UserQuota: user.Quota, TokenId: token.Id, TokenKey: token.Key,
				RequestId: fmt.Sprintf("violation-mode-%d", user.Id), OriginModelName: "grok-mode-fee", StartTime: time.Now(),
				BillingSource: BillingSourceWallet, ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channel.Id, ChannelType: constant.ChannelTypeXai}}
			info.PriceData.GroupRatioInfo.GroupRatio = 1
			info.RequestBillingMode(c)
			cfg := common.DefaultSpeedBillingConfig()
			cfg.Enabled = mode == common.BillingModeStrict
			require.NoError(t, common.SetSpeedBillingConfig(cfg))
			native := types.OpenAIError{Type: "invalid_request_error", Code: "safety_check_type_csam", Message: "Request blocked"}
			apiErr := NormalizeViolationFeeError(types.WithOpenAIError(native, http.StatusBadRequest), constant.ChannelTypeXai)
			require.True(t, ChargeViolationFeeIfNeeded(c, info, apiErr))
			require.True(t, ChargeViolationFeeIfNeeded(c, info, apiErr))
			var receipts int64
			require.NoError(t, model.DB.Model(&model.SpeedBillingReceipt{}).Where("request_id = ?", info.RequestId).Count(&receipts).Error)
			wantReceipts := int64(0)
			if mode == common.BillingModeSpeedFirst {
				wantReceipts = 1
			}
			assert.Equal(t, wantReceipts, receipts)
			var after model.User
			var afterToken model.Token
			require.NoError(t, model.DB.First(&after, user.Id).Error)
			require.NoError(t, model.DB.First(&afterToken, token.Id).Error)
			assert.Equal(t, user.Quota-500, after.Quota)
			assert.Equal(t, token.RemainQuota-500, afterToken.RemainQuota)
		})
	}
}
