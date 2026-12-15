package model

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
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

func recordWalletDrops(t *testing.T, threshold int) func() []int {
	t.Helper()
	hook, on, oldThreshold := OnWalletQuotaDrop, common.QuotaRemindEnabled, common.QuotaRemindThreshold
	t.Cleanup(func() {
		OnWalletQuotaDrop, common.QuotaRemindEnabled, common.QuotaRemindThreshold = hook, on, oldThreshold
	})
	common.QuotaRemindEnabled, common.QuotaRemindThreshold = true, threshold
	var mu sync.Mutex
	var drops []int
	OnWalletQuotaDrop = func(drop WalletQuotaDrop) {
		mu.Lock()
		defer mu.Unlock()
		drops = append(drops, drop.Balance)
	}
	return func() []int {
		mu.Lock()
		defer mu.Unlock()
		return append([]int(nil), drops...)
	}
}

func TestWalletQuotaReminderPostgresUpgradeAndProjectionGate(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 900, 0, 0)
	require.NoError(t, DB.AutoMigrate(&BillingFinalization{}))
	drops := recordWalletDrops(t, 1000)
	var projected []bool
	const hook = "wallet-reminder-projection-gate"
	require.NoError(t, DB.Callback().Update().After("gorm:update").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" && strings.Contains(tx.Statement.SQL.String(), "used_quota") {
			projected = append(projected, strings.Contains(tx.Statement.SQL.String(), "reminder_quota"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, DB.Callback().Update().Remove(hook)) })
	settle := func(id string, amount int) {
		t.Helper()
		_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{f.event(id, amount)})
		require.NoError(t, err)
	}
	settle("already-low-before-upgrade", 10)
	require.Empty(t, drops(), "an old low balance is not a fresh crossing, even with no Redis mark")
	common.QuotaRemindThreshold = 800
	settle("high", 10)
	common.QuotaRemindEnabled = false
	settle("site-off", 100)
	common.QuotaRemindEnabled = true
	require.NoError(t, DB.Model(&User{}).Where("id = ?", f.user.Id).Update("setting", `{"quota_warning_enabled":false}`).Error)
	settle("user-off", 10)
	require.Empty(t, drops())
	require.NoError(t, DB.Model(&User{}).Where("id = ?", f.user.Id).Update("setting", `{"quota_warning_threshold":760}`).Error)
	settle("equal", 10)
	settle("cross", 1)
	require.Equal(t, []int{759}, drops())
	require.Equal(t, []bool{true, false, false, false, false, true}, projected, "only potential drops may sum holds under the wallet lock")
}

func TestWalletQuotaReminderPostgresBatchRearmAndOutOfOrder(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 900, 0, 0)
	require.NoError(t, DB.AutoMigrate(&BillingFinalization{}))
	held := BillingFinalization{RequestID: fmt.Sprintf("quota-mixed-%d", f.user.Id), UserID: f.user.Id,
		Source: "wallet", State: BillingHeld, SourceHeld: 400, Paid: 400, PreConsumed: 400}
	require.NoError(t, DB.Create(&held).Error)
	t.Cleanup(func() { require.NoError(t, DB.Delete(&held).Error) })
	drops := recordWalletDrops(t, 1000)
	// Simulate the first post-commit handler pausing. Its spendable 700
	// appears low, but this snapshot's effective balance is still 1100.
	var first speedBillingCommittedUser
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		var err error
		first, err = settleSpeedBillingUserTx(tx, f.user.Id, []SpeedBillingEvent{f.event("delayed-high", 200)})
		return err
	}))
	charge := func(events ...SpeedBillingEvent) {
		t.Helper()
		_, err := SettleSpeedBillingBatch(t.Context(), events)
		require.NoError(t, err)
	}
	charge(f.event("first-low", 200))
	require.Equal(t, []int{900}, drops())
	first.reminder.publish(first.events)
	charge(f.event("still-low", 10))
	require.Equal(t, []int{900}, drops(), "a delayed high must not rearm a newer low")

	_, err := CreditQuota(LedgerEntry{UserId: f.user.Id, Account: AccountPaid, Delta: 210, Reason: LedgerReasonAdminAdd, ReferenceType: "reminder", ReferenceId: fmt.Sprint(f.user.Id)})
	require.NoError(t, err)
	// 1100 -> 900 -> 1100 -> 850. Intermediate charges are committed
	// ledger entries, even when they share one users UPDATE.
	spend := f.event("second-low", 200)
	refund, again := spend, spend
	refund.EventID, refund.Quota, refund.Adjustment = "refund:"+spend.RequestID, -200, true
	again.EventID, again.Quota, again.Adjustment = "adjust:"+spend.RequestID, 250, true
	for range 2 {
		charge(spend, refund, again, again)
	}
	require.Equal(t, []int{900, 900, 850}, drops())
}

