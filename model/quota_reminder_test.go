package model

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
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
	beforeHook, enabled, threshold := OnWalletQuotaDrop, common.QuotaRemindEnabled, common.QuotaRemindThreshold
	qualifyWalletProjection(t)
	t.Cleanup(func() {
		_ = ClearWalletQuotaReminder(f.user.Id)
		OnWalletQuotaDrop, common.QuotaRemindEnabled, common.QuotaRemindThreshold = beforeHook, enabled, threshold
	})
	common.QuotaRemindEnabled = true
	common.QuotaRemindThreshold = 100
	var changes []int
	OnWalletQuotaDrop = func(drop WalletQuotaDrop) {
		require.Equal(t, f.user.Id, drop.UserID)
		after, err := GetSettledUserQuota(drop.UserID)
		require.NoError(t, err)
		require.Equal(t, after, drop.Balance)
		changes = append(changes, drop.Balance)
	}
	events := []SpeedBillingEvent{f.event("notice-a", 55), f.event("notice-b", 65)}
	for range 2 {
		_, err := SettleSpeedBillingBatch(t.Context(), events)
		require.NoError(t, err)
	}
	require.Equal(t, []int{80}, changes)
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

func qualifyWalletProjection(t *testing.T) {
	t.Helper()
	previous := walletQuotaProjectionDB.Load()
	t.Cleanup(func() { walletQuotaProjectionDB.Store(previous) })
	require.True(t, ConfigureWalletQuotaProjection(t.Context()))
}

func recordWalletDrops(t *testing.T, threshold int) func() []int {
	t.Helper()
	qualifyWalletProjection(t)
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

func TestWalletQuotaReminderPostgresFrozenPolicy(t *testing.T) {
	for _, tc := range []struct {
		name            string
		startOn, nextOn bool
		nextThreshold   int
	}{
		{"enable_after_select", false, true, 1000},
		{"disable_after_select", true, false, 1000},
		{"lower_threshold_after_select", true, true, 900},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSpeedBillingPostgresFixture(t, 1100, 0, 0)
			require.NoError(t, DB.AutoMigrate(&BillingFinalization{}))
			drops := recordWalletDrops(t, 1000)
			setSite := func(on bool, threshold int) {
				require.True(t, common.OptionMapRWMutex.TryLock(), "the options lock must not span SQL")
				common.QuotaRemindEnabled, common.QuotaRemindThreshold = on, threshold
				common.OptionMapRWMutex.Unlock()
			}
			setSite(tc.startOn, 1000)

			// At this point the projection's selected columns can no longer
			// change. A later option refresh must not change the UPDATE or
			// suppress a committed drop earned under the captured policy.
			const hook = "wallet-reminder-hot-refresh"
			var selected string
			var projected bool
			require.NoError(t, DB.Callback().Query().After("gorm:query").Register(hook, func(tx *gorm.DB) {
				if selected == "" && tx.Statement.Table == "users" && strings.Contains(tx.Statement.SQL.String(), "FOR UPDATE") {
					selected = tx.Statement.SQL.String()
					setSite(tc.nextOn, tc.nextThreshold)
				}
			}))
			t.Cleanup(func() { require.NoError(t, DB.Callback().Query().Remove(hook)) })
			require.NoError(t, DB.Callback().Update().After("gorm:update").Register(hook, func(tx *gorm.DB) {
				if tx.Statement.Table == "users" && strings.Contains(tx.Statement.SQL.String(), "reminder_quota") {
					projected = true
				}
			}))
			t.Cleanup(func() { require.NoError(t, DB.Callback().Update().Remove(hook)) })
			result, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{f.event("policy", 150)})
			require.NoError(t, err)
			require.Equal(t, 1, result.Applied)
			require.NotEmpty(t, selected)
			for _, col := range []string{"setting", "email", "deleted_at"} {
				require.Equal(t, tc.startOn, strings.Contains(selected, col), col)
			}
			require.Equal(t, tc.startOn, projected)
			if tc.startOn {
				require.Equal(t, []int{950}, drops())
			} else {
				require.Empty(t, drops())
			}
			next := SnapshotWalletQuotaPolicy()
			require.Equal(t, tc.nextOn, next.notify != nil)
			if tc.nextOn {
				require.Equal(t, float64(tc.nextThreshold), next.fallback)
			}
		})
	}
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
	policy := SnapshotWalletQuotaPolicy()
	var first speedBillingCommittedUser
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		var err error
		first, err = settleSpeedBillingUserTx(tx, f.user.Id, []SpeedBillingEvent{f.event("delayed-high", 200)}, policy)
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
	// The waiter has selected its policy and is actually blocked in PostgreSQL.
	// Updating options here must not deadlock or alter its in-flight threshold.
	updated := common.OptionMapRWMutex.TryLock()
	if updated {
		common.QuotaRemindThreshold = 800
		common.OptionMapRWMutex.Unlock()
	}
	commitErr := writer.Commit().Error
	settleErr := <-done
	require.True(t, updated, "a blocked wallet transaction cannot block settings refresh")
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

