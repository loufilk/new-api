package relay

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	walletmodule "github.com/QuantumNous/new-api/modules/chuanapi/wallet"
	"github.com/QuantumNous/new-api/pkg/walletport"
	openaichannel "github.com/QuantumNous/new-api/relay/channel/openai"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// A speed hold must disappear without a settlement message. Leave an unrelated
// reservation in the same wallet and token, so clearing the whole key fails.
func TestEmptyPolicySpeedPostgresHoldRelease(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires a disposable loopback PostgreSQL 18.6/18.7 database")
	}
	emptyPolicySetup(t)
	db := setupRelayChannelPostgresDB(t, dsn)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.UserSubscription{}, &model.Ability{}, &model.Model{}, &model.Vendor{}, &model.BillingFinalization{}, &model.BalanceLedger{}))
	require.NoError(t, model.MigrateSpeedBilling(db))
	if _, err := walletport.Default(); errors.Is(err, walletport.ErrNotConfigured) {
		require.NoError(t, walletmodule.RegisterRuntime())
	} else {
		require.NoError(t, err)
	}
	cfg := common.DefaultSpeedBillingConfig()
	cfg.RedisTimeout = time.Second
	oldCfg, oldClient, oldRedis := common.SpeedBillingConfigSnapshot(), common.RDB, common.RedisEnabled
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled = oldClient, oldRedis
		require.NoError(t, common.SetSpeedBillingConfig(oldCfg))
		require.NoError(t, client.Close())
	})
	common.RDB, common.RedisEnabled = client, true
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	ctx := t.Context()
	stop, err := model.StartSpeedBilling(ctx, false)
	require.NoError(t, err)
	t.Cleanup(func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, stop(shutdown))
	})
	user := model.User{Username: "speedempty", AffCode: "speedempty", QuotaPaid: 500, Quota: 500, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, db.Create(&user).Error)
	key := model.Token{UserId: user.Id, Key: "empty-policy-speed-token", RemainQuota: 500, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(&key).Error)
	model.InvalidateSpeedBillingAccount(user.Id)
	t.Cleanup(func() { model.InvalidateSpeedBillingAccount(user.Id) })
	other, err := model.SpeedBillingReserve(ctx, model.SpeedBillingReserveRequest{RequestID: "other", UserID: user.Id, TokenID: key.Id, Balance: 500, TokenBalance: 500, Quota: 11})
	require.NoError(t, err)
	require.True(t, other.Reserved)
	prefix := fmt.Sprintf("newapi:speed:hold:{user:%d}:", user.Id)
	for _, tc := range []struct {
		name               string
		converted, pending bool
	}{
		{name: "converted", converted: true},
		{name: "native"},
		{name: "pending", pending: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, info, w, _ := emptyPolicyContext(t, types.RelayFormatOpenAI, true)
			speedCtx, err := common.PinRequestBillingMode(t.Context(), common.RequestBillingModeSnapshot{Mode: common.BillingModeSpeedFirst})
			require.NoError(t, err)
			c.Request = c.Request.WithContext(speedCtx)
			id := "speed-empty-" + tc.name
			c.Set(common.RequestIdKey, id)
			c.Set("token_quota", 500)
			info.RequestId, info.UserId, info.TokenId, info.TokenKey = id, user.Id, key.Id, key.Key
			info.UserGroup, info.UsingGroup = "default", "default"
			info.UserSetting.BillingPreference = "wallet_only"
			session, startErr := service.NewBillingSession(c, info, 100)
			require.Nil(t, startErr)
			info.Billing = session
			require.True(t, service.IsSpeedBillingSession(info))
			held, err := client.HExists(ctx, prefix+"amounts", id).Result()
			require.NoError(t, err)
			require.True(t, held)
			common.SetContextKey(c, constant.ContextKeyUpstreamSubmissionPending, tc.pending)
			const payload = "data: [DONE]\n\n"
			var usage *dto.Usage
			var apiErr *types.NewAPIError
			if tc.converted {
				usage, apiErr = emptyPolicyConverted(c, info, payload)
			} else {
				usage, apiErr = openaichannel.OaiStreamHandler(c, info, emptyPolicyResponse(payload))
			}
			require.Nil(t, usage)
			require.NotNil(t, apiErr)
			consumePartialTextStreamQuota(c, info, usage)
			final := RefundFailedRequestBilling(c, info, apiErr)
			require.NotNil(t, final)
			if tc.pending {
				require.True(t, types.IsSkipRetryError(final))
			} else {
				require.Equal(t, types.ErrorCodeEmptyResponse, final.GetErrorCode())
			}
			require.Empty(t, w.Body.String())
			require.Equal(t, tc.pending, RequestBillingDeliveryUnknown(c))
			require.False(t, session.NeedsRefund())
			require.ErrorIs(t, session.Settle(100), model.ErrBillingFinalized)
			totals, err := client.HGetAll(ctx, prefix+"totals").Result()
			require.NoError(t, err)
			require.Equal(t, map[string]string{"wallet": "11", "token:" + strconv.Itoa(key.Id): "11"}, totals)
			require.Equal(t, []string{"other"}, client.HKeys(ctx, prefix+"amounts").Val())
			require.Equal(t, []string{"other"}, client.ZRange(ctx, prefix+"expiry", 0, -1).Val())
			n, err := client.XLen(ctx, cfg.Stream).Result()
			require.NoError(t, err)
			require.Zero(t, n)
			var after model.User
			var token model.Token
			require.NoError(t, db.First(&after, user.Id).Error)
			require.NoError(t, db.First(&token, key.Id).Error)
			require.Equal(t, 500, after.Quota)
			require.Equal(t, 500, after.QuotaPaid)
			require.Equal(t, 500, token.RemainQuota)
			require.Zero(t, after.UsedQuota)
			require.Zero(t, token.UsedQuota)
			for _, table := range []any{&model.BillingFinalization{}, &model.SpeedBillingReceipt{}, &model.BalanceLedger{}} {
				var count int64
				require.NoError(t, db.Model(table).Where("user_id = ?", user.Id).Count(&count).Error)
				require.Zero(t, count)
			}
		})
	}
}
