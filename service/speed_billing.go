package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// The request freezes an estimate and accounting identity. Daily-capped
// keys also reserve their limit in PostgreSQL. No transaction or wallet
// lock is held while the provider is running. Settlement means accepted for asynchronous
// accounting; the worker's receipt is the eventual database truth.
type speedBillingSession struct {
	event          model.SpeedBillingEvent
	hold           model.SpeedBillingHold
	balance        int
	tokenBalance   int
	tokenUnlimited bool
	enqueueFailed  bool
}

type speedFunding struct{ source string }

func (f *speedFunding) Source() string       { return f.source }
func (f *speedFunding) PreConsume(int) error { return nil }
func (f *speedFunding) Settle(int) error     { return nil }
func (f *speedFunding) Refund() error        { return nil }

func IsSpeedBillingSession(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	s, ok := info.Billing.(*BillingSession)
	return ok && s != nil && s.speed != nil
}

// A session already owns its accounting implementation. Before a session is
// created, free and rejected requests use the same mode captured for quoting.
func relayBillingMode(c *gin.Context, info *relaycommon.RelayInfo) string {
	if info != nil {
		if session, ok := info.Billing.(*BillingSession); ok && session != nil {
			if session.speed != nil {
				return common.BillingModeSpeedFirst
			}
			return common.BillingModeStrict
		}
	}
	return info.RequestBillingMode(c).Mode
}

func markRelayBillingUnknown(info *relaycommon.RelayInfo, reason string) {
	if err := common.MarkRequestBillingUnknown(info.BillingRequestContext(), reason); err != nil {
		common.SysError("request billing admission remains uncertain")
	}
}

type speedBillingFundingChoice struct {
	source       string
	balance      int
	subscription *model.SpeedBillingSubscription
}

// Keep the existing funding preference and overflow policy while allowing a
// depleted first subscription (including Redis holds) to yield to the next.
func speedBillingFundingChoices(account model.SpeedBillingAccount, pref string, bonusEligible bool, quota int, now int64) []speedBillingFundingChoice {
	balance := account.Paid + account.Reward
	if bonusEligible {
		balance += account.Bonus
	}
	wallet := speedBillingFundingChoice{source: BillingSourceWallet, balance: balance}
	if pref == "wallet_only" {
		return []speedBillingFundingChoice{wallet}
	}
	subscriptions := make([]speedBillingFundingChoice, 0, len(account.Subscriptions)+1)
	allowOverflow := true
	for _, candidate := range account.Subscriptions {
		if candidate.EndTime <= now {
			continue
		}
		allowOverflow = allowOverflow && candidate.AllowWalletOverflow
		remaining := int64(common.MaxQuota)
		if candidate.AmountTotal > 0 {
			remaining = candidate.AmountTotal - candidate.AmountUsed
		}
		if remaining < int64(max(1, quota)) {
			continue
		}
		subscription := candidate
		subscriptions = append(subscriptions, speedBillingFundingChoice{source: BillingSourceSubscription,
			balance: int(min(int64(common.MaxWalletQuota), remaining)), subscription: &subscription})
	}
	switch pref {
	case "subscription_only":
		return subscriptions
	case "wallet_first":
		return append([]speedBillingFundingChoice{wallet}, subscriptions...)
	default:
		if allowOverflow {
			subscriptions = append(subscriptions, wallet)
		}
		return subscriptions
	}
}

