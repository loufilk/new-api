package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestSubscriptionCheckoutPromisePostgreSQL(t *testing.T) {
	db := setupNewUserBenefitControllerPostgres(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SystemSyncTopic{}, &model.SystemTask{}))
	user := model.User{Username: "subscription-promise", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	plan := model.SubscriptionPlan{
		Title: "fixed promise", PriceAmount: 10, Currency: "USD", Enabled: true, MaxPurchasePerUser: 1,
		DurationUnit: model.SubscriptionDurationDay, DurationValue: 3, TotalAmount: 160,
		QuotaResetPeriod: model.SubscriptionResetDaily, AllowWalletOverflow: common.GetPointer(false),
	}
	require.NoError(t, db.Create(&plan).Error)
	require.NoError(t, db.First(&plan, plan.Id).Error)
	t.Cleanup(func() { model.InvalidateSpeedBillingAccount(user.Id) })
	makeOrder := func(id string) model.SubscriptionOrder {
		return model.SubscriptionOrder{UserId: user.Id, PlanId: plan.Id, TradeNo: id, Money: 10, PaymentMethod: model.PaymentMethodCreem,
			PaymentProvider: model.PaymentProviderCreem, Status: common.TopUpStatusPending}
	}
	stale := plan
	stale.TotalAmount++
	early := makeOrder("outdated")
	require.Error(t, early.ReserveForCheckout(&stale))
	type reservation struct {
		trade string
		err   error
	}
	results := make(chan reservation, 2)
	start := make(chan struct{})
	for _, trade := range []string{"checkout-a", "checkout-b"} {
		go func() {
			<-start
			order := makeOrder(trade)
			results <- reservation{trade, order.ReserveForCheckout(&plan)}
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a.err != nil {
		a, b = b, a
	}
	require.NoError(t, a.err)
	require.Error(t, b.err)
	var orders []model.SubscriptionOrder
	require.NoError(t, db.Find(&orders).Error)
	require.Len(t, orders, 1)
	require.NotEmpty(t, orders[0].PlanSnapshot)
	require.NoError(t, db.Table("subscription_plans").Where("id = ?", plan.Id).Updates(map[string]any{
		"price_amount": 20, "duration_value": 10, "enabled": false, "total_amount": 300,
		"quota_reset_period": model.SubscriptionResetNever, "allow_wallet_overflow": true,
	}).Error)
	for range 2 {
		require.NoError(t, model.CompleteSubscriptionOrder(a.trade, "{}", model.PaymentProviderCreem, ""))
	}
	var grants []model.UserSubscription
	require.NoError(t, db.Where("user_id = ?", user.Id).Find(&grants).Error)
	require.Len(t, grants, 1)
	require.EqualValues(t, 160, grants[0].AmountTotal)
	require.False(t, grants[0].AllowWalletOverflow)
	require.Equal(t, model.SubscriptionResetDaily, grants[0].PurchasedResetPeriod)
	require.EqualValues(t, 3*86400, grants[0].EndTime-grants[0].StartTime)
	require.Greater(t, grants[0].NextResetTime, grants[0].StartTime)
}
