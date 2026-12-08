package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSpeedTaskCorrectionKeepsOriginalFunding(t *testing.T) {
	original := model.SpeedBillingEvent{EventID: "speed:settle:original-task", RequestID: "original-task", UserID: 71, TokenID: 19,
		Quota: 300, FundingSource: BillingSourceSubscription, SubscriptionID: 41, SubscriptionPeriod: 8,
		BonusEligible: true, ModelName: "original-model", Group: "original-group", ChannelID: 6, PromptTokens: 20,
		CompletionTokens: 10, CacheReadTokens: 8, CacheCreationTokens: 4, CreatedAt: 1800000000, Hold: model.SpeedBillingHold{RequestID: "original-task", UserID: 71, TokenID: 19, Quota: 300, Reserved: true}}
	correction := speedTaskCorrection(original, "terminal", -250)
	require.Equal(t, original.RequestID, correction.RequestID)
	require.Equal(t, original.UserID, correction.UserID)
	require.Equal(t, original.TokenID, correction.TokenID)
	require.Equal(t, original.SubscriptionID, correction.SubscriptionID)
	require.Equal(t, original.SubscriptionPeriod, correction.SubscriptionPeriod)
	require.Equal(t, original.FundingSource, correction.FundingSource)
	require.Equal(t, original.ModelName, correction.ModelName)
	require.Equal(t, original.BonusEligible, correction.BonusEligible)
	require.Equal(t, -250, correction.Quota)
	require.True(t, correction.Adjustment)
	require.Empty(t, correction.Hold.RequestID)
	require.Zero(t, correction.PromptTokens)
	require.Zero(t, correction.CompletionTokens)
	require.Zero(t, correction.CacheReadTokens)
	require.Zero(t, correction.CacheCreationTokens)
	require.NotEqual(t, original.EventID, correction.EventID)
	require.Equal(t, correction.EventID, speedTaskCorrection(original, "terminal", -250).EventID)
	require.NotEqual(t, correction.EventID, speedTaskCorrection(original, "another-operation", -250).EventID)
	// JSON must retain the mode and exact source period across a poller restart.
	task := &model.Task{UserId: original.UserID, TaskID: "task-public", Quota: original.Quota}
	attachSpeedTaskBilling(task, original)
	encoded, err := task.PrivateData.Value()
	require.NoError(t, err)
	var reloaded model.Task
	require.NoError(t, reloaded.PrivateData.Scan(encoded))
	require.True(t, reloaded.HasSpeedBilling())
	require.Equal(t, original, reloaded.PrivateData.SpeedBilling.Event)
	reloaded.SettlementPending = true
	require.False(t, reloaded.HasLegacyBillingIntent())
	reloaded.PrivateData.FinancialVersion = 2
	require.False(t, reloaded.HasSpeedBilling(), "a strict task cannot be converted by a stray speed snapshot")
}

