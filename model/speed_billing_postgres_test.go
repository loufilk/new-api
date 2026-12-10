package model

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var speedBillingFixtureSerial atomic.Int64

type speedBillingFixture struct {
	user    User
	key     Token
	channel Channel
}

func newSpeedBillingPostgresFixture(t testing.TB, paid, bonus, reward int) speedBillingFixture {
	t.Helper()
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires disposable PostgreSQL TEST_MODEL_POSTGRES_DSN")
	}
	oldConfig, oldRedis := common.SpeedBillingConfigSnapshot(), common.RedisEnabled
	cfg := common.DefaultSpeedBillingConfig()
	cfg.Stream = fmt.Sprintf("newapi:speed:test:%d", speedBillingFixtureSerial.Add(1))
	cfg.Consumer = "stable-test-worker"
	cfg.RedisTimeout = time.Second
	cfg.FlushInterval = 10 * time.Millisecond
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	common.RedisEnabled = false
	t.Cleanup(func() { require.NoError(t, common.SetSpeedBillingConfig(oldConfig)); common.RedisEnabled = oldRedis })
	require.NoError(t, MigrateSpeedBilling(DB))
	f := speedBillingFixture{user: User{Username: fmt.Sprintf("speed-%d", speedBillingFixtureSerial.Add(1)),
		AffCode: fmt.Sprintf("sp%d", speedBillingFixtureSerial.Add(1)), Quota: paid + bonus + reward,
		QuotaPaid: paid, QuotaBonus: bonus, QuotaReward: reward, Status: common.UserStatusEnabled, AuthVersion: 1}}
	require.NoError(t, DB.Create(&f.user).Error)
	f.key = Token{UserId: f.user.Id, Key: fmt.Sprintf("synthetic-speed-key-%d", f.user.Id), RemainQuota: 10000,
		Status: common.TokenStatusEnabled, ExpiredTime: -1}
	require.NoError(t, DB.Create(&f.key).Error)
	f.channel = Channel{Name: fmt.Sprintf("synthetic-speed-channel-%d", f.user.Id)}
	require.NoError(t, DB.Create(&f.channel).Error)
	t.Cleanup(func() {
		InvalidateSpeedBillingAccount(f.user.Id)
		// Tests share one disposable database. Remove only this fixture's
		// rows so unfiltered statistics in later tests cannot count our usage.
		for _, query := range []string{
			"DELETE FROM bonus_source_restorations WHERE allocation_id IN (SELECT id FROM bonus_source_allocations WHERE user_id = ?)",
			"DELETE FROM bonus_source_removals WHERE user_id = ?",
			"DELETE FROM bonus_source_allocations WHERE user_id = ?",
			"DELETE FROM bonus_source_states WHERE user_id = ?",
			"DELETE FROM bonus_source_lots WHERE user_id = ?",
			"DELETE FROM bonus_source_accounts WHERE user_id = ?",
			"DELETE FROM bonus_source_anomalies WHERE user_id = ?",
			"DELETE FROM speed_billing_receipts WHERE user_id = ?",
			"DELETE FROM speed_billing_usage_buckets WHERE user_id = ?",
			"DELETE FROM quota_data WHERE user_id = ?",
			"DELETE FROM balance_ledger WHERE user_id = ?",
			"DELETE FROM balance_ledger_operations WHERE user_id = ?",
			"DELETE FROM user_subscriptions WHERE user_id = ?",
			"DELETE FROM tokens WHERE user_id = ?",
			"DELETE FROM users WHERE id = ?",
		} {
			require.NoError(t, DB.Exec(query, f.user.Id).Error)
		}
		require.NoError(t, LOG_DB.Exec("DELETE FROM logs WHERE user_id = ?", f.user.Id).Error)
		require.NoError(t, DB.Exec("DELETE FROM channels WHERE id = ?", f.channel.Id).Error)
		InvalidateLogStatistics(f.user.Id)
	})
	return f
}

