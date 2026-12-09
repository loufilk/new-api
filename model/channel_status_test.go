package model

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestBatchSetChannelTagDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(filepath.Join(t.TempDir(), "channel-tags.db"))
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "channel_tag_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(2)
			previousDB, previousType := DB, common.MainDatabaseType()
			DB = db
			common.SetMainDatabaseType(common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				DB = previousDB
				common.SetMainDatabaseType(previousType)
				initCol()
				assert.NoError(t, db.Migrator().DropTable(&Ability{}, &Channel{}, &SystemTask{}, &SystemSyncTopic{}, &Option{}))
				assert.NoError(t, sqlDB.Close())
			})
			require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}, &SystemTask{}, &SystemSyncTopic{}, &Option{}))
			var version string
			versionQuery := "SELECT version()"
			if dialect == "sqlite" {
				versionQuery = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database version: %s", version)

			oldTag, newTag := "old-tag", "new-tag"
			priority, weight := int64(7), uint(23)
			channels := []Channel{
				{Name: "enabled", Status: common.ChannelStatusEnabled},
				{Name: "disabled", Status: common.ChannelStatusAutoDisabled},
				{Name: "unselected", Status: common.ChannelStatusEnabled},
			}
			for i := range channels {
				channel := &channels[i]
				channel.Models, channel.Group = "model-a,model-b", "default,second"
				channel.Tag, channel.Priority, channel.Weight = &oldTag, &priority, &weight
				require.NoError(t, db.Create(channel).Error)
				require.NoError(t, channel.AddAbilities(db))
			}
			ids := []int{channels[0].Id, channels[1].Id}
			for _, tc := range []struct {
				name string
				tag  *string
			}{
				{name: "set", tag: &newTag},
				{name: "clear", tag: nil},
			} {
				t.Run(tc.name, func(t *testing.T) {
					require.NoError(t, BatchSetChannelTag(ids, tc.tag))
					for i, channel := range channels {
						wantTag := tc.tag
						if i == 2 {
							wantTag = &oldTag
						}
						var stored Channel
						require.NoError(t, db.First(&stored, channel.Id).Error)
						assert.Equal(t, wantTag, stored.Tag, channel.Name)
						assert.Equal(t, channel.Status, stored.Status, channel.Name)
						var abilities []Ability
						require.NoError(t, db.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
						require.Len(t, abilities, 4)
						for _, ability := range abilities {
							assert.Equal(t, wantTag, ability.Tag, channel.Name)
							assert.Equal(t, channel.Status == common.ChannelStatusEnabled, ability.Enabled, channel.Name)
							assert.Equal(t, channel.Priority, ability.Priority, channel.Name)
							assert.Equal(t, weight, ability.Weight, channel.Name)
						}
					}
				})
			}
		})
	}
}

// channelsRevision is the id of the newest channels sync task, 0 without one.
func channelsRevision(t *testing.T) int64 {
	t.Helper()
	revisions, err := GetLatestSyncRevisions()
	require.NoError(t, err)
	return revisions[SyncTopicChannels]
}

func setupChannelStatusTest(t *testing.T) {
	t.Helper()
	truncateTables(t)
	require.NoError(t, DB.Exec("DELETE FROM abilities").Error)
	require.NoError(t, DB.Exec("DELETE FROM channels").Error)

	memoryCacheEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() {
		common.MemoryCacheEnabled = memoryCacheEnabled
	})
}

func TestUpdateChannelStatusPersistsMultiKeyState(t *testing.T) {
	setupChannelStatusTest(t)

	channel := Channel{
		Name:   "multi-key-status",
		Key:    "key-a\nkey-b",
		Status: common.ChannelStatusEnabled,
		ChannelInfo: ChannelInfo{
			IsMultiKey:           true,
			MultiKeySize:         2,
			MultiKeyMode:         constant.MultiKeyModePolling,
			MultiKeyPollingIndex: 1,
		},
	}
	require.NoError(t, DB.Create(&channel).Error)

	changed := UpdateChannelStatus(channel.Id, "key-a", common.ChannelStatusAutoDisabled, "provider rejected key")
	require.True(t, changed)

	var stored Channel
	require.NoError(t, DB.First(&stored, channel.Id).Error)
	assert.Equal(t, common.ChannelStatusEnabled, stored.Status)
	assert.Equal(t, common.ChannelStatusAutoDisabled, stored.ChannelInfo.MultiKeyStatusList[0])
	assert.Equal(t, "provider rejected key", stored.ChannelInfo.MultiKeyDisabledReason[0])
	assert.NotZero(t, stored.ChannelInfo.MultiKeyDisabledTime[0])
	assert.Equal(t, 1, stored.ChannelInfo.MultiKeyPollingIndex)
}