func newSpeedBillingSession(c *gin.Context, info *relaycommon.RelayInfo, quota int, walletOnly bool) (*BillingSession, *types.NewAPIError) {
	if info == nil || info.UserId <= 0 || info.RequestId == "" || quota < 0 || quota > common.MaxQuota {
		return nil, speedBillingClientError(errors.New("invalid speed billing request"))
	}
	info.RequestBillingMode(c)
	bonusEligible := WalletBonusEligible(info)
	choices := []speedBillingFundingChoice{{source: BillingSourceWallet, balance: common.MaxQuota}}
	if !info.PriceData.FreeModel {
		ctx, cancel := context.WithTimeout(context.Background(), common.SpeedBillingConfigSnapshot().DBTimeout)
		account, err := model.GetSpeedBillingAccount(ctx, info.UserId)
		cancel()
		if err != nil {
			return nil, speedBillingClientError(err)
		}
		pref := common.NormalizeBillingPreference(info.UserSetting.BillingPreference)
		if walletOnly {
			pref = "wallet_only"
		}
		choices = speedBillingFundingChoices(account, pref, bonusEligible, quota, time.Now().Unix())
	}
	event := model.SpeedBillingEvent{EventID: "speed:settle:" + info.RequestId, RequestID: info.RequestId,
		UserID: info.UserId, TokenID: info.TokenId, BonusEligible: bonusEligible,
		ModelName: info.GetBillingModelName(), Group: info.UsingGroup, NodeName: common.NodeName, CreatedAt: time.Now().Unix()}
	if info.ChannelMeta != nil {
		event.ChannelID = info.ChannelId
	}
	if info.IsPlayground {
		event.TokenID = 0
	} else if event.TokenID > 0 && (info.TokenDailyQuota > 0 || c != nil && c.GetInt("token_daily_quota") > 0) {
		event.DailyDay = model.TokenQuotaDay(event.CreatedAt)
	}
	tokenBalance := 0
	if c != nil {
		tokenBalance = c.GetInt("token_quota")
	}
	for _, choice := range choices {
		if choice.balance <= 0 {
			continue
		}
		event.FundingSource, event.SubscriptionID, event.SubscriptionPeriod = choice.source, 0, 0
		if choice.subscription != nil {
			event.SubscriptionID, event.SubscriptionPeriod = choice.subscription.ID, choice.subscription.Period
		}
		fast := &speedBillingSession{event: event, balance: choice.balance, tokenBalance: tokenBalance,
			tokenUnlimited: info.TokenUnlimited || info.IsPlayground}
		s := &BillingSession{relayInfo: info, funding: &speedFunding{source: choice.source}, speed: fast, lang: i18n.StatedLang(c)}
		if err := s.reserveSpeedBillingLocked(quota); err != nil {
			if errors.Is(err, model.ErrSpeedBillingInsufficientBalance) {
				continue
			}
			return nil, speedBillingClientError(err)
		}
		info.BillingSource, info.UserQuota = choice.source, choice.balance
		info.SubscriptionId, info.SubscriptionQuotaPeriod, info.SubscriptionPlanId = 0, 0, 0
		info.SubscriptionAmountTotal, info.SubscriptionAmountUsedAfterPreConsume, info.SubscriptionPreConsumed = 0, 0, 0
		if subscription := choice.subscription; subscription != nil {
			info.SubscriptionId, info.SubscriptionQuotaPeriod = subscription.ID, subscription.Period
			info.SubscriptionPlanId = subscription.PlanID
			info.SubscriptionAmountTotal = subscription.AmountTotal
			info.SubscriptionAmountUsedAfterPreConsume = subscription.AmountUsed + int64(quota)
			info.SubscriptionPreConsumed = int64(quota)
		}
		return s, nil
	}
	return nil, speedBillingClientError(model.ErrSpeedBillingInsufficientBalance)
}