func (f speedBillingFixture) event(suffix string, quota int) SpeedBillingEvent {
	request := fmt.Sprintf("speed-request-%d-%s", f.user.Id, suffix)
	return SpeedBillingEvent{EventID: "spend:" + request, RequestID: request, UserID: f.user.Id, TokenID: f.key.Id,
		Quota: quota, FundingSource: "wallet", ModelName: "synthetic-speed", Group: "default", ChannelID: f.channel.Id,
		CreatedAt: 1800000000, PromptTokens: 10, CompletionTokens: 20, CacheReadTokens: 3, CacheCreationTokens: 2, NodeName: "test-node"}
}

func TestSpeedBillingPostgresBatchAndReplay(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 200, 0, 0)
	// A second migration upgrades existing rows without changing their identity.
	require.NoError(t, MigrateSpeedBilling(DB))
	events := []SpeedBillingEvent{f.event("a", 70), f.event("b", 90), f.event("c", 140)}
	events = append(events, events[0])
	updates := map[string]int{}
	const callback = "speed:batch-count"
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) { updates[tx.Statement.Table]++ }))
	t.Cleanup(func() { _ = DB.Callback().Update().Remove(callback) })
	result, err := SettleSpeedBillingBatch(t.Context(), events)
	require.NoError(t, err)
	assert.Equal(t, SpeedBillingBatchResult{Applied: 3, Duplicates: 1, Quota: 300}, result)
	assert.Equal(t, 1, updates["users"], "a hot account has one wallet/statistics update per microbatch")
	assert.Equal(t, 1, updates["tokens"])
	assert.Equal(t, 1, updates["channels"])
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, -100, user.QuotaPaid)
	assert.Equal(t, -100, user.Quota)
	assert.Equal(t, 300, user.UsedQuota)
	assert.Equal(t, 3, user.RequestCount)
	var key Token
	require.NoError(t, DB.First(&key, f.key.Id).Error)
	assert.Equal(t, 9700, key.RemainQuota)
	assert.Equal(t, 300, key.UsedQuota)
	var total SpeedBillingUsageBucket
	require.NoError(t, DB.Where("user_id = ? AND token_id = 0 AND channel_id = 0 AND model_name = '' AND use_group = '' AND node_name = ''", user.Id).First(&total).Error)
	assert.EqualValues(t, 300, total.Quota)
	assert.EqualValues(t, 3, total.RequestCount)
	assert.EqualValues(t, 9, total.CacheReadTokens)
	assert.EqualValues(t, 6, total.CacheCreationTokens)
	assert.EqualValues(t, 0, total.BucketAt%900)
	var details []SpeedBillingUsageBucket
	require.NoError(t, DB.Where("user_id = ? AND token_id = ?", user.Id, key.Id).Find(&details).Error)
	require.Len(t, details, 1)
	assert.Equal(t, "test-node", details[0].NodeName)
	assert.Equal(t, total.Quota, details[0].Quota)
	result, err = SettleSpeedBillingBatch(t.Context(), events)
	require.NoError(t, err)
	assert.Equal(t, 0, result.Applied)
	assert.Equal(t, 4, result.Duplicates)
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, -100, user.Quota)
	var count int64
	require.NoError(t, DB.Model(&BalanceLedger{}).Where("user_id = ? AND reference_type = ?", user.Id, "speed_relay").Count(&count).Error)
	assert.EqualValues(t, 3, count)
	// A late replay from another gateway is serialized by the same user lock.
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{events[0]})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, 300, user.UsedQuota)
}