// writeAfterNextChannelRead stands for another node: right after the next
// read of the channel, before the writer under test writes, it stores the
// columns write returns for the channel it reads.
func writeAfterNextChannelRead(t *testing.T, channelID int, write func(stored *Channel) map[string]any) {
	t.Helper()
	var done atomic.Bool
	require.NoError(t, DB.Callback().Query().After("gorm:query").Register("test:other_node_write", func(tx *gorm.DB) {
		if !strings.HasSuffix(tx.Statement.Table, "channels") || !done.CompareAndSwap(false, true) {
			return
		}
		var stored Channel
		require.NoError(t, DB.First(&stored, "id = ?", channelID).Error)
		require.NoError(t, DB.Model(&Channel{}).Where("id = ?", channelID).Updates(write(&stored)).Error)
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove("test:other_node_write") })
}

// A writer of other_info writes back only while no other writer, on any node,
// changed it since the read; otherwise it reads again, so both changes are
// kept. It writes its own columns only, so a stale read never puts back the
// key, counters, models or channel_info another writer stored.
func TestChannelOtherInfoWritesKeepConcurrentChanges(t *testing.T) {
	useScheduledChannelDatabase(t)
	common.MemoryCacheEnabled = false

	t.Run("a status change and a balance query of another node", func(t *testing.T) {
		channel := Channel{Name: "status-race", Key: "original-key", Status: common.ChannelStatusEnabled, Models: "original-model", Group: "default", UsedQuota: 100}
		require.NoError(t, channel.Insert())
		concurrentInfo := ChannelInfo{MultiKeyMode: constant.MultiKeyModePolling, MultiKeyPollingIndex: 1}
		// Start the balance writer after the status transaction reads the row.
		// On native databases its first optimistic read sees the old metadata;
		// its conditional write must wait for commit and then retry.
		var fired atomic.Bool
		finished := make(chan error, 1)
		hook := DB.Callback().Query()
		require.NoError(t, hook.After("gorm:query").Register("test:status-with-balance", func(tx *gorm.DB) {
			if !strings.HasSuffix(tx.Statement.Table, "channels") || !fired.CompareAndSwap(false, true) {
				return
			}
			read := make(chan struct{})
			go func() {
				var once sync.Once
				_, err := UpdateChannelOtherInfo(channel.Id, func(stored *Channel) (map[string]any, error) {
					once.Do(func() { close(read) })

					info := stored.GetOtherInfo()
					info[channelBalanceDetailKey] = map[string]any{"amount": 7, "currency": "USD"}
					stored.SetOtherInfo(info)
					return map[string]any{
						"key":          "rotated-key",
						"used_quota":   gorm.Expr("used_quota + ?", 250),
						"models":       "concurrent-model",
						"channel_info": concurrentInfo,
					}, nil
				})
				finished <- err
			}()
			if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
				select {
				case <-read:
				case <-time.After(5 * time.Second):
					tx.AddError(errors.New("balance reader did not reach the row"))
				}
			}
		}))
		t.Cleanup(func() { _ = hook.Remove("test:status-with-balance") })
		require.True(t, UpdateChannelStatus(channel.Id, "", common.ChannelStatusManuallyDisabled, "manual operation"))
		require.True(t, fired.Load())
		select {
		case err := <-finished:
			require.NoError(t, err)
		case <-time.After(10 * time.Second):
			t.Fatal("balance writer did not finish")
		}

		var stored Channel
		require.NoError(t, DB.First(&stored, channel.Id).Error)
		assert.Equal(t, common.ChannelStatusManuallyDisabled, stored.Status)
		assert.Equal(t, "manual operation", stored.GetOtherInfo()["status_reason"])
		detail := stored.GetBalanceDetail()
		require.NotNil(t, detail, stored.OtherInfo)
		require.NotNil(t, detail.Amount)
		assert.Equal(t, 7.0, *detail.Amount)
		assert.Equal(t, "rotated-key", stored.Key)
		assert.Equal(t, int64(350), stored.UsedQuota)
		assert.Equal(t, "concurrent-model", stored.Models)
		assert.Equal(t, concurrentInfo, stored.ChannelInfo)
	})

	t.Run("a balance query and a status change of another node", func(t *testing.T) {
		channel := Channel{Name: "balance-race", Key: "key", Status: common.ChannelStatusEnabled, Models: "balance-model", Group: "default"}
		require.NoError(t, channel.Insert())
		// A channel stored before other_info was written has it NULL.
		require.NoError(t, DB.Model(&Channel{}).Where("id = ?", channel.Id).Update("other_info", gorm.Expr("NULL")).Error)
		writeAfterNextChannelRead(t, channel.Id, func(stored *Channel) map[string]any {
			info := stored.GetOtherInfo()
			info["status_reason"] = "other node"
			stored.SetOtherInfo(info)
			return map[string]any{"other_info": stored.OtherInfo, "status": common.ChannelStatusManuallyDisabled}
		})
		amount := 3.5
		detail, err := UpdateChannelBalanceDetail(channel.Id, func(*ChannelBalanceDetail) (*ChannelBalanceDetail, *float64) {
			return &ChannelBalanceDetail{BalanceResult: jsplugin.BalanceResult{Amount: &amount, Currency: "USD"}}, &amount
		})
		require.NoError(t, err)
		require.NotNil(t, detail)

		var stored Channel
		require.NoError(t, DB.First(&stored, channel.Id).Error)
		assert.Equal(t, common.ChannelStatusManuallyDisabled, stored.Status)
		assert.Equal(t, "other node", stored.GetOtherInfo()["status_reason"])
		assert.Equal(t, 3.5, stored.Balance)
		assert.NotZero(t, stored.BalanceUpdatedTime)
		require.NotNil(t, stored.GetBalanceDetail())
		assert.Equal(t, 3.5, *stored.GetBalanceDetail().Amount)

		// Storing the same failure twice writes the same values again, which
		// MySQL reports as no changed row.
		for range 2 {
			_, err = UpdateChannelBalanceDetail(channel.Id, func(stored *ChannelBalanceDetail) (*ChannelBalanceDetail, *float64) {
				stored.Error = "upstream failed"
				return stored, nil
			})
			require.NoError(t, err)
		}
		require.NoError(t, DB.First(&stored, channel.Id).Error)
		assert.Equal(t, "upstream failed", stored.GetBalanceDetail().Error)
		assert.Equal(t, "other node", stored.GetOtherInfo()["status_reason"])
	})
}

