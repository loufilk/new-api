package service

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Pin the Redis protocol script IDs for these test-only fault injection points.
const (
	speedFailureAppendSHA  = "cb134c68deeab15685f9455f5708a5ed430fbab6"
	speedFailureReleaseSHA = "4576fa54a2a3bed9a8f2bb173c932eeb3dcaf7b1"
)

// The stream write reaches Redis through Lua, but its reply is lost. The
// first release fails before reaching Redis, so recovery retries the hold.
type speedFailureRedisHook struct {
	requestID, stream      string
	holdKeys               []string
	userID                 int
	streamMaxLen           int64
	lostAck, failedRelease atomic.Bool
}

func (*speedFailureRedisHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (*speedFailureRedisHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func speedFailureScriptHash(cmd redis.Cmder, args []any) string {
	if len(args) != 7 {
		return ""
	}
	script, ok := args[1].(string)
	if !ok {
		return ""
	}
	switch cmd.Name() {
	case "evalsha":
		return script
	case "eval":
		return redis.NewScript(script).Hash()
	default:
		return ""
	}
}

func (h *speedFailureRedisHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		args := cmd.Args()
		appendForRequest := false
		switch speedFailureScriptHash(cmd, args) {
		case speedFailureReleaseSHA:
			if args[2] == 3 && args[3] == h.holdKeys[0] && args[4] == h.holdKeys[1] &&
				args[5] == h.holdKeys[2] && args[6] == h.requestID && h.failedRelease.CompareAndSwap(false, true) {
				return context.DeadlineExceeded
			}
		case speedFailureAppendSHA:
			if args[2] == 1 && args[3] == h.stream && args[4] == h.streamMaxLen && args[5] == "event" {
				body, ok := args[6].([]byte)
				var event model.SpeedBillingEvent
				appendForRequest = ok && common.Unmarshal(body, &event) == nil &&
					event.RequestID == h.requestID && event.EventID == "speed:settle:"+h.requestID &&
					event.UserID == h.userID && event.Hold.RequestID == h.requestID
			}
		}
		err := next(ctx, cmd)
		// A NOSCRIPT response must fall through to the real EVAL; consume
		// the fault only after the selected script actually appended once.
		if err == nil && appendForRequest && h.lostAck.CompareAndSwap(false, true) {
			return context.DeadlineExceeded
		}
		return err
	}
}

func TestSpeedBillingFailureRecoveryPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_REDIS_DSN")
	if dsn == "" {
		t.Skip("requires disposable TEST_REDIS_DSN")
	}
	opts, err := redis.ParseURL(dsn)
	require.NoError(t, err)
	host, _, err := net.SplitHostPort(opts.Addr)
	require.NoError(t, err)
	require.True(t, net.ParseIP(host).IsLoopback())
	openTaskPollingSQLFixture(t, "postgres")
	require.NoError(t, model.DB.AutoMigrate(&model.Model{}, &model.Vendor{}, &model.Ability{}, &model.BillingFinalization{}))
	require.NoError(t, model.MigrateSpeedBilling(model.DB))
	seedBonusEligibleModel(t, "speed-test", boolPtr(false))
	t.Cleanup(model.InvalidateModelBonusEligibleCache)
	old, oldClient, oldRedis := common.SpeedBillingConfigSnapshot(), common.RDB, common.RedisEnabled
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled = oldClient, oldRedis
		require.NoError(t, common.SetSpeedBillingConfig(old))
	})

	for i, tc := range []struct {
		name   string
		charge int
	}{
		{"unknown", 0},
		{"rejected", 0},
		{"observed_realtime", 50},
		{"partial_text", 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			cfg := common.DefaultSpeedBillingConfig()
			cfg.Stream += ":test:" + common.GetRandomString(16)
			require.NoError(t, common.SetSpeedBillingConfig(cfg))
			client := redis.NewClient(opts)
			t.Cleanup(func() { require.NoError(t, client.Close()) })
			common.RDB, common.RedisEnabled = client, true
			userID := seedBonusUser(t, 98310+i, 0, 1000)
			tokenID := 98320 + i
			seedToken(t, tokenID, userID, "synthetic-speed-"+tc.name, 2000)
			seedChannel(t, userID)
			prefix := fmt.Sprintf("newapi:speed:hold:{user:%d}:", userID)
			keys := []string{cfg.Stream, prefix + "amounts", prefix + "expiry", prefix + "totals"}
			existing, err := client.Exists(ctx, keys...).Result()
			require.NoError(t, err)
			require.Zero(t, existing, "use an isolated Redis database")
			t.Cleanup(func() {
				model.InvalidateSpeedBillingAccount(userID)
				require.NoError(t, client.Del(context.Background(), keys...).Err())
			})
			stop, err := model.StartSpeedBilling(ctx, false)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, stop(context.Background())) })

			// A retry must release exactly one request, even with another hold
			// for the same wallet and key still outstanding.
			other, err := model.SpeedBillingReserve(ctx, model.SpeedBillingReserveRequest{
				RequestID: "other", UserID: userID, TokenID: tokenID, Balance: 1000, TokenBalance: 2000, Quota: 11,
			})
			require.NoError(t, err)
			require.True(t, other.Reserved)
			c := testGinContext(t)
			c.Set("token_quota", 2000)
			requestID := "speed-failure-" + tc.name
			info := &relaycommon.RelayInfo{UserId: userID, TokenId: tokenID, RequestId: requestID,
				OriginModelName: "speed-test", ChannelMeta: &relaycommon.ChannelMeta{ChannelId: userID}}
			info.UserSetting.BillingPreference = "wallet_only"
			s, apiErr := NewBillingSession(c, info, 300)
			require.Nil(t, apiErr)
			info.Billing = s
			require.True(t, client.HExists(ctx, prefix+"amounts", requestID).Val())
			hook := &speedFailureRedisHook{
				requestID: requestID, stream: cfg.Stream, holdKeys: keys[1:], userID: userID, streamMaxLen: cfg.StreamMaxLen,
			}
			client.AddHook(hook)
			charge := tc.charge
			switch tc.name {
			case "unknown":
				logs := captureUnknownDeliveryLog(t, s)
				info.RequestId = "changed-after-reservation"
				PreserveUnknownBillingDelivery(info)
				logs.mu.Lock()
				diagnostic := logs.buffer.String()
				logs.mu.Unlock()
				assert.Contains(t, diagnostic, fmt.Sprintf("request_id=%q", requestID))
				assert.Contains(t, diagnostic, "charge=0")
				assert.NotContains(t, diagnostic, info.RequestId)
			case "rejected":
				s.Refund(c)
			case "observed_realtime", "partial_text":
				if tc.name == "observed_realtime" {
					info.PriceData.UsePrice, info.PriceData.ModelPrice = true, 50/common.QuotaPerUnit
					info.PriceData.GroupRatioInfo.GroupRatio = 1
					require.NoError(t, s.reserveObservedRealtime(realtimeTextUsage(20), 50))
				}
				var settleErr error
				var callbacks sync.WaitGroup
				start := make(chan struct{})
				callbacks.Go(func() {
					<-start
					if tc.name == "partial_text" {
						captureSpeedBillingUsage(info, &dto.Usage{PromptTokens: 20, TotalTokens: 20})
					}
					settleErr = s.Settle(tc.charge)
				})
				callbacks.Go(func() { <-start; s.Refund(c) })
				callbacks.Go(func() { <-start; PreserveUnknownBillingDelivery(info) })
				close(start)
				callbacks.Wait()
				// A realtime observation already owns its final charge. For an
				// ordinary text request, the first terminal operation wins.
				if tc.name == "partial_text" && settleErr != nil {
					require.ErrorIs(t, settleErr, model.ErrBillingFinalized)
					charge = 0
				} else {
					require.NoError(t, settleErr)
				}
			}
			require.Equal(t, charge > 0, hook.lostAck.Load(), "lose the reply only after the paid event reaches the fixture stream")
			require.True(t, hook.failedRelease.Load(), "exercise a failed release after a real Redis reservation")
			require.False(t, s.NeedsRefund())
			assert.Equal(t, 1000-charge, getUserBalances(t, userID).Quota, "the PG fallback must never charge the estimate")
			require.Eventually(t, func() bool {
				held, err := client.HExists(ctx, prefix+"amounts", requestID).Result()
				return err == nil && !held
			}, 5*time.Second, 10*time.Millisecond, "a temporary outage must recover without a second callback or TTL expiry")
			PreserveUnknownBillingDelivery(info)
			s.Refund(c)
			if charge == 0 {
				require.ErrorIs(t, s.Settle(300), model.ErrBillingFinalized)
			} else {
				require.NoError(t, s.Settle(charge))
			}
			messages, err := client.XRange(ctx, cfg.Stream, "-", "+").Result()
			require.NoError(t, err)
			if charge == 0 {
				require.Empty(t, messages)
			} else {
				require.Len(t, messages, 1)
				var event model.SpeedBillingEvent
				require.NoError(t, common.UnmarshalJsonStr(messages[0].Values["event"].(string), &event))
				// The worker sees the original message after synchronous PG
				// fallback. It must find the receipt and skip a second debit.
				result, err := model.SettleSpeedBillingBatch(ctx, []model.SpeedBillingEvent{event})
				require.NoError(t, err)
				assert.Equal(t, model.SpeedBillingBatchResult{Duplicates: 1}, result)
			}
			totals, err := client.HGetAll(ctx, prefix+"totals").Result()
			require.NoError(t, err)
			assert.Equal(t, map[string]string{"wallet": "11", "token:" + strconv.Itoa(tokenID): "11"}, totals)
			assert.Equal(t, []string{"other"}, client.ZRange(ctx, prefix+"expiry", 0, -1).Val())
			var token model.Token
			require.NoError(t, model.DB.First(&token, tokenID).Error)
			assert.Equal(t, 2000-charge, token.RemainQuota)
			assert.Equal(t, charge, token.UsedQuota)
			user := getUserBalances(t, userID)
			assert.Equal(t, 1000-charge, user.Quota)
			assert.Equal(t, 1000-charge, user.QuotaPaid)
			assert.Equal(t, charge, user.UsedQuota)
			var strictOwners int64
			require.NoError(t, model.DB.Model(&model.BillingFinalization{}).Where("user_id = ?", userID).Count(&strictOwners).Error)
			assert.Zero(t, strictOwners)
			var receipts []model.SpeedBillingReceipt
			var ledger []model.BalanceLedger
			require.NoError(t, model.DB.Where("user_id = ?", userID).Find(&receipts).Error)
			require.NoError(t, model.DB.Where("user_id = ?", userID).Find(&ledger).Error)
			if charge == 0 {
				assert.Empty(t, receipts)
				assert.Empty(t, ledger)
				assert.Zero(t, user.RequestCount)
				return
			}
			require.Len(t, receipts, 1)
			require.Len(t, ledger, 1)
			assert.Equal(t, 1, user.RequestCount)
			assert.Equal(t, requestID, receipts[0].RequestID)
			assert.Equal(t, charge, receipts[0].Quota)
			assert.EqualValues(t, 20, receipts[0].PromptTokens)
			assert.Equal(t, requestID, ledger[0].RequestId)
			assert.Equal(t, -charge, ledger[0].Delta)
		})
	}
}