func TestSpeedBillingReceiptBelongsToOriginalAccount(t *testing.T) {
	first := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	second := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	event := first.event("shared-id", 7)
	_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{event})
	require.NoError(t, err)
	collision := second.event("other-account", 9)
	collision.EventID = event.EventID
	result, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{collision})
	require.ErrorIs(t, err, ErrLedgerIdempotencyConflict)
	require.Zero(t, result)
	var user User
	require.NoError(t, DB.First(&user, second.user.Id).Error)
	require.Equal(t, 100, user.Quota)
	result, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{event})
	require.NoError(t, err)
	require.Equal(t, SpeedBillingBatchResult{Duplicates: 1}, result)
}

func TestSpeedBillingPostgresRollbackAndOriginalAccountRefund(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 100, 50)
	first := f.event("bonus", 150)
	first.BonusEligible = true
	second := f.event("paid", 120)
	const callback = "speed:rollback"
	injected := errors.New("injected wallet update failure")
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" {
			tx.AddError(injected)
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Update().Remove(callback) })
	_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{first, second})
	require.ErrorIs(t, err, injected)
	require.NoError(t, DB.Callback().Update().Remove(callback))
	var receipts int64
	require.NoError(t, DB.Model(&SpeedBillingReceipt{}).Where("user_id = ?", f.user.Id).Count(&receipts).Error)
	assert.Zero(t, receipts, "receipt, ledger and money all roll back together")
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{first, second})
	require.NoError(t, err)
	refund := first
	refund.EventID, refund.Quota, refund.Adjustment = "refund:"+first.RequestID, -150, true
	refund.PromptTokens, refund.CompletionTokens, refund.CacheReadTokens, refund.CacheCreationTokens = 0, 0, 0, 0
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{refund})
	require.NoError(t, err)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, -20, user.QuotaPaid, "cancelling a bonus-paid task must not mint paid quota")
	assert.Equal(t, 100, user.QuotaBonus)
	assert.Equal(t, 50, user.QuotaReward)
	assert.Equal(t, 130, user.Quota)
	assert.Equal(t, 120, user.UsedQuota)
	assert.Equal(t, 2, user.RequestCount, "a correction does not count another model request")
	var states []BonusSourceState
	require.NoError(t, DB.Where("user_id = ?", user.Id).Find(&states).Error)
	require.Len(t, states, 1)
	assert.Equal(t, 100, states[0].Available)
	assert.Zero(t, states[0].Outstanding)
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{refund})
	require.NoError(t, err)
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, 130, user.Quota)
}

func TestSpeedBillingPostgresDoesNotReuseExpiredOrRevokedBonus(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(fmt.Sprintf("revoked_%t", revoked), func(t *testing.T) {
			f := newSpeedBillingPostgresFixture(t, 100, 100, 0)
			lot := BonusSourceLot{UserID: f.user.Id, SourceKey: fmt.Sprintf("inactive-speed-%d", f.user.Id),
				Kind: "campaign", GrantQuota: 100, RefundTerms: "restore_original_expiry"}
			if !revoked {
				lot.ExpiresAt = time.Now().Add(-time.Hour).Unix()
			}
			require.NoError(t, DB.Create(&lot).Error)
			state := BonusSourceState{LotID: lot.ID, UserID: f.user.Id, Available: 100, RevocationActive: revoked}
			require.NoError(t, DB.Create(&state).Error)
			// Imported states may exist before their account cutover marker. A
			// missing marker must not reactivate an expired/revoked source.
			event := f.event("inactive-bonus", 50)
			event.BonusEligible = true
			_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{event})
			require.NoError(t, err)
			var user User
			require.NoError(t, DB.First(&user, f.user.Id).Error)
			require.Equal(t, 50, user.QuotaPaid)
			require.Equal(t, 100, user.QuotaBonus)
			require.NoError(t, DB.First(&state, lot.ID).Error)
			require.Equal(t, 100, state.Available)
			require.Zero(t, state.Outstanding)
		})
	}
}

