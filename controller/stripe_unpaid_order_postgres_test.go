package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestStripeUnpaidOrderPostgreSQL(t *testing.T) {
	db := setupNewUserBenefitControllerPostgres(t)
	require.NoError(t, db.AutoMigrate(&model.SubscriptionOrder{}, &model.TopUp{}))
	for _, status := range []string{common.TopUpStatusExpired, common.TopUpStatusFailed} {
		sub := model.SubscriptionOrder{UserId: 35, PlanId: 14, TradeNo: "sub-" + status, PaymentProvider: model.PaymentProviderStripe, Status: common.TopUpStatusPending}
		top := model.TopUp{UserId: 35, TradeNo: "top-" + status, PaymentProvider: model.PaymentProviderStripe, Status: common.TopUpStatusPending}
		require.NoError(t, db.Create(&sub).Error)
		require.NoError(t, db.Create(&top).Error)
		for range 2 {
			require.NoError(t, stripeUnpaidOrder(sub.TradeNo, status))
			require.NoError(t, stripeUnpaidOrder(top.TradeNo, status))
		}
		require.NoError(t, db.First(&sub, sub.Id).Error)
		require.NoError(t, db.First(&top, top.Id).Error)
		require.Equal(t, status, sub.Status)
		require.Equal(t, status, top.Status)
	}
	const trade = "sub-retry-terminal"
	sub := model.SubscriptionOrder{UserId: 35, PlanId: 14, TradeNo: trade, PaymentProvider: model.PaymentProviderStripe, Status: common.TopUpStatusPending}
	require.NoError(t, db.Create(&sub).Error)
	require.NoError(t, db.Exec("ALTER TABLE subscription_orders ADD CONSTRAINT hold_terminal CHECK (trade_no <> 'sub-retry-terminal' OR status = 'pending')").Error)
	require.Error(t, stripeUnpaidOrder(trade, common.TopUpStatusFailed))
	require.NoError(t, db.Exec("ALTER TABLE subscription_orders DROP CONSTRAINT hold_terminal").Error)
	require.NoError(t, db.Model(&sub).Update("status", common.TopUpStatusSuccess).Error)
	require.NoError(t, stripeUnpaidOrder(trade, common.TopUpStatusFailed))
	require.NoError(t, stripeUnpaidOrder(trade, common.TopUpStatusExpired))
	require.NoError(t, db.First(&sub, sub.Id).Error)
	require.Equal(t, common.TopUpStatusSuccess, sub.Status)
}