func TestWalletQuotaReminderPostgresWaitingOnStrictReservation(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1100, 0, 0)
	require.NoError(t, DB.AutoMigrate(&BillingFinalization{}))
	drops := recordWalletDrops(t, 1000)
	pool, err := DB.DB()
	require.NoError(t, err)
	if pool.Stats().MaxOpenConnections == 1 {
		pool.SetMaxOpenConns(2)
		t.Cleanup(func() { pool.SetMaxOpenConns(1) })
	}
	owner := BillingFinalization{RequestID: fmt.Sprintf("quota-wait-%d", f.user.Id), UserID: f.user.Id, Source: "wallet", State: BillingHeld, SourceHeld: 400, Paid: 400, PreConsumed: 400}
	t.Cleanup(func() {
		require.NoError(t, DB.Where("request_id = ?", owner.RequestID).Delete(&BillingFinalization{}).Error)
	})
	writer := DB.Begin()
	require.NoError(t, writer.Error)
	defer writer.Rollback()
	require.NoError(t, writer.Model(&User{}).Where("id = ?", f.user.Id).Updates(map[string]any{"quota": 700, "quota_paid": 700}).Error)
	require.NoError(t, writer.Create(&owner).Error)
	done := make(chan error, 1)
	go func() {
		_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{f.event("waited", 200)})
		done <- err
	}()
	// Establish an actual row-lock wait. Reading the hold in the waiting
	// FOR UPDATE's own statement would miss the just-committed reservation.
	var waited bool
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		err = writer.Raw("SELECT EXISTS (SELECT 1 FROM pg_locks WHERE NOT granted AND transactionid = pg_current_xact_id()::xid)").Scan(&waited).Error
		if err != nil || waited {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	commitErr := writer.Commit().Error
	settleErr := <-done
	require.NoError(t, err)
	require.True(t, waited)
	require.NoError(t, commitErr)
	require.NoError(t, settleErr)
	require.Equal(t, []int{900}, drops())
}

func TestWalletQuotaReminderPostgresMeasuredRefunds(t *testing.T) {
	t.Run("single", func(t *testing.T) {
		f := measuredRefundPostgresFixture(t, false)
		drops := recordWalletDrops(t, 950)
		for range 2 {
			_, err := SettleMeasuredWalletRefund(t.Context(), f.owner, 70, f.recovery)
			require.NoError(t, err)
		}
		require.Equal(t, []int{930}, drops())
	})
	t.Run("batch including replay", func(t *testing.T) {
		_, items := measuredRefundBatchPostgresFixture(t, 70, 0, 50)
		drops := recordWalletDrops(t, 900)
		_, err := SettleMeasuredWalletRefund(t.Context(), items[0].Receipt, 70, items[0].Recovery)
		require.NoError(t, err)
		require.Empty(t, drops(), "930 with two outstanding holds")
		for range 2 {
			_, err := SettleMeasuredWalletRefundBatch(t.Context(), items)
			require.NoError(t, err)
		}
		require.Equal(t, []int{880}, drops(), "subtract only fresh holds, not a replay in the same batch")
	})
}