func TestAutoDisableKeepsManualDisable(t *testing.T) {
	for _, cacheEnabled := range []bool{false, true} {
		for _, tc := range []struct {
			name          string
			multiKey      bool
			initialStatus int
			wantChanged   bool
			wantStatus    int
		}{
			{name: "single key manual disable is kept", initialStatus: common.ChannelStatusManuallyDisabled, wantStatus: common.ChannelStatusManuallyDisabled},
			{name: "multi key manual disable is kept", multiKey: true, initialStatus: common.ChannelStatusManuallyDisabled, wantStatus: common.ChannelStatusManuallyDisabled},
			{name: "single key enabled is auto disabled", initialStatus: common.ChannelStatusEnabled, wantChanged: true, wantStatus: common.ChannelStatusAutoDisabled},
			{name: "multi key enabled is auto disabled", multiKey: true, initialStatus: common.ChannelStatusEnabled, wantChanged: true, wantStatus: common.ChannelStatusAutoDisabled},
		} {
			t.Run(fmt.Sprintf("cache=%t/%s", cacheEnabled, tc.name), func(t *testing.T) {
				setupChannelStatusTest(t)
				common.MemoryCacheEnabled = cacheEnabled

				channel := Channel{Name: t.Name(), Key: "key-a", Status: tc.initialStatus, Models: "test-model", Group: "default"}
				usingKey := "key-a"
				if tc.multiKey {
					// key-b already failed, so a failure on key-a disables every key.
					channel.Key = "key-a\nkey-b"
					channel.ChannelInfo = ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyStatusList: map[int]int{1: common.ChannelStatusAutoDisabled}}
				}
				channel.SetOtherInfo(map[string]any{"status_reason": "manual operation", "status_time": int64(1234)})
				require.NoError(t, channel.Insert())
				InitChannelCache()

				changed := UpdateChannelStatus(channel.Id, usingKey, common.ChannelStatusAutoDisabled, "provider rejected key")
				assert.Equal(t, tc.wantChanged, changed)

				stored, err := GetChannelById(channel.Id, true)
				require.NoError(t, err)
				assert.Equal(t, tc.wantStatus, stored.Status)
				if !tc.wantChanged {
					assert.Equal(t, "manual operation", stored.GetOtherInfo()["status_reason"])
					assert.Equal(t, float64(1234), stored.GetOtherInfo()["status_time"])
					assert.Equal(t, channel.ChannelInfo.MultiKeyStatusList, stored.ChannelInfo.MultiKeyStatusList)
				}
				var abilities []Ability
				require.NoError(t, DB.Where("channel_id = ?", channel.Id).Find(&abilities).Error)
				require.NotEmpty(t, abilities)
				for _, ability := range abilities {
					assert.False(t, ability.Enabled)
				}
				if cacheEnabled {
					cached, err := CacheGetChannel(channel.Id)
					require.NoError(t, err)
					assert.Equal(t, tc.wantStatus, cached.Status)
					assert.Equal(t, stored.ChannelInfo.MultiKeyStatusList, cached.ChannelInfo.MultiKeyStatusList)
				}
			})
		}
	}
}

