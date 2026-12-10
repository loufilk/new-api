package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSpeedBillingSubscriptionSnapshotsAreIsolated(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.BalanceCacheTTL = time.Hour
	require.NoError(t, common.SetSpeedBillingConfig(cfg))

	sub := UserSubscription{UserId: f.user.Id, AmountTotal: 100, AmountUsed: 3, QuotaPeriod: 1, Status: "active", EndTime: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, DB.Session(&gorm.Session{SkipHooks: true}).Create(&sub).Error)

	cold, err := GetSpeedBillingAccount(t.Context(), f.user.Id)
	require.NoError(t, err)
	require.Len(t, cold.Subscriptions, 1)
	cold.Subscriptions[0].AmountUsed = 99
	warm, err := GetSpeedBillingAccount(t.Context(), f.user.Id)
	require.NoError(t, err)
	require.Len(t, warm.Subscriptions, 1)
	require.EqualValues(t, 3, warm.Subscriptions[0].AmountUsed)
	warm.Subscriptions[0].AmountUsed = 98

	speedBillingAccounts.RLock()
	before := speedBillingAccounts.values[f.user.Id]
	speedBillingAccounts.RUnlock()
	require.Len(t, before.account.Subscriptions, 1)
	require.EqualValues(t, 3, before.account.Subscriptions[0].AmountUsed)

	first, second := f.event("subscription-snapshot-first", 5), f.event("subscription-snapshot-second", 7)
	for _, event := range []*SpeedBillingEvent{&first, &second} {
		event.FundingSource, event.SubscriptionID, event.SubscriptionPeriod = "subscription", sub.Id, sub.QuotaPeriod
	}
	result, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{first, second})
	require.NoError(t, err)
	require.Equal(t, 2, result.Applied)

	// A reader may keep the previously published slice after unlocking.
	require.EqualValues(t, 3, before.account.Subscriptions[0].AmountUsed)
	after, err := GetSpeedBillingAccount(t.Context(), f.user.Id)
	require.NoError(t, err)
	require.Len(t, after.Subscriptions, 1)
	require.EqualValues(t, 15, after.Subscriptions[0].AmountUsed)
}