// The real async handoff is exercised on an isolated PostgreSQL schema. The
// initial debit and signed refund must keep their request owner and account
// shares even when a later poll runs after the new-request mode is switched.
func TestSpeedTaskHandoffAndRefundPostgres(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.BillingFinalization{}, &model.Midjourney{}))
	require.NoError(t, model.MigrateSpeedBilling(model.DB))
	oldConfig := common.SpeedBillingConfigSnapshot()
	oldRedis := common.RedisEnabled
	oldLogs := common.LogConsumeEnabled
	common.RedisEnabled, common.LogConsumeEnabled = false, false
	cfg := common.DefaultSpeedBillingConfig()
	cfg.Workers, cfg.BatchSize, cfg.FlushInterval = 1, 16, time.Millisecond
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	t.Cleanup(func() {
		require.NoError(t, common.SetSpeedBillingConfig(oldConfig))
		common.RedisEnabled, common.LogConsumeEnabled = oldRedis, oldLogs
	})
	user, token, channel := seedReceiptActors(t, 100, 50)
	stop, err := model.StartSpeedBilling(context.Background(), true)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, stop(ctx))
	})
	info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: token.Id, RequestId: "speed-task-refund", OriginModelName: "test-task",
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channel.Id}}
	event := model.SpeedBillingEvent{EventID: "speed:settle:" + info.RequestId, RequestID: info.RequestId,
		UserID: user.Id, TokenID: token.Id, FundingSource: BillingSourceWallet, BonusEligible: true,
		ModelName: "test-task", ChannelID: channel.Id, CreatedAt: time.Now().Unix()}
	session := &BillingSession{relayInfo: info, funding: &speedFunding{source: BillingSourceWallet}, speed: &speedBillingSession{event: event}, preConsumedQuota: 180}
	info.Billing = session
	task := &model.Task{UserId: user.Id, ChannelId: channel.Id, TaskID: "speed-public-task", Quota: 180, Status: model.TaskStatusInProgress}
	require.NoError(t, PersistTaskBilling(info, task))
	require.True(t, task.HasSpeedBilling())
	require.Equal(t, 180, task.PrivateData.SpeedBilling.Event.Quota)
	var strictOwners int64
	require.NoError(t, model.DB.Model(&model.BillingFinalization{}).Where("request_id = ?", info.RequestId).Count(&strictOwners).Error)
	require.Zero(t, strictOwners)
	cfg.Enabled = false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	task.Status = model.TaskStatusFailure
	won, err := model.CommitTaskTerminalFinancial(context.Background(), task, model.TaskStatusInProgress,
		&model.TaskFinancialIntent{Kind: "refund", PreviousQuota: 180, ActualQuota: 0, OperationID: "speed-task-refund-terminal"})
	require.NoError(t, err)
	require.True(t, won)
	applied, err := ApplyTaskQuota(context.Background(), task, 0, true)
	require.NoError(t, err)
	require.True(t, applied)
	require.False(t, task.SettlementPending)
	applied, err = ApplyTaskQuota(context.Background(), task, 0, true)
	require.NoError(t, err)
	require.False(t, applied)
	require.Eventually(t, func() bool {
		var receipts int64
		return model.DB.Model(&model.SpeedBillingReceipt{}).Where("request_id = ?", info.RequestId).Count(&receipts).Error == nil && receipts == 2
	}, 5*time.Second, 10*time.Millisecond)
	var after model.User
	require.NoError(t, model.DB.First(&after, user.Id).Error)
	require.Equal(t, user.QuotaPaid, after.QuotaPaid)
	require.Equal(t, user.QuotaBonus, after.QuotaBonus)
	require.Equal(t, user.QuotaReward, after.QuotaReward)
	require.Equal(t, 1, after.RequestCount)
	require.Zero(t, after.UsedQuota)
	var afterToken model.Token
	require.NoError(t, model.DB.First(&afterToken, token.Id).Error)
	require.Equal(t, token.RemainQuota, afterToken.RemainQuota)
}

func TestSpeedTaskTerminalDecisionPostgres(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.BillingFinalization{}, &model.Midjourney{}))
	require.NoError(t, model.MigrateSpeedBilling(model.DB))
	oldRedis, oldLogs := common.RedisEnabled, common.LogConsumeEnabled
	common.RedisEnabled, common.LogConsumeEnabled = false, false
	t.Cleanup(func() { common.RedisEnabled, common.LogConsumeEnabled = oldRedis, oldLogs })
	for _, scenario := range []string{"concurrent", "marker_retry"} {
		t.Run(scenario, func(t *testing.T) {
			user, token, channel := seedReceiptActors(t, 0, 0)
			event := model.SpeedBillingEvent{EventID: "speed:settle:decision-" + scenario, RequestID: "decision-" + scenario,
				UserID: user.Id, TokenID: token.Id, Quota: 100, FundingSource: BillingSourceWallet,
				ChannelID: channel.Id, ModelName: "speed-task", CreatedAt: time.Now().Unix()}
			task := &model.Task{UserId: user.Id, ChannelId: channel.Id, TaskID: "speed-decision-" + scenario, Quota: 100, Status: model.TaskStatusSuccess}
			attachSpeedTaskBilling(task, event)
			require.NoError(t, model.DB.Create(task).Error)
			if scenario == "concurrent" {
				snapshots := [2]model.Task{*task, *task}
				proved := financialNativeContentionBarrier(t, &model.Task{}, false)
				var applied [2]bool
				var errs [2]error
				start := make(chan struct{})
				var workers sync.WaitGroup
				for i := range snapshots {
					workers.Go(func() {
						<-start
						applied[i], errs[i] = ApplyTaskQuota(t.Context(), &snapshots[i], 40+20*i, false)
					})
				}
				close(start)
				workers.Wait()
				proved()
				require.NoError(t, errs[0])
				require.NoError(t, errs[1])
				require.NotEqual(t, applied[0], applied[1])
			} else {
				injected := errors.New("injected speed terminal marker failure")
				const callback = "speed:terminal-marker-failure"
				require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
					if stored, ok := tx.Statement.Dest.(*model.Task); ok && stored.PrivateData.FinancialOperationID != "" {
						tx.AddError(injected)
					}
				}))
				t.Cleanup(func() { _ = model.DB.Callback().Update().Remove(callback) })
				_, err := ApplyTaskQuota(t.Context(), task, 40, false)
				require.ErrorIs(t, err, injected)
				require.NoError(t, model.DB.Callback().Update().Remove(callback))
				var pending model.Task
				require.NoError(t, model.DB.First(&pending, task.ID).Error)
				require.True(t, pending.SettlementPending)
				require.NotNil(t, pending.PrivateData.FinancialIntent)
				require.Equal(t, 40, pending.PrivateData.FinancialIntent.ActualQuota)
				applied, err := ApplyTaskQuota(t.Context(), task, 60, false)
				require.NoError(t, err)
				require.True(t, applied)
				require.Equal(t, 40, task.Quota, "a retry must publish the previously frozen terminal amount")
			}
			var stored model.Task
			require.NoError(t, model.DB.First(&stored, task.ID).Error)
			require.False(t, stored.SettlementPending)
			require.Nil(t, stored.PrivateData.FinancialIntent)
			var after model.User
			require.NoError(t, model.DB.First(&after, user.Id).Error)
			require.Equal(t, user.Quota-stored.Quota, after.Quota)
			require.Equal(t, stored.Quota, after.UsedQuota)
			require.Equal(t, 1, after.RequestCount)
			var correction model.SpeedBillingReceipt
			require.NoError(t, model.DB.Where("event_id = ?", speedTaskOperationID(event, "terminal")).First(&correction).Error)
			require.Equal(t, stored.Quota-100, correction.Quota)
		})
	}
}

