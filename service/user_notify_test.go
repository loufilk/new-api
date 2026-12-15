package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/bytedance/gopkg/util/gopool"

	"github.com/glebarez/sqlite"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// A low-balance reminder goes out once, on the charge that takes a wallet or
// subscription balance below the threshold. A balance already below it earns
// nothing more until a top-up lifts it back above the line. The site switch
// and the user's switch both turn reminders off; a user who never chose gets
// them.
func TestQuotaReminderFiresOncePerDrop(t *testing.T) {
	previousEnabled, previousThreshold := common.QuotaRemindEnabled, common.QuotaRemindThreshold
	t.Cleanup(func() {
		common.QuotaRemindEnabled, common.QuotaRemindThreshold = previousEnabled, previousThreshold
	})
	common.QuotaRemindThreshold = 1000
	on, off := true, false
	// changes move the balance from start: negative ones are charges, which
	// may remind; positive ones are top-ups. want holds one entry per charge.
	for _, tc := range []struct {
		name        string
		siteEnabled bool
		setting     dto.UserSetting
		start       int64
		changes     []int64
		want        []bool
	}{
		{
			name:        "never chosen: one reminder per drop, again after a top-up",
			siteEnabled: true,
			start:       1500,
			changes:     []int64{-400, -200, -300, +1500, -1200},
			want:        []bool{false, true, false, true},
		},
		{
			name:        "switched on with its own threshold",
			siteEnabled: true,
			setting:     dto.UserSetting{QuotaWarningEnabled: &on, QuotaWarningThreshold: 5000},
			start:       6000,
			changes:     []int64{-500, -600, -2000},
			want:        []bool{false, true, false},
		},
		{
			name:        "a charge that lands exactly on the threshold does not remind",
			siteEnabled: true,
			start:       1200,
			changes:     []int64{-200, -1},
			want:        []bool{false, true},
		},
		{
			name:        "user switched off",
			siteEnabled: true,
			setting:     dto.UserSetting{QuotaWarningEnabled: &off},
			start:       1500,
			changes:     []int64{-600},
			want:        []bool{false},
		},
		{
			name:    "site switched off",
			setting: dto.UserSetting{QuotaWarningEnabled: &on},
			start:   1500,
			changes: []int64{-600},
			want:    []bool{false},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			common.QuotaRemindEnabled = tc.siteEnabled
			got := make([]bool, 0, len(tc.want))
			balance := tc.start
			for _, change := range tc.changes {
				if change < 0 {
					got = append(got, quotaReminderDue(tc.setting, balance, balance+change))
				}
				balance += change
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestWalletQuotaReminderExcludesConcurrentStrictHolds(t *testing.T) {
	if os.Getenv("TEST_SERVICE_POSTGRES_DSN") == "" {
		t.Skip("requires disposable loopback PostgreSQL 18.6/18.7")
	}
	require.True(t, model.ConfigureWalletQuotaProjection(t.Context()))
	a := currentRefundSession(t, "quota-notice-a", 100)
	userID := a.relayInfo.UserId
	previousEnabled, previousThreshold := common.QuotaRemindEnabled, common.QuotaRemindThreshold
	common.QuotaRemindEnabled, common.QuotaRemindThreshold = true, 1000
	previousHook := model.OnWalletQuotaDrop
	var received []int
	model.OnWalletQuotaDrop = func(drop model.WalletQuotaDrop) {
		assert.Equal(t, userID, drop.UserID)
		received = append(received, drop.Balance)
	}
	check := func(wantBalance int, want ...int) {
		t.Helper()
		balance, err := model.GetSettledUserQuota(userID)
		require.NoError(t, err)
		assert.Equal(t, wantBalance, balance)
		assert.Equal(t, want, received)
	}
	t.Cleanup(func() {
		model.OnWalletQuotaDrop = previousHook
		common.QuotaRemindEnabled, common.QuotaRemindThreshold = previousEnabled, previousThreshold
	})
	_, err := model.CreditQuota(model.LedgerEntry{UserId: userID, Account: model.AccountPaid,
		Delta: 500, Reason: model.LedgerReasonAdminAdd, ReferenceType: "quota-reminder-test", ReferenceId: "initial-credit"})
	require.NoError(t, err)
	startRequest := func(request string, amount int) *BillingSession {
		c, info := lifecycleRequest(t, a, request)
		info.ForcePreConsume = true
		s, apiErr := NewBillingSession(c, info, amount)
		require.Nil(t, apiErr)
		require.NotNil(t, s)
		return s
	}
	b := startRequest("quota-notice-b", 600)
	require.NoError(t, a.Settle(100))
	assertUserBalances(t, userID, 0, 800, 0)
	check(1400) // B's temporary debit is not settled spending.

	owner := lifecycleOwner(t, b.relayInfo.RequestId)
	_, err = model.RequestBillingRefund(t.Context(), owner)
	require.NoError(t, err)
	applied, err := model.ApplyBillingRefund(t.Context(), owner.RequestID)
	require.NoError(t, err)
	require.True(t, applied)
	assertUserBalances(t, userID, 0, 1400, 0)
	check(1400) // Refunding an open hold does not change settled quota.

	c := startRequest("quota-notice-c", 500)
	check(1400)
	for range 2 {
		require.NoError(t, c.Settle(500))
		check(900, 900) // Only the new terminal owner earns a reminder.
	}

	d := startRequest("quota-notice-d", 400)
	_, err = model.CreditQuota(model.LedgerEntry{UserId: userID, Account: model.AccountPaid,
		Delta: 200, Reason: model.LedgerReasonAdminAdd, ReferenceType: "quota-reminder-test", ReferenceId: "rearm-credit"})
	require.NoError(t, err)
	assertUserBalances(t, userID, 0, 700, 0)
	require.NoError(t, d.Settle(400))
	check(700, 900, 700) // Credit crossed 1100 while D held 400.
}

func TestWalletQuotaReminderSpeedSettlementWithStrictHold(t *testing.T) {
	if os.Getenv("TEST_SERVICE_POSTGRES_DSN") == "" {
		t.Skip("requires disposable loopback PostgreSQL 18.6/18.7")
	}
	require.True(t, model.ConfigureWalletQuotaProjection(t.Context()))
	s := currentRefundSession(t, "quota-notice-retained-strict", 400)
	userID := s.relayInfo.UserId
	require.NoError(t, model.MigrateSpeedBilling(model.DB))
	// Exercise legacy Redis data and avoid the process-lifetime cleanup worker
	// of the in-memory notification rate limiter in this finite callback test.
	previousRedis, previousRDB := common.RedisEnabled, common.RDB
	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	common.RedisEnabled, common.RDB = true, redisClient
	previousEnabled, previousThreshold := common.QuotaRemindEnabled, common.QuotaRemindThreshold
	previousClient, previousWorker := httpClient, system_setting.WorkerUrl
	previousNotifyLimit, previousWindow := constant.NotifyLimitCount, constant.NotificationLimitDurationMinute
	fetch := system_setting.GetFetchSetting()
	previousFetch := *fetch
	common.QuotaRemindEnabled, common.QuotaRemindThreshold = true, 1000
	constant.NotifyLimitCount, constant.NotificationLimitDurationMinute = 2, 10
	fetch.EnableSSRFProtection = false
	t.Cleanup(func() {
		require.NoError(t, model.ClearWalletQuotaReminder(userID))
		common.RedisEnabled, common.RDB = previousRedis, previousRDB
		require.NoError(t, redisClient.Close())
		common.QuotaRemindEnabled, common.QuotaRemindThreshold = previousEnabled, previousThreshold
		httpClient, system_setting.WorkerUrl = previousClient, previousWorker
		constant.NotifyLimitCount, constant.NotificationLimitDurationMinute = previousNotifyLimit, previousWindow
		*fetch = previousFetch
		for _, entity := range []any{&model.SpeedBillingReceipt{}, &model.SpeedBillingUsageBucket{}} {
			require.NoError(t, model.DB.Where("user_id = ?", userID).Delete(entity).Error)
		}
		model.InvalidateSpeedBillingAccount(userID)
	})

	var mutex sync.Mutex
	var received []WebhookPayload
	var delayNext bool
	failed, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload WebhookPayload
		if err := common.DecodeJson(r.Body, &payload); err == nil {
			mutex.Lock()
			// The receiver may have accepted the notification before its ACK fails.
			received = append(received, payload)
			if delayNext {
				delayNext = false
				mutex.Unlock()
				close(failed)
				select {
				case <-release:
				case <-time.After(5 * time.Second):
					t.Error("notification blocked billing progress")
				}
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			mutex.Unlock()
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() {
		unblock()
		require.Eventually(t, func() bool { return gopool.WorkerCount() == 0 }, 5*time.Second, time.Millisecond)
	})
	httpClient, system_setting.WorkerUrl = server.Client(), ""
	setting, err := common.Marshal(dto.UserSetting{NotifyType: dto.NotifyTypeWebhook, WebhookUrl: server.URL, Language: "en"})
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", userID).Update("setting", string(setting)).Error)
	_, err = model.CreditQuota(model.LedgerEntry{UserId: userID, Account: model.AccountPaid,
		Delta: 500, Reason: model.LedgerReasonAdminAdd, ReferenceType: "quota-reminder-test", ReferenceId: "speed-initial-credit"})
	require.NoError(t, err)
	channel := model.Channel{Name: "quota-notice-speed"}
	require.NoError(t, model.DB.Create(&channel).Error)

	for _, step := range []struct {
		name, request string
		charge        int
		adjustment    bool
		wantReminders int
	}{
		{"above-threshold", "above-threshold", 200, false, 0},
		{"cross-threshold", "cross-threshold", 450, false, 1},
		{"remain-below", "remain-below", 10, false, 1},
		{"refund-crossing", "cross-threshold", -450, true, 1},
		{"cross-again", "cross-again", 400, false, 2},
	} {
		event := model.SpeedBillingEvent{EventID: "quota-notice:" + step.name, RequestID: "quota-notice-" + step.request,
			UserID: userID, TokenID: s.relayInfo.TokenId, ChannelID: channel.Id, FundingSource: "wallet",
			Quota: step.charge, Adjustment: step.adjustment, ModelName: s.relayInfo.OriginModelName,
			Group: "default", CreatedAt: common.GetTimestamp()}
		result, settleErr := model.SettleSpeedBillingBatch(t.Context(), []model.SpeedBillingEvent{event})
		require.NoError(t, settleErr)
		require.Equal(t, 1, result.Applied)
		require.Eventually(t, func() bool { return gopool.WorkerCount() == 0 }, 5*time.Second, time.Millisecond)
		mutex.Lock()
		assert.Len(t, received, step.wantReminders, step.name)
		mutex.Unlock()
	}
	// Both admissions in the first default window were real drops.
	redisServer.FastForward(10*time.Minute + time.Second)
	mutex.Lock()
	delayNext = true
	mutex.Unlock()
	credit := func() {
		t.Helper()
		_, err := model.CreditQuota(model.LedgerEntry{UserId: userID, Account: model.AccountPaid, Delta: 110, Reason: model.LedgerReasonAdminAdd, ReferenceType: "quota-reminder-test", ReferenceId: "speed-failure-credit"})
		require.NoError(t, err)
	}
	settle := func(name, request string, amount int) {
		t.Helper()
		event := model.SpeedBillingEvent{EventID: "quota-notice:" + name, RequestID: "quota-notice-" + request,
			UserID: userID, TokenID: s.relayInfo.TokenId, ChannelID: channel.Id, FundingSource: "wallet",
			Quota: amount, Adjustment: amount < 0, ModelName: s.relayInfo.OriginModelName, Group: "default", CreatedAt: common.GetTimestamp()}
		result, err := model.SettleSpeedBillingBatch(t.Context(), []model.SpeedBillingEvent{event})
		require.NoError(t, err)
		require.Equal(t, 1, result.Applied)
	}
	credit() // 890 -> 1000
	// A stale legacy latch must not block a genuine drop on upgrade.
	require.NoError(t, redisServer.Set(fmt.Sprintf("quota_reminded:%d", userID), "1"))
	settle("held-send", "held-send", 50)
	select {
	case <-failed:
	case <-time.After(3 * time.Second):
		t.Fatal("missing asynchronous notification")
	}
	settle("refund-held", "held-send", -50)
	settle("newer-drop", "newer-drop", 60)
	require.Eventually(t, func() bool { mutex.Lock(); defer mutex.Unlock(); return len(received) == 4 }, 3*time.Second, time.Millisecond)
	unblock()
	require.Eventually(t, func() bool { return gopool.WorkerCount() == 0 }, 5*time.Second, time.Millisecond)
	settle("remain-low-after-ack-error", "remain-low-after-ack-error", 10)
	require.Eventually(t, func() bool { return gopool.WorkerCount() == 0 }, 5*time.Second, time.Millisecond)
	count, err := redisServer.Get(fmt.Sprintf("notify_limit:%d:%s", userID, dto.NotifyTypeQuotaExceed))
	require.NoError(t, err)
	require.Equal(t, "2", count, "an ambiguous ACK must not claim a second limit slot")
	mutex.Lock()
	defer mutex.Unlock()
	require.Len(t, received, 4)
	for i, want := range []int{850, 890, 950, 940} {
		assert.Contains(t, received[i].Content, logger.FormatQuota(want), "each committed crossing dispatched once despite ambiguous ACK")
	}
}

// Channel notices go to every enabled administrator whose channel switch is
// on, in that administrator's saved language. Until an administrator chooses,
// root receives them and other administrators do not; other users never do.
func TestChannelNoticesFollowEachAdministratorsSwitch(t *testing.T) {
	previousDB := model.DB
	previousMainType := common.MainDatabaseType()
	previousCache, previousRedis := common.MemoryCacheEnabled, common.RedisEnabled
	previousNotifyLimit := constant.NotifyLimitCount
	previousClient, previousWorker := httpClient, system_setting.WorkerUrl
	fetch := system_setting.GetFetchSetting()
	previousFetch := *fetch
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetMainDatabaseType(previousMainType)
		common.MemoryCacheEnabled, common.RedisEnabled = previousCache, previousRedis
		constant.NotifyLimitCount = previousNotifyLimit
		httpClient, system_setting.WorkerUrl = previousClient, previousWorker
		*fetch = previousFetch
	})
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, database.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.User{}))
	model.DB = database
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.MemoryCacheEnabled, common.RedisEnabled = false, false
	constant.NotifyLimitCount = 100

	var mutex sync.Mutex
	received := map[string][]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload WebhookPayload
		if err := common.DecodeJson(r.Body, &payload); err == nil {
			mutex.Lock()
			recipient := strings.TrimPrefix(r.URL.Path, "/")
			received[recipient] = append(received[recipient], payload.Type+" "+payload.Title)
			mutex.Unlock()
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	httpClient, system_setting.WorkerUrl = server.Client(), ""
	fetch.EnableSSRFProtection = false

	on, off := true, false
	for _, user := range []struct {
		name     string
		role     int
		status   int
		receives *bool
		language string
	}{
		{"root-never-chose", common.RoleRootUser, common.UserStatusEnabled, nil, ""},
		{"root-turned-off", common.RoleRootUser, common.UserStatusEnabled, &off, ""},
		{"admin-never-chose", common.RoleAdminUser, common.UserStatusEnabled, nil, ""},
		{"admin-turned-on", common.RoleAdminUser, common.UserStatusEnabled, &on, "zhCN"},
		{"disabled-admin-turned-on", common.RoleAdminUser, common.UserStatusDisabled, &on, ""},
		{"user-with-switch-stored-on", common.RoleCommonUser, common.UserStatusEnabled, &on, ""},
	} {
		setting, err := common.Marshal(dto.UserSetting{
			NotifyType:           dto.NotifyTypeWebhook,
			WebhookUrl:           server.URL + "/" + user.name,
			ChannelNotifyEnabled: user.receives,
			Language:             user.language,
		})
		require.NoError(t, err)
		require.NoError(t, database.Create(&model.User{Username: user.name, Role: user.role, Status: user.status, Setting: string(setting), AffCode: user.name}).Error)
	}
	channel := &model.Channel{Name: "notice-review", Key: "fixture-key", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "test-model"}
	require.NoError(t, channel.Insert())

	DisableChannel(types.ChannelError{ChannelId: channel.Id, ChannelName: channel.Name, AutoBan: true}, "upstream failed")
	EnableChannel(channel.Id, "", channel.Name)
	NotifyChannelWatchers(dto.NotifyTypeChannelTest, func(lang string) (string, string) {
		return i18n.Translate(lang, i18n.MsgChannelTestCompletedSubject), i18n.Translate(lang, i18n.MsgChannelTestCompletedContent)
	})

	disabledType := formatNotifyType(channel.Id, common.ChannelStatusAutoDisabled)
	enabledType := formatNotifyType(channel.Id, common.ChannelStatusEnabled)
	assert.Equal(t, map[string][]string{
		"root-never-chose": {
			fmt.Sprintf(`%s Channel "notice-review" (#%d) has been disabled`, disabledType, channel.Id),
			fmt.Sprintf(`%s Channel "notice-review" (#%d) has been enabled`, enabledType, channel.Id),
			"channel_test Channel test completed",
		},
		"admin-turned-on": {
			fmt.Sprintf("%s 通道「notice-review」（#%d）已被禁用", disabledType, channel.Id),
			fmt.Sprintf("%s 通道「notice-review」（#%d）已被启用", enabledType, channel.Id),
			"channel_test 通道测试完成",
		},
	}, received)
}

func TestWalletQuotaReminderUnconfirmedDispatch(t *testing.T) {
	originalRedis, originalRDB := common.RedisEnabled, common.RDB
	originalCount, originalWindow := constant.NotifyLimitCount, constant.NotificationLimitDurationMinute
	originalClient, originalWorker := httpClient, system_setting.WorkerUrl
	fetch := system_setting.GetFetchSetting()
	originalFetch := *fetch
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		common.RedisEnabled, common.RDB = originalRedis, originalRDB
		constant.NotifyLimitCount, constant.NotificationLimitDurationMinute = originalCount, originalWindow
		httpClient, system_setting.WorkerUrl = originalClient, originalWorker
		*fetch = originalFetch
		require.NoError(t, client.Close())
	})
	common.RedisEnabled, common.RDB = true, client
	constant.NotifyLimitCount, constant.NotificationLimitDurationMinute = 2, 10
	fetch.EnableSSRFProtection = false
	system_setting.WorkerUrl = ""

	// Only an in-memory receiver. An accepted POST whose response is lost
	// must not be replayed or steal the next genuine drop's slot.
	const id = 12004832
	setting := dto.UserSetting{NotifyType: dto.NotifyTypeWebhook, WebhookUrl: "https://quota.example.invalid", Language: "en"}
	calls := 0
	httpClient = &http.Client{Transport: notifyErrorTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		_ = req.Body.Close()
		if calls == 1 {
			return nil, context.DeadlineExceeded
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
	})}
	for i, expected := range []int{1, 2, 2} {
		sendWalletQuotaReminder(id, "", setting, 900-i)
		require.Equal(t, expected, calls)
		count, err := server.Get(fmt.Sprintf("notify_limit:%d:%s", id, dto.NotifyTypeQuotaExceed))
		require.NoError(t, err)
		require.Equal(t, fmt.Sprint(i+1), count)
	}
}