func TestSpeedBillingPostgresSubscriptionPeriod(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	sub := UserSubscription{UserId: f.user.Id, AmountTotal: 100, QuotaPeriod: 3, Status: "active", EndTime: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, DB.Session(&gorm.Session{SkipHooks: true}).Create(&sub).Error)
	event := f.event("subscription", 125)
	event.FundingSource, event.SubscriptionID, event.SubscriptionPeriod = "subscription", sub.Id, 3
	_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{event})
	require.NoError(t, err)
	require.NoError(t, DB.First(&sub, sub.Id).Error)
	assert.EqualValues(t, 125, sub.AmountUsed, "a measured spend may overrun the estimated allowance")
	require.NoError(t, DB.Table("user_subscriptions").Where("id = ?", sub.Id).Updates(map[string]any{"quota_period": 4, "amount_used": 0}).Error)
	event.EventID, event.Quota, event.Adjustment = "late:"+event.RequestID, 5, true
	_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{event})
	require.NoError(t, err)
	require.NoError(t, DB.First(&sub, sub.Id).Error)
	assert.Zero(t, sub.AmountUsed, "late usage remains in its old period receipt")
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, 100, user.Quota)
	assert.Equal(t, 130, user.UsedQuota)
	assert.Equal(t, 1, user.RequestCount)
}

func TestSpeedBillingPostgresDebtTopupAcrossStrictSwitch(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{f.event("overdraft", 150)})
	require.NoError(t, err)
	credit := func(suffix string, amount int) {
		t.Helper()
		_, err := CreditQuota(LedgerEntry{UserId: f.user.Id, Account: AccountPaid, Delta: amount, Reason: LedgerReasonTopup,
			IdempotencyKey: fmt.Sprintf("speed-debt-topup:%d:%s", f.user.Id, suffix)})
		require.NoError(t, err)
	}
	credit("partial-speed", 20)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, -30, user.QuotaPaid)
	assert.Equal(t, -30, user.Quota)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.Enabled = false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	credit("partial-strict", 10)
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, -20, user.QuotaPaid)
	credit("clear-strict", 120)
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, 100, user.QuotaPaid)
	assert.Equal(t, 100, user.Quota)
	// A persisted v3 correction still uses its original mode after the switch.
	correction := f.event("overdraft", -10)
	correction.EventID = "refund:" + correction.RequestID
	correction.Adjustment = true
	require.NoError(t, EnqueueSpeedBilling(t.Context(), correction))
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, 110, user.QuotaPaid)
}

func TestSpeedBillingPostgresDetailRetention(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	old := f.event("old-detail", 10)
	old.CreatedAt = now.AddDate(0, -25, 0).Unix()
	recent := f.event("recent-detail", 20)
	recent.CreatedAt = now.AddDate(0, -1, 0).Unix()
	_, err := SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{old, recent})
	require.NoError(t, err)
	n, err := PruneSpeedBillingDetailBuckets(t.Context(), now, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	var count int64
	require.NoError(t, DB.Model(&SpeedBillingUsageBucket{}).Where("user_id = ? AND bucket_at = ? AND token_id = ?", f.user.Id, old.CreatedAt-old.CreatedAt%900, f.key.Id).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, DB.Model(&SpeedBillingUsageBucket{}).Where("user_id = ? AND bucket_at = ? AND token_id = 0", f.user.Id, old.CreatedAt-old.CreatedAt%900).Count(&count).Error)
	assert.EqualValues(t, 1, count, "user total bucket remains permanent")
	require.NoError(t, DB.Model(&SpeedBillingReceipt{}).Where("event_id = ?", old.EventID).Count(&count).Error)
	assert.EqualValues(t, 1, count, "deduplication receipt remains permanent")
	require.NoError(t, DB.Model(&SpeedBillingUsageBucket{}).Where("user_id = ? AND bucket_at = ? AND token_id = ?", f.user.Id, recent.CreatedAt-recent.CreatedAt%900, f.key.Id).Count(&count).Error)
	assert.EqualValues(t, 1, count)
}

