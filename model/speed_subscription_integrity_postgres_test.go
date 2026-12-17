package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSpeedSubscriptionRefundOrderingPostgres(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 200, 0, 0)
	sub := UserSubscription{UserId: f.user.Id, AmountTotal: 100, QuotaPeriod: 3, Status: "active", EndTime: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, DB.Session(&gorm.Session{SkipHooks: true}).Create(&sub).Error)
	spend := f.event("sub-order", 60)
	spend.FundingSource, spend.SubscriptionID, spend.SubscriptionPeriod = "subscription", sub.Id, 3
	refund := spend
	refund.EventID, refund.Adjustment, refund.Quota = "refund:"+spend.RequestID, true, -60
	assertState := func(used int64, remaining int, receipts int64) {
		t.Helper()
		var n int64
		require.NoError(t, DB.Model(&SpeedBillingReceipt{}).Where("user_id = ?", f.user.Id).Count(&n).Error)
		require.Equal(t, receipts, n)
		require.NoError(t, DB.First(&sub, sub.Id).Error)
		require.Equal(t, used, sub.AmountUsed)
		var token Token
		require.NoError(t, DB.First(&token, f.key.Id).Error)
		require.Equal(t, remaining, token.RemainQuota)
		var user User
		require.NoError(t, DB.First(&user, f.user.Id).Error)
		require.Equal(t, 200, user.Quota)
	}
	_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{refund})
	require.ErrorIs(t, err, errSpeedChargeNotRefundable)
	assertState(0, 10000, 0)
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{spend})
	require.NoError(t, err)
	assertState(60, 9940, 1)
	wrong := refund
	wrong.SubscriptionPeriod++
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{wrong})
	require.ErrorIs(t, err, errSpeedChargeNotRefundable)
	assertState(60, 9940, 1)
	// A fresh database read already includes the spend. Publishing the same
	// committed result must neither apply it again nor mutate the reader.
	cold, err := GetSpeedBillingAccount(t.Context(), f.user.Id)
	require.NoError(t, err)
	require.Len(t, cold.Subscriptions, 1)
	publishSpeedBillingCommit(t.Context(), speedBillingCommittedUser{user: f.user, events: []SpeedBillingEvent{spend}})
	current, err := GetSpeedBillingAccount(t.Context(), f.user.Id)
	require.NoError(t, err)
	require.EqualValues(t, 60, current.Subscriptions[0].AmountUsed)
	require.EqualValues(t, 60, cold.Subscriptions[0].AmountUsed)
	result, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{refund, refund})
	require.NoError(t, err)
	require.Equal(t, 1, result.Duplicates)
	assertState(0, 10000, 2)
	extra := refund
	extra.EventID += "-extra"
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{extra})
	require.ErrorIs(t, err, errSpeedChargeNotRefundable)
	assertState(0, 10000, 2)

	spend.RequestID += "-next"
	spend.EventID += "-next"
	refund.RequestID, refund.EventID = spend.RequestID, "refund:"+spend.RequestID
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{refund, spend})
	require.NoError(t, err)
	assertState(0, 10000, 4)
	spend.RequestID += "-late"
	spend.EventID += "-late"
	refund.RequestID, refund.EventID = spend.RequestID, "refund:"+spend.RequestID
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{spend})
	require.NoError(t, err)
	require.NoError(t, DB.Table("user_subscriptions").Where("id = ?", sub.Id).Updates(map[string]any{"quota_period": 4, "amount_used": 12}).Error)
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{refund})
	require.NoError(t, err)
	assertState(12, 10000, 6)
}

func TestSpeedSubscriptionHoldsUseAllowancePeriod(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 200, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	req := SpeedBillingReserveRequest{RequestID: "old", UserID: f.user.Id, TokenID: f.key.Id, Quota: 80, Balance: 100, TokenBalance: 120, SubscriptionID: 7, SubscriptionPeriod: 1}
	old, err := SpeedBillingReserve(t.Context(), req)
	require.NoError(t, err)
	require.True(t, old.Reserved)
	req.RequestID, req.Quota = "next", 30
	_, err = SpeedBillingReserve(t.Context(), req)
	require.ErrorIs(t, err, ErrSpeedBillingInsufficientBalance)
	req.SubscriptionPeriod++
	next, err := SpeedBillingReserve(t.Context(), req)
	require.NoError(t, err)
	require.True(t, next.Reserved)
	req.RequestID, req.Quota = "shared-token", 15
	_, err = SpeedBillingReserve(t.Context(), req)
	require.ErrorIs(t, err, ErrSpeedBillingInsufficientToken)
	require.NoError(t, SpeedBillingRelease(t.Context(), old))
	require.NoError(t, SpeedBillingRelease(t.Context(), old))
	require.Equal(t, "30", common.RDB.HGet(t.Context(), speedBillingHoldKeys(f.user.Id)[2], "subscription:7:2").Val())
	require.NoError(t, SpeedBillingRelease(t.Context(), next))
}

func TestSpeedSubscriptionWorkerIsolatesRefundDependency(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 200, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.MaxRetries = 1
	r := &speedBillingRuntime{config: cfg}
	bad := f.event("missing", -60)
	bad.Adjustment, bad.FundingSource, bad.SubscriptionID, bad.SubscriptionPeriod = true, "subscription", 12, 5
	ok := f.event("normal", 10)
	r.flush([]speedBillingTicket{{id: "10-0", event: bad}, {id: "11-0", event: ok}})
	var rows []SpeedBillingReceipt
	require.NoError(t, DB.Where("user_id = ?", f.user.Id).Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, ok.EventID, rows[0].EventID)
	entries, err := common.RDB.XRange(t.Context(), cfg.Stream+":dead", "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "10-0", entries[0].Values["source_id"])
}