// A status set by hand reaches every node at once through the channels topic.
// An automatic change, made for the key a request or a channel test used, is
// left to the periodic channel sync and bumps nothing.
func TestUpdateChannelStatusBumpsChannelsOnlyForChangesByHand(t *testing.T) {
	for _, cacheEnabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("cache=%t", cacheEnabled), func(t *testing.T) {
			setupChannelStatusTest(t)
			common.MemoryCacheEnabled = cacheEnabled
			revision := func() int64 { return channelsRevision(t) }
			single := Channel{Name: "status-single", Key: "key-a", Status: common.ChannelStatusEnabled, Models: "status-model", Group: "default"}
			multi := Channel{Name: "status-multi", Key: "key-a\nkey-b", Status: common.ChannelStatusEnabled, Models: "status-model", Group: "default",
				ChannelInfo: ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling}}
			require.NoError(t, single.Insert())
			require.NoError(t, multi.Insert())
			InitChannelCache()

			for _, step := range []struct {
				name     string
				id       int
				usingKey string
				status   int
				bump     bool
			}{
				{name: "a request disables a key", id: multi.Id, usingKey: "key-a", status: common.ChannelStatusAutoDisabled},
				{name: "a request disables a single-key channel", id: single.Id, usingKey: "key-a", status: common.ChannelStatusAutoDisabled},
				{name: "a test re-enables the channel", id: single.Id, usingKey: "key-a", status: common.ChannelStatusEnabled},
				{name: "an admin disables a channel", id: single.Id, status: common.ChannelStatusManuallyDisabled, bump: true},
				{name: "an admin disables it again", id: single.Id, status: common.ChannelStatusManuallyDisabled},
				{name: "an admin enables a channel", id: single.Id, status: common.ChannelStatusEnabled, bump: true},
				{name: "an admin disables a multi-key channel", id: multi.Id, status: common.ChannelStatusManuallyDisabled, bump: true},
			} {
				before := revision()
				changed := UpdateChannelStatus(step.id, step.usingKey, step.status, step.name)
				assert.Equal(t, step.bump || step.usingKey != "", changed, step.name)
				assert.Equal(t, step.bump, before != revision(), step.name)
			}
		})
	}
}

// The master runs a plugin's scheduled hook when a key is disabled
// automatically, so a follower's automatic disable of such a key bumps the
// channels topic; the master's own, or one for a plugin without the hook,
// does not.
func TestAutoDisableOfAScheduledPluginKeyBumpsChannelsOnFollowers(t *testing.T) {
	setupChannelStatusTest(t)
	master := common.IsMasterNode
	t.Cleanup(func() { common.IsMasterNode = master })
	for key, hooks := range map[string]string{
		"status-scheduled": `export function scheduled() { return {next: 3600}; }`,
		"status-plain":     "",
	} {
		_, err := jsplugin.DefaultRegistry.Register(`export const meta = {apiVersion: 1, key: "`+key+`", name: "Status", version: "1.0.0", author: {name: "Test"}, relay: [{incoming_path: "/v1/chat/completions", upstream_path: "/chat"}]};`+hooks, jsplugin.Options{})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, jsplugin.DefaultRegistry.Unregister(key)) })
	}
	revision := func() int64 { return channelsRevision(t) }

	for _, tc := range []struct {
		plugin string
		master bool
		bump   bool
	}{
		{plugin: "status-scheduled", bump: true},
		{plugin: "status-scheduled", master: true},
		{plugin: "status-plain"},
	} {
		t.Run(fmt.Sprintf("%s/master=%t", tc.plugin, tc.master), func(t *testing.T) {
			common.IsMasterNode = tc.master
			channel := Channel{Type: constant.ChannelTypeTaskPlugin, Name: t.Name(), Key: "key-a", Status: common.ChannelStatusEnabled, Models: "status-model", Group: "default"}
			channel.SetSetting(dto.ChannelSettings{TaskPluginKey: tc.plugin})
			require.NoError(t, channel.Insert())

			before := revision()
			require.True(t, UpdateChannelStatus(channel.Id, "key-a", common.ChannelStatusAutoDisabled, "quota"))
			assert.Equal(t, tc.bump, before != revision())
		})
	}
}

