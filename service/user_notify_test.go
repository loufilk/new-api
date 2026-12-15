package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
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
	a := currentRefundSession(t, "quota-notice-a", 100)
	userID := a.relayInfo.UserId
	previousEnabled, previousThreshold := common.QuotaRemindEnabled, common.QuotaRemindThreshold
	common.QuotaRemindEnabled, common.QuotaRemindThreshold = true, 1000
	t.Cleanup(func() {
		require.NoError(t, model.ClearWalletQuotaReminder(userID))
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
	balance, due := walletQuotaReminderDue(userID, 1000)
	assert.Equal(t, 1400, balance, "B's temporary debit is not settled spending")
	assert.False(t, due)

	owner := lifecycleOwner(t, b.relayInfo.RequestId)
	_, err = model.RequestBillingRefund(t.Context(), owner)
	require.NoError(t, err)
	applied, err := model.ApplyBillingRefund(t.Context(), owner.RequestID)
	require.NoError(t, err)
	require.True(t, applied)
	assertUserBalances(t, userID, 0, 1400, 0)
	balance, due = walletQuotaReminderDue(userID, 1000)
	assert.Equal(t, 1400, balance, "refund does not change the settled balance")
	assert.False(t, due)

	c := startRequest("quota-notice-c", 500)
	balance, due = walletQuotaReminderDue(userID, 1000)
	assert.Equal(t, 1400, balance)
	assert.False(t, due, "reserving below the threshold does not send a reminder")
	require.NoError(t, c.Settle(500))
	balance, due = walletQuotaReminderDue(userID, 1000)
	assert.Equal(t, 900, balance)
	assert.True(t, due, "settlement below the threshold claims the reminder")
	_, due = walletQuotaReminderDue(userID, 1000)
	assert.False(t, due, "one reminder per drop")

	d := startRequest("quota-notice-d", 400)
	_, err = model.CreditQuota(model.LedgerEntry{UserId: userID, Account: model.AccountPaid,
		Delta: 200, Reason: model.LedgerReasonAdminAdd, ReferenceType: "quota-reminder-test", ReferenceId: "rearm-credit"})
	require.NoError(t, err)
	assertUserBalances(t, userID, 0, 700, 0)
	require.NoError(t, d.Settle(400))
	balance, due = walletQuotaReminderDue(userID, 1000)
	assert.Equal(t, 700, balance)
	assert.True(t, due, "credit rearms at settled balance 1100 while D still holds 400")
}

func TestWalletQuotaReminderSpeedSettlementWithStrictHold(t *testing.T) {
	if os.Getenv("TEST_SERVICE_POSTGRES_DSN") == "" {
		t.Skip("requires disposable loopback PostgreSQL 18.6/18.7")
	}
	s := currentRefundSession(t, "quota-notice-retained-strict", 400)
	userID := s.relayInfo.UserId
	require.NoError(t, model.MigrateSpeedBilling(model.DB))
	// Use the shared Redis latch and avoid the process-lifetime cleanup worker
	// of the in-memory notification rate limiter in this finite callback test.
	previousRedis, previousRDB := common.RedisEnabled, common.RDB
	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	common.RedisEnabled, common.RDB = true, redisClient
	previousEnabled, previousThreshold := common.QuotaRemindEnabled, common.QuotaRemindThreshold
	previousClient, previousWorker := httpClient, system_setting.WorkerUrl
	previousNotifyLimit := constant.NotifyLimitCount
	fetch := system_setting.GetFetchSetting()
	previousFetch := *fetch
	common.QuotaRemindEnabled, common.QuotaRemindThreshold = true, 1000
	constant.NotifyLimitCount = 100
	fetch.EnableSSRFProtection = false
	t.Cleanup(func() {
		require.NoError(t, model.ClearWalletQuotaReminder(userID))
		common.RedisEnabled, common.RDB = previousRedis, previousRDB
		require.NoError(t, redisClient.Close())
		common.QuotaRemindEnabled, common.QuotaRemindThreshold = previousEnabled, previousThreshold
		httpClient, system_setting.WorkerUrl = previousClient, previousWorker
		constant.NotifyLimitCount = previousNotifyLimit
		*fetch = previousFetch
		for _, entity := range []any{&model.SpeedBillingReceipt{}, &model.SpeedBillingUsageBucket{}} {
			require.NoError(t, model.DB.Where("user_id = ?", userID).Delete(entity).Error)
		}
		model.InvalidateSpeedBillingAccount(userID)
	})

	var mutex sync.Mutex
	var received []WebhookPayload
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload WebhookPayload
		if err := common.DecodeJson(r.Body, &payload); err == nil {
			mutex.Lock()
			received = append(received, payload)
			mutex.Unlock()
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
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
	mutex.Lock()
	defer mutex.Unlock()
	require.Len(t, received, 2)
	assert.Contains(t, received[0].Content, logger.FormatQuota(850), "the notice shows settled quota, excluding the retained strict hold")
	assert.Contains(t, received[1].Content, logger.FormatQuota(890), "a speed refund rearms the next settled drop")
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
