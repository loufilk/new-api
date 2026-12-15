package relay

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	walletmodule "github.com/QuantumNous/new-api/modules/chuanapi/wallet"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/QuantumNous/new-api/pkg/walletport"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/stretchr/testify/require"
)

// The strict owner is refunded asynchronously. The handler flag, or even a
// refund_ready_v2 row, does not prove the wallet and key were credited.
func TestEmptyPolicyStrictPostgresRefund(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires a disposable loopback PostgreSQL 18.6/18.7 database")
	}
	emptyPolicySetup(t)
	db := setupRelayChannelPostgresDB(t, dsn)
	oldRedis, oldBatch := common.RedisEnabled, common.BatchUpdateEnabled
	common.RedisEnabled, common.BatchUpdateEnabled = false, false
	t.Cleanup(func() { common.RedisEnabled, common.BatchUpdateEnabled = oldRedis, oldBatch })
	require.NoError(t, db.AutoMigrate(append([]any{&model.User{}, &model.Token{}, &model.Ability{}, &model.Model{}, &model.BalanceLedger{}, &model.BalanceLedgerOperation{}, &model.BillingFinalization{}, &model.Log{}}, model.BonusSourceModels()...)...))
	policy, err := walletport.Default()
	if errors.Is(err, walletport.ErrNotConfigured) {
		require.NoError(t, walletmodule.RegisterRuntime())
	} else {
		require.NoError(t, err)
		require.IsType(t, walletmodule.Policy{}, policy)
	}
	factories := moneyport.NewFactoryRegistry()
	require.NoError(t, service.RegisterHostFundingFactories(factories))
	require.NoError(t, walletmodule.RegisterFundingFactory(factories))
	if err := service.ConfigureFundingFactoryRegistry(factories); err != nil {
		require.EqualError(t, err, "service: funding factory registry already configured")
	}

	for _, tc := range []struct {
		name   string
		format types.RelayFormat
		stream bool
	}{
		{"chat", types.RelayFormatOpenAI, true},
		{"claude", types.RelayFormatClaude, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := "empty-" + tc.name
			user := model.User{Username: id, AffCode: id, QuotaPaid: 500, Quota: 500, Status: common.UserStatusEnabled, Group: "default"}
			require.NoError(t, db.Create(&user).Error)
			key := model.Token{UserId: user.Id, Key: "test-" + id, RemainQuota: 500, Status: common.TokenStatusEnabled}
			require.NoError(t, db.Create(&key).Error)
			c, info, _, _ := emptyPolicyContext(t, tc.format, tc.stream)
			c.Set(common.RequestIdKey, id)
			c.Set("token_quota", 500)
			info.RequestId, info.UserId, info.TokenId, info.TokenKey = id, user.Id, key.Id, key.Key
			info.UserGroup, info.UsingGroup = "default", "default"
			info.UserSetting.BillingPreference = "wallet_only"
			info.ForcePreConsume = true
			session, startErr := service.NewBillingSession(c, info, 100)
			require.Nil(t, startErr)
			require.NotNil(t, session)
			info.Billing = session
			require.False(t, service.IsSpeedBillingSession(info))

			balances := func(want int) {
				t.Helper()
				var u model.User
				var token model.Token
				require.NoError(t, db.First(&u, user.Id).Error)
				require.NoError(t, db.First(&token, key.Id).Error)
				require.Equal(t, want, u.QuotaPaid)
				require.Equal(t, want, u.Quota)
				require.Equal(t, want, token.RemainQuota)
			}
			balances(400)
			var held model.BillingFinalization
			require.NoError(t, db.Where("request_id = ?", id).First(&held).Error)
			require.Equal(t, model.BillingHeld, held.State)
			require.Equal(t, 100, held.SourceHeld)
			require.Equal(t, 100, held.TokenHeld)

			usage, apiErr := emptyPolicyConverted(c, info, "data: [DONE]\n\n")
			require.Nil(t, usage)
			require.NotNil(t, apiErr)
			require.Equal(t, types.ErrorCodeEmptyResponse, apiErr.GetErrorCode())
			consumePartialTextStreamQuota(c, info, usage)
			t.Cleanup(func() {
				require.Eventually(t, func() bool { return gopool.WorkerCount() == 0 }, 5*time.Second, time.Millisecond)
			})
			require.NotNil(t, RefundFailedRequestBilling(c, info, apiErr))
			require.False(t, RequestBillingDeliveryUnknown(c))
			require.Eventually(t, func() bool {
				var owner model.BillingFinalization
				return db.Where("request_id = ?", id).First(&owner).Error == nil && owner.State == model.BillingRefunded && owner.ActualQuota == 0
			}, 5*time.Second, 5*time.Millisecond)
			balances(500)
			require.NotNil(t, RefundFailedRequestBilling(c, info, apiErr))
			balances(500)
		})
	}
}
