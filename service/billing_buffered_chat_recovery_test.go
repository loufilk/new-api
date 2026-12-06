package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm/clause"
)

func TestNativeBufferedChatRecoveryEligibility(t *testing.T) {
	for _, scenario := range []string{"native", "no_proof", "converted", "fallback", "incomplete", "unconfirmed", "bad_response", "explicit_rejection", "local_tokens", "estimated_sidecar", "cached", "postprocessed_cache", "cache_write", "tool_fee", "search_fee"} {
		t.Run(scenario, func(t *testing.T) {
			c := testGinContext(t)
			info := &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI},
				RelayMode:   relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI,
				NativeBufferedOpenAIChatUsage: true,
			}
			u := &dto.Usage{PromptTokens: 128, CompletionTokens: 16, TotalTokens: 144}
			switch scenario {
			case "no_proof":
				info.NativeBufferedOpenAIChatUsage = false
			case "converted":
				info.FinalRequestRelayFormat = types.RelayFormatOpenAIResponses
			case "fallback":
				common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
				info.InitChannelMeta(c)
			case "incomplete":
				common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageIncomplete, true)
			case "unconfirmed":
				common.SetContextKey(c, constant.ContextKeyUpstreamResponseUsageUnconfirmed, true)
			case "bad_response":
				common.SetContextKey(c, constant.ContextKeyUpstreamResponseDecodeFailed, true)
			case "explicit_rejection":
				common.SetContextKey(c, constant.ContextKeyUpstreamExplicitRejection, true)
			case "local_tokens":
				common.SetContextKey(c, constant.ContextKeyLocalCountTokens, true)
			case "cached", "postprocessed_cache":
				u.PromptTokensDetails.CachedTokens = 12
			case "cache_write":
				u.PromptTokensDetails.CacheWriteTokens = 5
			case "tool_fee":
				info.ResponsesUsageInfo = &relaycommon.ResponsesUsageInfo{BuiltInTools: map[string]*relaycommon.BuildInToolInfo{"synthetic": {CallCount: 1}}}
			case "search_fee":
				info.OriginModelName = "synthetic-search-preview"
			case "estimated_sidecar":
				u.BillingUsage = &dto.BillingUsage{Estimated: true}
			}
			require.Equal(t, scenario == "native", canRecoverObservedTextSettlement(c, info, u))
		})
	}
}