func TestSpeedMidjourneyRefundRequiresTerminalWinnerPostgres(t *testing.T) {
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.BillingFinalization{}, &model.Midjourney{}))
	require.NoError(t, model.MigrateSpeedBilling(model.DB))
	oldRedis, oldLogs := common.RedisEnabled, common.LogConsumeEnabled
	common.RedisEnabled, common.LogConsumeEnabled = false, false
	t.Cleanup(func() { common.RedisEnabled, common.LogConsumeEnabled = oldRedis, oldLogs })
	user, token, channel := seedReceiptActors(t, 0, 0)
	event := model.SpeedBillingEvent{EventID: "speed:settle:mj-terminal", RequestID: "mj-terminal",
		UserID: user.Id, TokenID: token.Id, Quota: 100, FundingSource: BillingSourceWallet,
		ChannelID: channel.Id, ModelName: "mj_imagine", CreatedAt: time.Now().Unix()}
	task := &model.Midjourney{UserId: user.Id, TokenId: token.Id, ChannelId: channel.Id, MjId: "speed-mj-terminal", Quota: 100,
		BillingRequestID: event.RequestID, BillingOriginalQuota: 100, BillingAccounted: true, Status: "IN_PROGRESS",
		TokenFingerprint: model.BillingTokenFingerprint(token.Key), SpeedBilling: &model.SpeedTaskBillingSnapshot{Mode: model.SpeedTaskBillingMode, Event: event}}
	require.NoError(t, model.DB.Create(task).Error)
	stale := *task
	stale.Status = "FAILURE"
	require.False(t, RefundMidjourneyQuota(t.Context(), &stale, "uncommitted failure observation"))
	var count int64
	require.NoError(t, model.DB.Model(&model.SpeedBillingReceipt{}).Where("request_id = ?", event.RequestID).Count(&count).Error)
	require.Zero(t, count, "no refund or initial accounting event is published before a terminal winner")
	task.Status = "FAILURE"
	won, err := task.UpdateWithStatus("IN_PROGRESS")
	require.NoError(t, err)
	require.True(t, won)
	require.True(t, RefundMidjourneyQuota(t.Context(), task, "confirmed provider failure"))
	require.True(t, RefundMidjourneyQuota(t.Context(), &stale, "duplicate confirmed observer"))
	var after model.User
	require.NoError(t, model.DB.First(&after, user.Id).Error)
	require.Equal(t, user.Quota, after.Quota)
	require.Zero(t, after.UsedQuota)
	require.Equal(t, 1, after.RequestCount)
	var stored model.Midjourney
	require.NoError(t, model.DB.First(&stored, task.Id).Error)
	require.Zero(t, stored.Quota)
}