func speedBillingNativeRedisFixture(t testing.TB, f speedBillingFixture) {
	t.Helper()
	if os.Getenv("TEST_AUTH_REDIS_DSN") == "" {
		t.Skip("requires disposable TEST_AUTH_REDIS_DSN")
	}
	opts, err := redis.ParseURL(os.Getenv("TEST_AUTH_REDIS_DSN"))
	require.NoError(t, err)
	host, _, err := net.SplitHostPort(opts.Addr)
	require.NoError(t, err)
	require.True(t, net.ParseIP(host).IsLoopback())
	opts.ContextTimeoutEnabled = true
	opts.MaxRetries = -1
	opts.ReadTimeout, opts.WriteTimeout, opts.DialTimeout = time.Second, time.Second, time.Second
	client := redis.NewClient(opts)
	require.NoError(t, client.Ping(t.Context()).Err())
	oldRDB, oldEnabled := common.RDB, common.RedisEnabled
	common.RDB, common.RedisEnabled = client, true
	t.Cleanup(func() {
		keys := append(speedBillingHoldKeys(f.user.Id), common.SpeedBillingConfigSnapshot().Stream, common.SpeedBillingConfigSnapshot().Stream+":dead", common.SpeedBillingConfigSnapshot().Stream+":retries")
		require.NoError(t, client.Del(context.Background(), keys...).Err())
		require.NoError(t, client.Close())
		common.RDB, common.RedisEnabled = oldRDB, oldEnabled
	})
}

func TestSpeedBillingRedisReservation(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	request := SpeedBillingReserveRequest{RequestID: "hold-a", UserID: f.user.Id, TokenID: f.key.Id, Quota: 60, Balance: 100, TokenBalance: 100}
	hold, err := SpeedBillingReserve(t.Context(), request)
	require.NoError(t, err)
	require.True(t, hold.Reserved)
	request.RequestID = "hold-b"
	_, err = SpeedBillingReserve(t.Context(), request)
	require.ErrorIs(t, err, ErrSpeedBillingInsufficient)
	request.RequestID, request.Quota = "hold-a", 80
	hold, err = SpeedBillingReserve(t.Context(), request)
	require.NoError(t, err)
	assert.Equal(t, 80, hold.Quota)
	require.NoError(t, SpeedBillingRelease(t.Context(), hold))
	require.NoError(t, SpeedBillingRelease(t.Context(), hold))
	request.RequestID, request.Quota = "hold-b", 100
	hold, err = SpeedBillingReserve(t.Context(), request)
	require.NoError(t, err)
	// Expiry is a Redis state transition; no time-based test sleep is needed.
	require.NoError(t, common.RDB.ZAdd(t.Context(), speedBillingHoldKeys(f.user.Id)[1], redis.Z{Score: float64(time.Now().Add(-time.Second).UnixMilli()), Member: hold.RequestID}).Err())
	request.RequestID = "hold-c"
	_, err = SpeedBillingReserve(t.Context(), request)
	require.NoError(t, err)
	request.RequestID, request.Balance = "zero", 0
	_, err = SpeedBillingReserve(t.Context(), request)
	require.ErrorIs(t, err, ErrSpeedBillingInsufficientBalance)
	// Redis cancellation degrades only the hold; the positive-balance gate remains.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	request.RequestID, request.Balance = "redis-unavailable", 100
	failedOpen, err := SpeedBillingReserve(ctx, request)
	require.NoError(t, err)
	assert.False(t, failedOpen.Reserved)
}