func speedBillingClientError(err error) *types.NewAPIError {
	if errors.Is(err, model.ErrTokenDailyQuota) {
		return types.NewErrorWithStatusCode(err, "daily_quota_exceeded", http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	if errors.Is(err, model.ErrTokenInvalid) {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeAccessDenied, http.StatusForbidden, types.ErrOptionWithSkipRetry())
	}
	if errors.Is(err, model.ErrSpeedBillingInsufficientToken) {
		return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	if errors.Is(err, model.ErrSpeedBillingInsufficientBalance) {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
			types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	return types.NewErrorWithStatusCode(err, types.ErrorCodeUpdateDataError, http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
}

func (s *BillingSession) reserveSpeedBillingLocked(target int) error {
	if s.settled || s.refunded || s.taskOwned {
		return model.ErrBillingFinalized
	}
	if target < 0 || target > common.MaxQuota {
		return errors.New("speed billing estimate is out of range")
	}
	if s.speed.hold.RequestID != "" && target <= s.preConsumedQuota {
		return nil
	}
	f := s.speed
	hold, err := model.SpeedBillingReserve(context.Background(), model.SpeedBillingReserveRequest{
		RequestID: f.event.RequestID, UserID: f.event.UserID, TokenID: f.event.TokenID,
		Quota: target, Balance: f.balance, TokenBalance: f.tokenBalance, TokenUnlimited: f.tokenUnlimited,
		SubscriptionID: f.event.SubscriptionID})
	if err != nil {
		return err
	}
	if f.event.DailyDay != 0 {
		ctx, cancel := context.WithTimeout(context.Background(), common.SpeedBillingConfigSnapshot().DBTimeout)
		defer cancel()
		if err := model.ReserveSpeedDailyQuota(ctx, f.event, s.relayInfo.TokenKey, target); err != nil {
			if f.hold.RequestID == "" {
				_ = model.SpeedBillingRelease(context.Background(), hold)
			}
			return err
		}
	}
	f.hold, f.event.Hold = hold, hold
	s.preConsumedQuota = target
	s.relayInfo.FinalPreConsumedQuota = target
	return nil
}

func (s *BillingSession) settleSpeedBillingLocked(actual int) error {
	if s.settled {
		return nil // Stable event ID prevents transport/recovery replay charges.
	}
	if s.refunded || s.taskOwned {
		return model.ErrBillingFinalized
	}
	if actual < 0 || actual > common.MaxQuota {
		return errors.New("speed billing charge is out of range")
	}
	event := s.speed.event
	event.Quota, event.Hold = actual, s.speed.hold
	event.ModelName, event.Group = s.relayInfo.GetBillingModelName(), s.relayInfo.UsingGroup
	if s.relayInfo.ChannelMeta != nil {
		event.ChannelID = s.relayInfo.ChannelId
	}
	if err := model.EnqueueSpeedBilling(context.Background(), event); err != nil {
		s.speed.enqueueFailed = true
		markRelayBillingUnknown(s.relayInfo, "speed_enqueue_failed")
		return err
	}
	s.speed.enqueueFailed = false
	s.speed.event = event
	s.actualSettled, s.settled, s.fundingSettled = actual, true, true
	if s.realtime != nil {
		s.realtime.displayEligible = true
	}
	if event.FundingSource == BillingSourceSubscription {
		s.relayInfo.SubscriptionPostDelta = int64(actual - s.preConsumedQuota)
	}
	return nil
}

func (s *BillingSession) refundSpeedBillingLocked() {
	if s.settled || s.refunded || s.taskOwned {
		return
	}
	if s.realtime != nil && s.realtime.observed {
		if err := s.settleSpeedBillingLocked(s.realtime.actual); err != nil {
			common.SysError(fmt.Sprintf("speed realtime settlement failed request_id=%s: %v", s.speed.event.RequestID, err))
		}
		return
	}
	if s.speed.event.DailyDay != 0 && !s.speed.enqueueFailed {
		ctx, cancel := context.WithTimeout(context.Background(), common.SpeedBillingConfigSnapshot().DBTimeout)
		defer cancel()
		if err := model.ReleaseSpeedDailyQuota(ctx, s.speed.event); err != nil {
			common.SysError("daily token reservation release failed")
			return
		}
	}
	if err := model.SpeedBillingRelease(context.Background(), s.speed.hold); err != nil {
		common.SysError(fmt.Sprintf("speed reservation release delayed request_id=%s: %v", s.speed.event.RequestID, err))
	}
	s.refunded = true
}

// Capture statistics before enqueueing, using the same observed usage that
// prices the response. The gateway must not also update legacy usage counters.
func captureSpeedBillingUsage(info *relaycommon.RelayInfo, usage *dto.Usage) {
	if !IsSpeedBillingSession(info) || usage == nil {
		return
	}
	s := info.Billing.(*BillingSession)
	s.mu.Lock()
	if !s.settled && !s.refunded && !s.taskOwned {
		setSpeedBillingEventUsage(&s.speed.event, usage)
	}
	s.mu.Unlock()
}

func setSpeedBillingEventUsage(event *model.SpeedBillingEvent, usage *dto.Usage) {
	// Billing already saturates the amount. An oversized provider statistic
	// must not invalidate that otherwise valid charge before enqueueing it.
	event.PromptTokens = min(max(0, usage.PromptTokens), common.MaxQuota)
	event.CompletionTokens = min(max(0, usage.CompletionTokens), common.MaxQuota)
	event.CacheReadTokens = int64(min(max(0, usage.PromptTokensDetails.CachedTokens), common.MaxQuota))
	event.CacheCreationTokens = int64(min(max(0, usage.PromptTokensDetails.CacheCreationTokensTotal()), common.MaxQuota))
}