func TestWalletQuotaReminderConcurrentNotificationWindow(t *testing.T) {
	// Isolated state avoids starting the process-lifetime cleanup worker.
	var store sync.Map
	const key = "wallet-quota-window"
	const window = 10 * time.Minute
	now := time.Unix(1800000000, 0)
	for range 2 {
		var sent atomic.Int32
		var wg sync.WaitGroup
		start := make(chan struct{})
		previous, seen := store.Load(key)
		for range 64 {
			wg.Go(func() {
				<-start
				if claimNotificationWindow(&store, key, now, window, 2) {
					sent.Add(1)
				}
			})
		}
		close(start)
		wg.Wait()
		require.EqualValues(t, 2, sent.Load())
		if seen {
			require.False(t, store.CompareAndDelete(key, previous), "stale cleanup cannot clear the new window")
		}
		require.False(t, claimNotificationWindow(&store, key, now.Add(window-time.Second), window, 2))
		now = now.Add(window)
	}
}

func TestWalletQuotaReminderRecoveryPostgres(t *testing.T) {
	if os.Getenv("TEST_SERVICE_POSTGRES_DSN") == "" {
		t.Skip("requires disposable loopback PostgreSQL 18.6/18.7")
	}
	require.True(t, model.ConfigureWalletQuotaProjection(t.Context()))
	s := currentRefundSession(t, "quota-notice-recovery", 100)
	on, threshold, hook := common.QuotaRemindEnabled, common.QuotaRemindThreshold, model.OnWalletQuotaDrop
	t.Cleanup(func() {
		common.QuotaRemindEnabled, common.QuotaRemindThreshold, model.OnWalletQuotaDrop = on, threshold, hook
	})
	common.QuotaRemindEnabled, common.QuotaRemindThreshold = true, 1000
	var mu sync.Mutex
	var received []int
	model.OnWalletQuotaDrop = func(drop model.WalletQuotaDrop) {
		mu.Lock()
		defer mu.Unlock()
		received = append(received, drop.Balance)
	}

	// Fail after the owner UPDATE (including RETURNING) but before COMMIT.
	// The original hold remains, including the exact zero-delta case.
	const fail = "quota-recovery-terminal-rollback"
	require.NoError(t, model.DB.Callback().Update().After("gorm:update").Register(fail, func(tx *gorm.DB) {
		if tx.Statement.Table == "billing_finalizations" && strings.Contains(tx.Statement.SQL.String(), "reminder_quota") {
			tx.AddError(fmt.Errorf("synthetic quota notice rollback"))
		}
	}))
	owned, err := settleObservedTextBilling(testGinContext(t), s.relayInfo, 100, true)
	require.NoError(t, model.DB.Callback().Update().Remove(fail))
	require.True(t, owned)
	require.ErrorContains(t, err, "synthetic quota notice rollback")
	require.Empty(t, received)
	owner := makeRecoveryDue(t, s.relayInfo.RequestId)
	require.Equal(t, model.BillingSettlementReview, owner.State)
	balance, err := model.GetSettledUserQuota(owner.UserID)
	require.NoError(t, err)
	require.Equal(t, 1000, balance)

	var wg sync.WaitGroup
	results := make(chan error, 4)
	for range 4 {
		wg.Go(func() { results <- recoverBillingSettlement(t.Context(), owner) })
	}
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	require.Equal(t, model.BillingSettled, lifecycleOwner(t, owner.RequestID).State)
	require.NoError(t, SettleBilling(testGinContext(t), s.relayInfo, 100), "normal replay cannot re-notify")
	require.Equal(t, []int{900}, received)
}

func TestWalletQuotaReminderLegacyStandalonePostgres(t *testing.T) {
	if os.Getenv("TEST_SERVICE_POSTGRES_DSN") == "" {
		t.Skip("requires disposable loopback PostgreSQL 18.6/18.7")
	}
	require.True(t, model.ConfigureWalletQuotaProjection(t.Context()))
	s := currentRefundSession(t, "quota-notice-legacy-hold", 100)
	on, threshold, hook := common.QuotaRemindEnabled, common.QuotaRemindThreshold, model.OnWalletQuotaDrop
	t.Cleanup(func() {
		common.QuotaRemindEnabled, common.QuotaRemindThreshold, model.OnWalletQuotaDrop = on, threshold, hook
	})
	common.QuotaRemindEnabled, common.QuotaRemindThreshold = true, 950
	var received []int
	model.OnWalletQuotaDrop = func(drop model.WalletQuotaDrop) { received = append(received, drop.Balance) }
	_, info := lifecycleRequest(t, s, "quota-notice-legacy")
	for range 2 {
		require.NoError(t, PostConsumeQuota(info, 70, 0, true))
	}
	require.Equal(t, []int{930}, received, "direct debit excludes an unrelated 100-unit hold and cannot replay")
}
