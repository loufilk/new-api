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

// The request owns only an estimate and a frozen accounting identity. No PG
// transaction, durable reservation, writer-epoch check or wallet lock is held
// while the provider is running. Settlement means accepted for asynchronous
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

func newSpeedBillingSession(c *gin.Context, info *relaycommon.RelayInfo, quota int, walletOnly bool) (*BillingSession, *types.NewAPIError) {
	if info == nil || info.UserId <= 0 || info.RequestId == "" || quota < 0 || quota > common.MaxQuota {
		return nil, speedBillingClientError(errors.New("invalid speed billing request"))
	}
	source := BillingSourceWallet
	bonusEligible := WalletBonusEligible(info)
	balance := common.MaxQuota
	var subscription *model.SpeedBillingSubscription
	if !info.PriceData.FreeModel {
		ctx, cancel := context.WithTimeout(context.Background(), common.SpeedBillingConfigSnapshot().DBTimeout)
		account, err := model.GetSpeedBillingAccount(ctx, info.UserId)
		cancel()
		if err != nil {
			return nil, speedBillingClientError(err)
		}
		balance = account.Paid + account.Reward
		if bonusEligible {
			balance += account.Bonus
		}
		pref := common.NormalizeBillingPreference(info.UserSetting.BillingPreference)
		if walletOnly {
			pref = "wallet_only"
		}
		for _, candidate := range account.Subscriptions {
			if candidate.EndTime > time.Now().Unix() && (candidate.AmountTotal <= 0 || candidate.AmountUsed < candidate.AmountTotal) {
				copy := candidate
				subscription = &copy
				break
			}
		}
		useSubscription := pref == "subscription_only" || pref == "subscription_first" || pref == "wallet_first" && balance < max(1, quota)
		if useSubscription && subscription != nil {
			source = BillingSourceSubscription
			balance = common.MaxQuota
			if subscription.AmountTotal > 0 {
				balance = int(min(int64(common.MaxWalletQuota), subscription.AmountTotal-subscription.AmountUsed))
			}
		} else {
			if pref == "subscription_only" {
				return nil, speedBillingClientError(model.ErrSpeedBillingInsufficientBalance)
			}
			if pref == "subscription_first" && len(account.Subscriptions) > 0 && subscription == nil {
				overflow := false
				for _, sub := range account.Subscriptions {
					overflow = overflow || sub.AllowWalletOverflow
				}
				if !overflow {
					return nil, speedBillingClientError(model.ErrSpeedBillingInsufficientBalance)
				}
			}
			subscription = nil
		}
		if balance <= 0 {
			return nil, speedBillingClientError(model.ErrSpeedBillingInsufficientBalance)
		}
	}
	info.BillingSource = source
	info.UserQuota = balance
	event := model.SpeedBillingEvent{EventID: "speed:settle:" + info.RequestId, RequestID: info.RequestId,
		UserID: info.UserId, TokenID: info.TokenId, FundingSource: source, BonusEligible: bonusEligible,
		ModelName: info.GetBillingModelName(), Group: info.UsingGroup, NodeName: common.NodeName, CreatedAt: time.Now().Unix()}
	if info.ChannelMeta != nil {
		event.ChannelID = info.ChannelId
	}
	if info.IsPlayground {
		event.TokenID = 0
	}
	if subscription != nil {
		event.SubscriptionID, event.SubscriptionPeriod = subscription.ID, subscription.Period
		info.SubscriptionId, info.SubscriptionQuotaPeriod = subscription.ID, subscription.Period
		info.SubscriptionPlanId = subscription.PlanID
		info.SubscriptionAmountTotal = subscription.AmountTotal
		info.SubscriptionAmountUsedAfterPreConsume = subscription.AmountUsed + int64(quota)
		info.SubscriptionPreConsumed = int64(quota)
	}
	tokenBalance := 0
	if c != nil {
		tokenBalance = c.GetInt("token_quota")
	}
	fast := &speedBillingSession{event: event, balance: balance, tokenBalance: tokenBalance,
		tokenUnlimited: info.TokenUnlimited || info.IsPlayground}
	s := &BillingSession{relayInfo: info, funding: &speedFunding{source: source}, speed: fast, lang: i18n.StatedLang(c)}
	if err := s.reserveSpeedBillingLocked(quota); err != nil {
		return nil, speedBillingClientError(err)
	}
	return s, nil
}

func speedBillingClientError(err error) *types.NewAPIError {
	if errors.Is(err, model.ErrSpeedBillingInsufficientBalance) || errors.Is(err, model.ErrSpeedBillingInsufficientToken) {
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
	s.speed.event.PromptTokens = max(0, usage.PromptTokens)
	s.speed.event.CompletionTokens = max(0, usage.CompletionTokens)
	s.speed.event.CacheReadTokens = int64(max(0, usage.PromptTokensDetails.CachedTokens))
	s.speed.event.CacheCreationTokens = int64(max(0, usage.PromptTokensDetails.CacheCreationTokensTotal()))
	s.mu.Unlock()
}