func TestTaggedChannelStatusRollbackPostgres(t *testing.T) {
	if os.Getenv("TEST_TASK_DB_DIALECT") != "postgres" {
		t.Skip("requires isolated PostgreSQL")
	}
	useScheduledChannelDatabase(t)
	common.MemoryCacheEnabled = false
	tag := "test-ops-tag"
	ch := Channel{Tag: &tag, Group: "default", Models: "sample", Key: "one\ntwo", Status: common.ChannelStatusAutoDisabled,
		ChannelInfo: ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyStatusList: map[int]int{0: common.ChannelStatusAutoDisabled, 1: common.ChannelStatusManuallyDisabled}, MultiKeyPollingIndex: 1},
		OtherInfo:   `{"status_reason":"All keys are disabled","vendor_counter":9007199254740993}`}
	require.NoError(t, ch.Insert())
	ordinary := Channel{Tag: &tag, Group: "default", Models: "sample", Status: common.ChannelStatusEnabled}
	require.NoError(t, ordinary.Insert())
	otherTag := "other-tag"
	outside := Channel{Tag: &otherTag, Group: "default", Models: "sample", Status: common.ChannelStatusEnabled}
	require.NoError(t, outside.Insert())
	// An older ability row can disagree with the current channel tag.
	require.NoError(t, DB.Model(&Ability{}).Where("channel_id = ?", ordinary.Id).Update("tag", otherTag).Error)
	require.NoError(t, DB.Model(&Ability{}).Where("channel_id = ?", outside.Id).Update("tag", tag).Error)
	originalRevision := channelsRevision(t)
	failure := errors.New("injected ability write failure")
	cb := DB.Callback().Update()
	require.NoError(t, cb.Before("gorm:update").Register("test:tag-status-failure", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Model.(*Ability); ok {
			tx.AddError(failure)
		}
	}))
	err := DisableChannelByTag(tag)
	require.NoError(t, cb.Remove("test:tag-status-failure"))
	require.ErrorIs(t, err, failure)
	stored, err := GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, ch.Status, stored.Status)
	assert.JSONEq(t, ch.OtherInfo, stored.OtherInfo)
	storedOther, err := GetChannelById(ordinary.Id, true)
	require.NoError(t, err)
	assert.Equal(t, ordinary.Status, storedOther.Status)
	assert.Equal(t, originalRevision, channelsRevision(t))
	ids, err := SetTaggedChannelsEnabled(tag, false)
	require.NoError(t, err)
	assert.Equal(t, []int{ch.Id, ordinary.Id}, ids)
	var live []int
	require.NoError(t, DB.Model(&Ability{}).Where("channel_id IN ? AND enabled", []int{ch.Id, ordinary.Id, outside.Id}).Order("channel_id").Pluck("channel_id", &live).Error)
	assert.Equal(t, []int{outside.Id}, live)
	stored, err = GetChannelById(ch.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, stored.Status)
	assert.Equal(t, "manual tag operation", stored.GetOtherInfo()["status_reason"])
	assert.Contains(t, stored.OtherInfo, "9007199254740993")
	assert.Equal(t, ch.ChannelInfo, stored.ChannelInfo)
	require.NoError(t, EnableChannelByTag(tag))
	var abilities []Ability
	require.NoError(t, DB.Where("channel_id IN ?", []int{ch.Id, ordinary.Id}).Find(&abilities).Error)
	require.Len(t, abilities, 2)
	for _, a := range abilities {
		assert.True(t, a.Enabled)
	}
}

func TestChannelStatusReasonPreservesOtherFields(t *testing.T) {
	ch := &Channel{OtherInfo: `{"amount":9007199254740993,"array":[9223372036854775807],"status_reason":"old"}`}
	ch.SetStatusReason("manual")
	assert.Contains(t, ch.OtherInfo, "9007199254740993")
	assert.Contains(t, ch.OtherInfo, "9223372036854775807")
	assert.Equal(t, "manual", ch.GetOtherInfo()["status_reason"])
	ch.OtherInfo = "null"
	ch.SetStatusReason("updated")
	assert.Equal(t, "updated", ch.GetOtherInfo()["status_reason"])
}