// The adapter tests verify wire provenance independently. This regression
// supplies that provenance at the settlement entry point, then forces a real
// PostgreSQL wallet lock deadline and runs the normal due-item worker passes.
// Neither phase calls a provider or changes the worker's retry clock.
func TestNativeBufferedChatWalletDeadlineRecoveryPostgres(t *testing.T) {
	require.True(t, common.UsingMainDatabase(common.DatabaseTypePostgreSQL), "requires a disposable TEST_SERVICE_POSTGRES_DSN")
	truncate(t)
	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { sqlDB.SetMaxOpenConns(1) })

	const userID, keyID, channelID = 93401, 93402, 93403
	const reqID = "nonstream-native-openai-wallet-deadline"
	const key = "synthetic-buffered-recovery-original-key"
	seedUser(t, userID, 1000)
	seedToken(t, keyID, userID, key, 1000)
	require.NoError(t, model.DB.Create(&model.Channel{Id: channelID, Name: "buffered-recovery-synthetic-channel"}).Error)
	t.Cleanup(func() { require.NoError(t, model.DB.Delete(&model.Channel{}, channelID).Error) })
	c := testGinContext(t)
	c.Set("token_quota", 1000)
	c.Set(common.RequestIdKey, reqID)
	info := &relaycommon.RelayInfo{
		UserId: userID, TokenId: keyID, TokenKey: key, RequestId: reqID, OriginModelName: "synthetic-buffered-chat",
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: channelID, ChannelType: constant.ChannelTypeOpenAI},
		RelayMode:   relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI,
		NativeBufferedOpenAIChatUsage: true, ForcePreConsume: true,
		UserSetting: dto.UserSetting{BillingPreference: "wallet_only", QuotaWarningEnabled: boolPtr(false)},
	}
	require.Nil(t, PreConsumeBilling(c, 1, info))
	require.Equal(t, 1, info.Billing.GetPreConsumedQuota())
	u := &dto.Usage{PromptTokens: 128, CompletionTokens: 16, TotalTokens: 144}
	require.True(t, canRecoverObservedTextSettlement(c, info, u))

	lockCtx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	lock := model.DB.WithContext(lockCtx).Begin()
	require.NoError(t, lock.Error)
	defer lock.Rollback()
	require.NoError(t, lock.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&model.User{}, userID).Error)
	owned, err := settleObservedTextBilling(c, info, 14, canRecoverObservedTextSettlement(c, info, u))
	require.True(t, owned)
	require.Error(t, err)
	pending := lifecycleOwner(t, reqID)
	require.Equal(t, model.BillingSettlementReview, pending.State)
	require.Equal(t, "transient_database", pending.LastErrorCode)
	require.Equal(t, "retryable", pending.LastErrorClass)
	require.Equal(t, 14, pending.ActualQuota)
	require.Equal(t, 1, pending.SourceHeld)
	require.Equal(t, 1, pending.TokenHeld)
	require.Positive(t, pending.NextRetryAt)
	_, err = model.DecodeBillingSettlementRecovery(pending)
	require.NoError(t, err)
	require.NoError(t, lock.Rollback().Error)

	other := model.NewLogOther()
	other.SetPublic("billing_status", "settlement_unconfirmed")
	other.SetAdmin("billing_calculated_quota", 14)
	log := model.Log{UserId: userID, RequestId: reqID, TokenId: keyID, ChannelId: channelID, Type: model.LogTypeError, Quota: 0, PromptTokens: 128, CompletionTokens: 16, Other: other.JSONString()}
	require.NoError(t, model.LOG_DB.Create(&log).Error)
	t.Cleanup(func() { require.NoError(t, model.LOG_DB.Delete(&log).Error) })

	assertBalances := func(want int) {
		t.Helper()
		assertUserBalances(t, userID, 0, want, 0)
		var token model.Token
		require.NoError(t, model.DB.First(&token, keyID).Error)
		require.Equal(t, want, token.RemainQuota)
	}
	assertBalances(999)
	deadline := time.Now().Add(10 * time.Second)
	for {
		ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
		_, err = RecoverBillingSettlements(ctx, 32)
		stop()
		require.NoError(t, err)
		owner := lifecycleOwner(t, reqID)
		if owner.State == model.BillingSettled && owner.SettlementLogRetryAt == 0 {
			break
		}
		require.True(t, time.Now().Before(deadline), fmt.Sprintf("still state=%s log_retry_at=%d", owner.State, owner.SettlementLogRetryAt))
		time.Sleep(150 * time.Millisecond)
	}
	// An additional worker pass, foreground same-charge replay and refund
	// attempt cannot debit or release the original owner a second time.
	_, err = RecoverBillingSettlements(t.Context(), 32)
	require.NoError(t, err)
	require.NoError(t, info.Billing.Settle(14))
	require.Error(t, info.Billing.Settle(15))
	info.Billing.Refund(c)
	assertBalances(986)

	var user model.User
	var channel model.Channel
	require.NoError(t, model.DB.First(&user, userID).Error)
	require.NoError(t, model.DB.First(&channel, channelID).Error)
	require.Equal(t, 14, user.UsedQuota)
	require.Equal(t, 1, user.RequestCount)
	require.EqualValues(t, 14, channel.UsedQuota)
	var ledger []model.BalanceLedger
	require.NoError(t, model.DB.Where("user_id = ? AND reference_type = ? AND reference_id = ?", userID, "relay", reqID).Order("id").Find(&ledger).Error)
	require.Len(t, ledger, 2)
	require.EqualValues(t, -1, ledger[0].Delta)
	require.EqualValues(t, -13, ledger[1].Delta)
	require.Equal(t, string(model.AccountPaid), ledger[0].Account)
	require.Equal(t, string(model.AccountPaid), ledger[1].Account)
	require.NoError(t, model.LOG_DB.First(&log, log.Id).Error)
	require.Equal(t, model.LogTypeConsume, log.Type)
	require.Equal(t, 14, log.Quota)
	require.Equal(t, 128, log.PromptTokens)
	require.Equal(t, 16, log.CompletionTokens)
}
