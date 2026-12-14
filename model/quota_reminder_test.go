package model

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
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