func TestRequestStatusPublishesOnlyCommittedRoutes(t *testing.T) {
	useScheduledChannelDatabase(t)
	ch := Channel{Name: "request-status", Key: "k0\nk1", Group: "group", Models: "model,unpublished", Status: common.ChannelStatusEnabled,
		ChannelInfo: ChannelInfo{IsMultiKey: true, MultiKeySize: 2}}
	require.NoError(t, ch.Insert())
	require.NoError(t, DB.Where("channel_id = ? AND model = ?", ch.Id, "unpublished").Delete(&Ability{}).Error)
	require.NoError(t, RefreshChannelCache(t.Context()))
	old, err := CacheGetChannel(ch.Id)
	require.NoError(t, err)
	disabled := common.ChannelStatusAutoDisabled
	require.True(t, UpdateChannelStatus(ch.Id, "k0", disabled, "provider unavailable"))
	current, err := CacheGetChannel(ch.Id)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, old.ChannelInfo.KeyStatus(0), "an in-flight request retains its published key state")
	require.Equal(t, disabled, current.ChannelInfo.KeyStatus(0))
	revision := channelsRevision(t)
	callback := DB.Callback().Update()
	injected := errors.New("synthetic capability write failure")
	require.NoError(t, callback.Before("gorm:update").Register("test:failed-capability", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Model.(*Ability); ok {
			tx.AddError(injected)
		}
	}))
	changed := UpdateChannelStatus(ch.Id, "k1", disabled, "other provider failure")
	require.NoError(t, callback.Remove("test:failed-capability"))
	assert.False(t, changed)
	assert.Equal(t, revision, channelsRevision(t))
	check := func(want int, index int) {
		t.Helper()
		cached, err := CacheGetChannel(ch.Id)
		require.NoError(t, err)
		stored, err := GetChannelById(ch.Id, true)
		require.NoError(t, err)
		for _, row := range []*Channel{cached, stored} {
			assert.Equal(t, want, row.Status)
			assert.Equal(t, want, row.ChannelInfo.KeyStatus(index))
		}
		var ability Ability
		require.NoError(t, DB.Where("channel_id = ?", ch.Id).First(&ability).Error)
		assert.Equal(t, want == common.ChannelStatusEnabled, ability.Enabled)
		picked, err := GetRandomSatisfiedChannel("group", "model", 0, nil)
		require.NoError(t, err)
		assert.Equal(t, want == common.ChannelStatusEnabled, picked != nil)
	}
	check(common.ChannelStatusEnabled, 1)
	require.True(t, UpdateChannelStatus(ch.Id, "k1", disabled, "retry"))
	check(disabled, 1)
	require.True(t, UpdateChannelStatus(ch.Id, "k0", common.ChannelStatusEnabled, ""))
	check(common.ChannelStatusEnabled, 0)
	picked, err := GetRandomSatisfiedChannel("group", "unpublished", 0, nil)
	require.NoError(t, err)
	assert.Nil(t, picked)
	require.True(t, UpdateChannelStatus(ch.Id, "k1", common.ChannelStatusEnabled, ""))
	check(common.ChannelStatusEnabled, 1)
}

func TestRequestStatusIgnoresLateKeyResult(t *testing.T) {
	useScheduledChannelDatabase(t)
	single := Channel{Key: "new", Group: "g", Models: "model", Status: common.ChannelStatusEnabled}
	require.NoError(t, single.Insert())
	multi := Channel{Key: "one\ntwo", Group: "g", Models: "model", Status: common.ChannelStatusEnabled, ChannelInfo: ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyStatusList: map[int]int{0: common.ChannelStatusManuallyDisabled}}}
	require.NoError(t, multi.Insert())
	require.NoError(t, RefreshChannelCache(t.Context()))
	assert.False(t, UpdateChannelStatus(single.Id, "retired", common.ChannelStatusAutoDisabled, "late result"))
	assert.False(t, UpdateChannelStatus(multi.Id, "one", common.ChannelStatusAutoDisabled, "late result"))
	assert.False(t, UpdateChannelStatus(multi.Id, "one", common.ChannelStatusEnabled, "late success"))
	stored, err := GetChannelById(multi.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusManuallyDisabled, stored.ChannelInfo.KeyStatus(0))
	singleAfter, err := GetChannelById(single.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, singleAfter.Status)
}