func TestSpeedBillingRedisOutputEstimateAdmissionCapacity(t *testing.T) {
	// Hold a fixed output-only budget with one quota unit per estimated output
	// token. This checks the admission effect of the changed default without
	// conflating it with actual provider usage, final charges or throughput.
	budget := common.DefaultSpeedBillingConfig().OutputEstimateTokens
	require.Equal(t, 131072, budget)
	f := newSpeedBillingPostgresFixture(t, budget, 0, 0)
	require.NoError(t, DB.Model(&f.key).Update("remain_quota", budget).Error)
	speedBillingNativeRedisFixture(t, f)
	for _, test := range []struct {
		name     string
		estimate int
		capacity int
	}{
		{"historical_4096", 4096, 32},
		{"default_131072", budget, 1},
		{"explicit_32768", 32768, 4},
	} {
		t.Run(test.name, func(t *testing.T) {
			holds := make([]SpeedBillingHold, 0, test.capacity)
			t.Cleanup(func() {
				for _, hold := range holds {
					require.NoError(t, SpeedBillingRelease(context.Background(), hold))
				}
			})
			request := SpeedBillingReserveRequest{UserID: f.user.Id, TokenID: f.key.Id,
				Quota: test.estimate, Balance: budget, TokenBalance: budget}
			for index := range test.capacity {
				request.RequestID = fmt.Sprintf("%s-%d", test.name, index)
				hold, err := SpeedBillingReserve(t.Context(), request)
				require.NoError(t, err)
				require.True(t, hold.Reserved)
				holds = append(holds, hold)
			}
			request.RequestID = test.name + "-over-budget"
			_, err := SpeedBillingReserve(t.Context(), request)
			require.ErrorIs(t, err, ErrSpeedBillingInsufficientBalance)
			held, err := common.RDB.HGet(t.Context(), speedBillingHoldKeys(f.user.Id)[2], "wallet").Int()
			require.NoError(t, err)
			require.Equal(t, budget, held, "a rejected request must not add another hold")
			var wallet User
			require.NoError(t, DB.First(&wallet, f.user.Id).Error)
			require.Equal(t, budget, wallet.Quota, "Redis admission holds are not PostgreSQL wallet debits")
			require.Zero(t, wallet.UsedQuota)
		})
	}
}

func TestSpeedBillingRedisPendingRecoveryAndDrain(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	cfg := common.SpeedBillingConfigSnapshot()
	require.NoError(t, common.RDB.XGroupCreateMkStream(t.Context(), cfg.Stream, cfg.Group, "0").Err())
	event := f.event("pending", 30)
	payload, err := common.Marshal(event)
	require.NoError(t, err)
	id, err := common.RDB.XAdd(t.Context(), &redis.XAddArgs{Stream: cfg.Stream, Values: map[string]any{"event": string(payload)}}).Result()
	require.NoError(t, err)
	_, err = common.RDB.XReadGroup(t.Context(), &redis.XReadGroupArgs{Group: cfg.Group, Consumer: cfg.Consumer, Streams: []string{cfg.Stream, ">"}, Count: 1, Block: -1}).Result()
	require.NoError(t, err)
	stop, err := StartSpeedBilling(context.Background(), true)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, stop(ctx))
	})
	require.Eventually(t, func() bool {
		var n int64
		return DB.Model(&SpeedBillingReceipt{}).Where("event_id = ?", event.EventID).Count(&n).Error == nil && n == 1
	}, 5*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool { return common.RDB.XLen(t.Context(), cfg.Stream).Val() == 0 }, time.Second, 10*time.Millisecond)
	assert.Empty(t, common.RDB.XRangeN(t.Context(), cfg.Stream, id, id, 1).Val())
	second := f.event("queued", 25)
	require.NoError(t, EnqueueSpeedBilling(t.Context(), second))
	// Stop only drains admitted in-process work; Redis keeps unread work for
	// the next consumer. A restart using the same identity completes it.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	require.NoError(t, stop(ctx))
	cancel()
	cfg.Enabled = false
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	stop, err = StartSpeedBilling(context.Background(), true)
	require.NoError(t, err)
	assert.True(t, SpeedBillingStatus().ConsumerRunning, "strict new-request mode must still drain old speed events")
	require.Eventually(t, func() bool {
		var n int64
		return DB.Model(&SpeedBillingReceipt{}).Where("event_id = ?", second.EventID).Count(&n).Error == nil && n == 1
	}, 5*time.Second, 10*time.Millisecond)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, 45, user.Quota)
	assert.Equal(t, 2, user.RequestCount)
}

