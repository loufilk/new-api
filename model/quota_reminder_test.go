package model

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWalletQuotaReminderConcurrentClaim(t *testing.T) {
	old := common.RedisEnabled
	common.RedisEnabled = false
	const id = 12004801
	t.Cleanup(func() { _ = ClearWalletQuotaReminder(id); common.RedisEnabled = old })
	var winners atomic.Int32
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if ok, err := ClaimWalletQuotaReminder(id, true); err == nil && ok {
				winners.Add(1)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, winners.Load())
	claimed, err := ClaimWalletQuotaReminder(id, false)
	require.NoError(t, err)
	require.False(t, claimed)
	claimed, err = ClaimWalletQuotaReminder(id, true)
	require.NoError(t, err)
	require.True(t, claimed)
}

func TestWalletQuotaReminderPostgresCommit(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 200, 0, 0)
	require.NoError(t, DB.AutoMigrate(&BillingFinalization{}))
	beforeHook, enabled, threshold := OnSpeedWalletSettlement, common.QuotaRemindEnabled, common.QuotaRemindThreshold
	t.Cleanup(func() {
		_ = ClearWalletQuotaReminder(f.user.Id)
		OnSpeedWalletSettlement, common.QuotaRemindEnabled, common.QuotaRemindThreshold = beforeHook, enabled, threshold
	})
	common.QuotaRemindEnabled = true
	common.QuotaRemindThreshold = 100
	var changes [][2]int64
	OnSpeedWalletSettlement = func(u User, before int64) {
		require.Equal(t, f.user.Id, u.Id)
		after, err := GetSettledUserQuota(u.Id)
		require.NoError(t, err)
		require.Equal(t, after, u.Quota)
		changes = append(changes, [2]int64{before, int64(u.Quota)})
	}
	events := []SpeedBillingEvent{f.event("notice-a", 55), f.event("notice-b", 65)}
	for range 2 {
		_, err := SettleSpeedBillingBatch(t.Context(), events)
		require.NoError(t, err)
	}
	require.Equal(t, [][2]int64{{200, 80}}, changes)
	ok, err := ClaimWalletQuotaReminder(f.user.Id, true)
	require.NoError(t, err)
	require.True(t, ok)
	rearmWalletQuotaReminderIfRecovered(f.user.Id)
	ok, err = ClaimWalletQuotaReminder(f.user.Id, true)
	require.NoError(t, err)
	require.False(t, ok)
	common.QuotaRemindThreshold = 80
	rearmWalletQuotaReminderIfRecovered(f.user.Id)
	ok, err = ClaimWalletQuotaReminder(f.user.Id, true)
	require.NoError(t, err)
	require.True(t, ok)
}

func TestSettledUserQuotaIncludesOnlyOpenWalletHolds(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 900, 0, 0)
	other := newSpeedBillingPostgresFixture(t, 700, 0, 0)
	require.NoError(t, DB.AutoMigrate(&BillingFinalization{}))
	t.Cleanup(func() {
		require.NoError(t, DB.Where("user_id IN ?", []int{f.user.Id, other.user.Id}).Delete(&BillingFinalization{}).Error)
	})
	balance, err := GetSettledUserQuota(f.user.Id)
	require.NoError(t, err)
	assert.Equal(t, 900, balance, "an empty owner set does not turn the balance into NULL")

	for _, tc := range []struct {
		name, source, state string
		held                int
		otherUser           bool
	}{
		{name: "held", source: "wallet", state: BillingHeld, held: 100},
		{name: "delivery_unknown", source: "wallet", state: BillingDeliveryUnknown, held: 100},
		{name: "settlement_review", source: "wallet", state: BillingSettlementReview, held: 100},
		{name: "refund_ready", source: "wallet", state: BillingRefundReady, held: 100},
		{name: "refund_review", source: "wallet", state: BillingRefundReview, held: 100},
		{name: "settled", source: "wallet", state: BillingSettled, held: 10000},
		{name: "refunded", source: "wallet", state: BillingRefunded, held: 10000},
		{name: "task_owned", source: "wallet", state: BillingTaskOwned, held: 10000},
		{name: "operator_closed", source: "wallet", state: BillingOperatorClosed, held: 10000},
		{name: "legacy_refund_pending", source: "wallet", state: BillingRefundPending, held: 10000},
		{name: "subscription", source: "subscription", state: BillingHeld, held: 10000},
		{name: "funded_lane", source: billingLaneV1Source, state: "lane_held_v1", held: 10000},
		{name: "other_user", source: "wallet", state: BillingHeld, held: 20000, otherUser: true},
	} {
		userID := f.user.Id
		if tc.otherUser {
			userID = other.user.Id
		}
		owner := BillingFinalization{
			RequestID: fmt.Sprintf("quota-notice-%d-%s", f.user.Id, tc.name), UserID: userID,
			Source: tc.source, State: tc.state, SourceHeld: tc.held, PreConsumed: tc.held,
		}
		if tc.source == "wallet" {
			owner.Paid = tc.held
		} else if tc.source == "subscription" {
			owner.SubscriptionID, owner.SubscriptionPeriod = 1, 1
		}
		if tc.state == BillingSettlementReview {
			owner.ActualQuota = 80 // Frozen usage has not yet changed the wallet.
		}
		require.NoError(t, DB.Create(&owner).Error)
	}

	balance, err = GetSettledUserQuota(f.user.Id)
	require.NoError(t, err)
	assert.Equal(t, 1400, balance, "only five versioned open wallet holds are added back")
	otherBalance, err := GetSettledUserQuota(other.user.Id)
	require.NoError(t, err)
	assert.Equal(t, 20700, otherBalance, "another user's holds stay on that user's balance")
	var stored User
	require.NoError(t, DB.First(&stored, f.user.Id).Error)
	assert.Equal(t, 900, stored.Quota, "the reminder projection never changes spendable quota")
}