// Exercise a disabled projection at the financial entry point, without
// granting any rights, using a real wallet and observing a real rollback.
func checkWalletProjectionDisabled(t *testing.T, f speedBillingFixture, drops func() []int) {
	t.Helper()
	legacy := OnSpeedWalletSettlement
	defer func() { OnSpeedWalletSettlement = legacy }()
	var fallback atomic.Int32
	OnSpeedWalletSettlement = func(User, int64) { fallback.Add(1) }
	charge := func(id string) (SpeedBillingBatchResult, error) {
		e := f.event(id, 150)
		e.TokenID, e.ChannelID = 0, 0
		return SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{e})
	}
	require.True(t, UsesWalletQuotaProjection(), "PostgreSQL cannot revert to the old latch")
	require.Nil(t, SnapshotWalletQuotaPolicy().notify)
	first, err := charge("unqualified")
	require.NoError(t, err)
	require.Equal(t, 1, first.Applied)
	second, err := charge("unqualified")
	require.NoError(t, err)
	require.Equal(t, 1, second.Duplicates)

	// Real financial errors must never be treated as optional read errors,
	// swallowed or retried even if they have an insufficient-privilege code.
	errWrite := &pgconn.PgError{Code: "42501", Message: "synthetic financial write rejection"}
	calls := 0
	const hook = "quota-no-retry-financial-denial"
	cb := DB.Callback().Update()
	require.NoError(t, cb.Before("gorm:update").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" {
			calls++
			tx.AddError(errWrite)
		}
	}))
	defer cb.Remove(hook)
	_, err = charge("unqualified-financial-failure")
	require.ErrorIs(t, err, errWrite)
	require.Equal(t, 1, calls)
	var quota int
	require.NoError(t, DB.Raw("SELECT quota FROM users WHERE id = ?", f.user.Id).Scan(&quota).Error)
	require.Equal(t, 950, quota)
	require.Empty(t, drops())
	require.Zero(t, fallback.Load())
}

func TestWalletQuotaReminderPostgresUnready(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1100, 0, 0)
	require.NoError(t, DB.AutoMigrate(&BillingFinalization{}))
	drops := recordWalletDrops(t, 1000)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.False(t, ConfigureWalletQuotaProjection(ctx))
	checkWalletProjectionDisabled(t, f, drops)
}

// Explicit opt-in only. The isolated test owner must provision this ordinary,
// non-login role separately. No production DSN or grant is accepted here.
func TestWalletQuotaReminderPostgresRestrictedRole(t *testing.T) {
	if os.Getenv("TEST_WALLET_REMINDER_ROLE") != "isolated" {
		t.Skip("requires a dedicated disposable role fixture")
	}
	cfg, err := pgx.ParseConfig(os.Getenv("TEST_MODEL_POSTGRES_DSN"))
	require.NoError(t, err)
	require.Equal(t, "newapi_wallet_fixture", cfg.Database)
	require.True(t, net.ParseIP(cfg.Host).IsLoopback())
	for _, fallback := range cfg.Fallbacks {
		require.Equal(t, cfg.Host, fallback.Host)
		require.Equal(t, cfg.Port, fallback.Port)
	}
	f := newSpeedBillingPostgresFixture(t, 1100, 0, 0)
	require.NoError(t, DB.AutoMigrate(&BillingFinalization{}))
	drops := recordWalletDrops(t, 1000)

	// A dedicated pool, not a session leaked back into the fixture owner's pool.
	pool := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE newapi_wallet_reminder_fixture")
		return err
	}))
	defer pool.Close()
	restricted, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	var roleOK bool
	require.NoError(t, pool.QueryRowContext(t.Context(), `
		SELECT current_user = 'newapi_wallet_reminder_fixture'
		   AND NOT (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb OR rolcanlogin)
		   AND NOT has_column_privilege('users','email','SELECT')
		   AND NOT has_column_privilege('billing_finalizations','source_held','SELECT')
		   AND has_column_privilege('users','quota','UPDATE')
		  FROM pg_roles WHERE rolname = current_user`).Scan(&roleOK))
	require.True(t, roleOK)
	owner := DB
	defer func() { DB = owner }()
	DB = restricted
	require.Nil(t, SnapshotWalletQuotaPolicy().notify, "a replacement pool cannot inherit the owner's readiness")
	require.False(t, ConfigureWalletQuotaProjection(t.Context()))
	checkWalletProjectionDisabled(t, f, drops)
}