func TestSpeedBillingRetriesRecoveredQueueAfterDatabaseTimeout(t *testing.T) {
	for _, tc := range []struct {
		name             string
		alreadyPublished bool
		staysDown        bool
	}{
		{name: "queue recovers"},
		{name: "original acknowledgement was lost", alreadyPublished: true},
		{name: "queue remains unavailable", staysDown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
			speedBillingNativeRedisFixture(t, f)
			cfg := common.SpeedBillingConfigSnapshot()
			cfg.DBTimeout = 50 * time.Millisecond
			require.NoError(t, common.SetSpeedBillingConfig(cfg))
			stop, err := StartSpeedBilling(t.Context(), false)
			require.NoError(t, err)
			defer func() { require.NoError(t, stop(context.Background())) }()
			event := f.event("recovered-queue", 30)
			if tc.alreadyPublished {
				// Redis may store a delivery even when the producer gets no acknowledgement.
				payload, err := common.Marshal(event)
				require.NoError(t, err)
				require.NoError(t, common.RDB.XAdd(t.Context(), &redis.XAddArgs{Stream: cfg.Stream, Values: map[string]any{"event": string(payload)}}).Err())
			}
			var writes atomic.Int32
			common.RDB.AddHook(tokenFenceCommandHook{before: func(_ context.Context, cmd redis.Cmder) error {
				if cmd.Name() == "evalsha" && cmd.Args()[1] == appendSpeedBillingRecord.Hash() && (writes.Add(1) == 1 || tc.staysDown) {
					return context.DeadlineExceeded
				}
				return nil
			}})
			// Reserve the only available connection until direct settlement has returned.
			pool, err := DB.DB()
			require.NoError(t, err)
			oldMax := pool.Stats().MaxOpenConnections
			pool.SetMaxOpenConns(1)
			defer pool.SetMaxOpenConns(oldMax)
			conn, err := pool.Conn(t.Context())
			require.NoError(t, err)
			lostBefore := speedBillingCounters.lost.Load()
			err = EnqueueSpeedBilling(t.Context(), event)
			require.NoError(t, conn.Close())
			require.EqualValues(t, 2, writes.Load())
			if tc.staysDown {
				require.ErrorIs(t, err, context.DeadlineExceeded)
				require.Equal(t, lostBefore+1, speedBillingCounters.lost.Load())
				require.EqualValues(t, 0, common.RDB.XLen(t.Context(), cfg.Stream).Val())
				return
			}
			require.NoError(t, err)
			require.Equal(t, lostBefore, speedBillingCounters.lost.Load())
			entries, err := common.RDB.XRange(t.Context(), cfg.Stream, "-", "+").Result()
			require.NoError(t, err)
			want := 1
			if tc.alreadyPublished {
				want = 2
			}
			require.Len(t, entries, want)
			for _, entry := range entries {
				var delivered SpeedBillingEvent
				require.NoError(t, common.UnmarshalJsonStr(entry.Values["event"].(string), &delivered))
				require.Equal(t, event.EventID, delivered.EventID)
				_, err = SettleSpeedBillingBatch(t.Context(), []SpeedBillingEvent{delivered})
				require.NoError(t, err)
			}
			var receipts int64
			require.NoError(t, DB.Model(&SpeedBillingReceipt{}).Where("event_id = ?", event.EventID).Count(&receipts).Error)
			require.EqualValues(t, 1, receipts)
			var user User
			require.NoError(t, DB.First(&user, f.user.Id).Error)
			require.Equal(t, 70, user.Quota)
			var token Token
			require.NoError(t, DB.First(&token, f.key.Id).Error)
			require.Equal(t, 9970, token.RemainQuota)
		})
	}
}
