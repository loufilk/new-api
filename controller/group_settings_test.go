package controller

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/console_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupSettingsRejectMissingAndNullRatesBeforeSaving(t *testing.T) {
	if groupRenameControllerIsolatedProcess(t) {
		return
	}
	db := setupGroupRenameControllerTest(t)
	require.NoError(t, db.AutoMigrate(&model.UserGroupEntitlement{}, &model.UserGroupPricing{}))
	require.NoError(t, db.Create(&model.Option{Key: "GroupRatio", Value: `{"default":1,"first":0.8,"second":1.2,"third":0.5}`}).Error)
	require.NoError(t, db.Create(&model.Option{Key: "UserUsableGroups", Value: `{"default":"Default group","first":"first","second":"second","third":"third"}`}).Error)
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"missing", map[string]any{"name": "first", "access": "everyone"}},
		{"null", map[string]any{"name": "second", "access": "everyone", "ratio": nil}},
		{"batch", map[string]any{"rates": map[string]any{"first": 0.25, "third": nil}}},
	} {
		snap, err := model.ReadGroupSettings(t.Context())
		require.NoError(t, err)
		tc.body["revision"] = snap.Revision
		path := "/api/option/groups"
		if tc.name == "batch" {
			path += "/rates"
		}
		c, w := newGroupRenameContext(t, "PUT", path, tc.body, 1)
		if tc.name == "batch" {
			PutGroupRates(c)
		} else {
			PutGroupSettings(c)
		}
		var got model.Option
		require.NoError(t, db.Where(&model.Option{Key: "GroupRatio"}).First(&got).Error)
		assert.Equal(t, 400, w.Code, tc.name)
		assert.JSONEq(t, `{"default":1,"first":0.8,"second":1.2,"third":0.5}`, got.Value)
		after, err := model.ReadGroupSettings(t.Context())
		require.NoError(t, err)
		assert.Equal(t, snap.Revision, after.Revision)
	}
	c, w := newGroupRenameContext(t, "PUT", "/api/option/groups", map[string]any{"name": "first", "access": "everyone", "ratio": 0, "revision": 0}, 1)
	PutGroupSettings(c)
	require.Equal(t, 200, w.Code, w.Body.String())
	var got model.Option
	require.NoError(t, db.Where(&model.Option{Key: "GroupRatio"}).First(&got).Error)
	assert.JSONEq(t, `{"default":1,"first":0,"second":1.2,"third":0.5}`, got.Value)
}

func TestAssignedGroupReportsEffectiveVisibilityExceptions(t *testing.T) {
	if groupRenameControllerIsolatedProcess(t) {
		return
	}
	db := setupGroupRenameControllerTest(t)
	require.NoError(t, db.AutoMigrate(&model.UserGroupEntitlement{}, &model.UserGroupPricing{}))

	for key, value := range map[string]string{
		"GroupConfigVersion": "100",
		"GroupRatio":         `{"default":1,"special":2,"enterprise":1}`,
		"UserUsableGroups":   `{"default":"Default","special":"Special"}`,
		"group_ratio_setting.group_special_usable_group": `{"enterprise":{"+:special":"Special"},"default":{"-:special":"remove"},"legacy":{"special":"Special"}}`,
	} {
		require.NoError(t, db.Create(&model.Option{Key: key, Value: value}).Error)
	}
	c, w := newGroupRenameContext(t, "PUT", "/api/option/groups", map[string]any{"revision": 100, "name": "special", "ratio": 2, "access": "assigned"}, 1)
	PutGroupSettings(c)
	require.Equal(t, 200, w.Code, w.Body.String())
	snap, err := model.ReadGroupSettings(t.Context())
	require.NoError(t, err)
	require.Equal(t, []string{"enterprise", "legacy"}, snap.VisibilityGrants["special"])
	assert.True(t, service.IsUserSelectableGroup("enterprise", "special"))
	assert.True(t, service.IsUserSelectableGroup("legacy", "special"))
	assert.False(t, service.IsUserSelectableGroup("default", "special"))
}

func TestGroupNoticeHTTPAuditAndRevocation(t *testing.T) {
	if groupRenameControllerIsolatedProcess(t) {
		return
	}
	db := setupGroupRenameControllerTest(t)
	require.NoError(t, db.AutoMigrate(&model.UserGroupEntitlement{}, &model.UserGroupPricing{}))
	require.NoError(t, db.Create(&model.Option{Key: "GroupRatio", Value: `{"default":1,"first":0.5,"second":1.5}`}).Error)
	require.NoError(t, db.Create(&model.Option{Key: "UserUsableGroups", Value: `{"first":"First","second":"Second"}`}).Error)
	read := func() map[string]model.GroupNotice {
		c, w := newGroupRenameContext(t, "GET", "/api/option/groups", nil, 1)
		GetGroupSettings(c)
		require.Equal(t, 200, w.Code)
		var result struct {
			Data struct{ Notices map[string]model.GroupNotice }
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
		require.NotNil(t, result.Data.Notices)
		return result.Data.Notices
	}
	put := func(body map[string]any) int {
		c, w := newGroupRenameContext(t, "PUT", "/api/option/groups/notice", body, 1)
		PutGroupNotice(c)
		return w.Code
	}
	require.Empty(t, read())
	body := map[string]any{"level": "down", "group": "first", "message": "Scheduled maintenance", "suggest_group": "second"}
	require.Equal(t, 200, put(body))
	assert.Equal(t, model.GroupNotice{Level: "down", Message: "Scheduled maintenance", SuggestGroup: "second"}, read()["first"])
	assert.Equal(t, 400, put(map[string]any{"group": "first", "level": "info"}))
	assert.Equal(t, 400, put(map[string]any{"group": "first", "level": "info", "message": strings.Repeat("界", 241)}))
	assert.Equal(t, "Scheduled maintenance", read()["first"].Message)
	require.Equal(t, 200, put(map[string]any{"group": "first", "message": ""}))
	assert.Empty(t, read())
	var audits []model.AuditLog
	require.NoError(t, db.Where("action = ?", "option.group_settings.notice").Order("id").Find(&audits).Error)
	require.Len(t, audits, 2)
	payload, err := common.Marshal(audits)
	require.NoError(t, err)
	assert.Contains(t, string(payload), `"cleared":true`)
	assert.NotContains(t, string(payload), "Scheduled maintenance")
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 990001).Update("role", common.RoleCommonUser).Error)
	assert.Equal(t, 403, put(body))
	assert.Empty(t, read())
}

func TestGroupIncidentAtomicHTTPPostgres(t *testing.T) {
	if groupRenameControllerIsolatedProcess(t) {
		return
	}
	db := setupGroupRenameControllerTest(t)
	require.NoError(t, db.AutoMigrate(&model.UserGroupEntitlement{}, &model.UserGroupPricing{}, &model.SystemSyncTopic{}, &model.SystemTask{}))
	cfg := console_setting.GetConsoleSetting()
	prev := *cfg
	t.Cleanup(func() { *cfg = prev })
	const key = "console_setting.announcements"
	for k, v := range map[string]string{
		"GroupRatio":           `{"first":1,"other":0.3,"assigned":1,"private":2}`,
		"UserUsableGroups":     `{"first":"First","other":"Other","private":"Private"}`,
		"GroupCatalogMetadata": `{"private":{"exclusive":true,"label":"Private"}}`,
		key:                    `[{"content":"Keep this","type":"default","publishDate":"2025-05-01T00:00:00Z","id":21}]`,
	} {
		require.NoError(t, db.Create(&model.Option{Key: k, Value: v}).Error)
	}
	get := func() map[string]model.GroupNotice {
		c, w := newGroupRenameContext(t, "GET", "/api/option/groups", nil, 1)
		GetGroupSettings(c)
		require.Equal(t, 200, w.Code)
		var result struct {
			Data struct {
				Notices  map[string]model.GroupNotice
				Combined bool `json:"notice_announcement"`
			}
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
		require.True(t, result.Data.Combined)
		return result.Data.Notices
	}
	rows := func() []map[string]any {
		var opt model.Option
		require.NoError(t, db.Where(&model.Option{Key: key}).First(&opt).Error)
		var items []map[string]any
		require.NoError(t, common.UnmarshalJsonStr(opt.Value, &items))
		return items
	}
	put := func(name, msg, content string, rev int) int {
		c, w := newGroupRenameContext(t, "PUT", "/api/option/groups/notice", map[string]any{"group": name, "level": "down", "message": msg, "announcement": content, "revision": rev}, 1)
		PutGroupNotice(c)
		return w.Code
	}
	require.Empty(t, get())
	require.Equal(t, 409, put("first", "incident", "public note", 7))
	require.Equal(t, 400, put("assigned", "secret", "not public", 0))
	require.Equal(t, 400, put("private", "secret", "not public", 0))
	require.Equal(t, 400, put("first", "incident", " ", 0))
	expired, res := newGroupRenameContext(t, "PUT", "/api/option/groups/notice", map[string]any{
		"group": "first", "level": "down", "message": "late", "ends_at": 1, "announcement": "late incident", "revision": 0,
	}, 1)
	PutGroupNotice(expired)
	require.Equal(t, 400, res.Code)
	require.Equal(t, 400, put("first", "incident", strings.Repeat("x", 10001), 0))
	require.Empty(t, get())
	require.Len(t, rows(), 1)
	require.Equal(t, 200, put("first", "incident", "maintenance", 0))
	require.Equal(t, "incident", get()["first"].Message)
	list := rows()
	require.Len(t, list, 2)
	require.Equal(t, "Keep this", list[0]["content"])
	require.Equal(t, "first", list[1]["group"])
	require.Equal(t, "error", list[1]["type"])
	require.Equal(t, "maintenance", console_setting.GetAnnouncements()[0]["content"])
	require.NotContains(t, console_setting.GetAnnouncements()[0], "group")
	for i := len(list); i < 100; i++ {
		list = append(list, map[string]any{"id": 30 + i, "content": "ordinary", "publishDate": "2025-06-01T00:00:00Z"})
	}
	raw, err := common.Marshal(list)
	require.NoError(t, err)
	require.NoError(t, db.Model(&model.Option{}).Where(&model.Option{Key: key}).Update("value", string(raw)).Error)
	require.Equal(t, 400, put("other", "another incident", "overflow", 0))
	require.NotContains(t, get(), "other", "full announcements roll back the notice")
	require.Len(t, rows(), 100)
	require.Equal(t, 200, put("first", "update", "second update", 0))
	require.Equal(t, list[1]["id"], rows()[1]["id"])
	require.Equal(t, 200, put("first", "", "resolved", 0))
	require.Empty(t, get())
	list = rows()
	require.Len(t, list, 100)
	require.NotContains(t, list[1], "group")
	require.Equal(t, "success", list[1]["type"])
	require.Equal(t, "resolved", list[1]["content"])
	var audit []model.AuditLog
	require.NoError(t, db.Where("action = ?", "option.group_settings.notice").Find(&audit).Error)
	require.Len(t, audit, 3)
	a, err := common.Marshal(audit)
	require.NoError(t, err)
	require.NotContains(t, string(a), "second update")
	var count int64
	require.NoError(t, db.Model(&model.SystemTask{}).Where("type = ?", model.SyncTaskType(model.SyncTopicOptions)).Count(&count).Error)
	require.EqualValues(t, 3, count)
	require.NoError(t, db.Model(&model.User{}).Where("id=?", 990001).Update("role", common.RoleCommonUser).Error)
	require.Equal(t, 403, put("first", "unauthorized", "unauthorized", 0))
	require.Empty(t, get())
	require.Equal(t, list, rows())
}

func TestConcurrentGroupIncidentAnnouncementsPostgres(t *testing.T) {
	if groupRenameControllerIsolatedProcess(t) {
		return
	}
	db := setupGroupRenameControllerTest(t)
	require.NoError(t, db.AutoMigrate(&model.SystemSyncTopic{}, &model.SystemTask{}))
	cfg := console_setting.GetConsoleSetting()
	saved := *cfg
	t.Cleanup(func() { *cfg = saved })
	for k, v := range map[string]string{
		"GroupRatio":       `{"a":1,"b":1}`,
		"UserUsableGroups": `{"a":"First","b":"Second"}`,
		"Announcements":    `[{"content":"Legacy","publishDate":"2025-08-04T00:00:00Z","id":5}]`,
	} {
		require.NoError(t, db.Create(&model.Option{Key: k, Value: v}).Error)
	}
	secondAdmin := model.User{Id: 990002, Username: "incident-admin", Role: common.RoleRootUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "incident-admin"}
	require.NoError(t, db.Create(&secondAdmin).Error)
	session := model.UserSession{SID: "incident-admin-session", UserID: secondAdmin.Id, UserAuthVersion: 1, Version: 1, Status: model.UserSessionStatusActive, ExpiresAt: common.GetTimestamp() + 3600, RefreshHash: strings.Repeat("b", 64)}
	require.NoError(t, db.Create(&session).Error)
	admins := map[string]model.AuthSessionIdentity{
		"a": {UserID: 990001, SessionID: "rename-root-session", UserAuthVersion: 1, SessionVersion: 1},
		"b": {UserID: secondAdmin.Id, SessionID: session.SID, UserAuthVersion: 1, SessionVersion: 1},
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for group, identity := range admins {
		go func() {
			<-start
			results <- model.SaveGroupIncident(t.Context(), group, model.GroupNotice{Level: "degraded", Message: "Review " + group}, &model.GroupAnnouncement{Content: "Update " + group, Revision: 0}, identity)
		}()
	}
	close(start)
	first, second := <-results, <-results
	require.NoError(t, first)
	require.NoError(t, second)
	var stored model.Option
	require.NoError(t, db.Where(&model.Option{Key: "console_setting.announcements"}).First(&stored).Error)
	var list []map[string]any
	require.NoError(t, common.UnmarshalJsonStr(stored.Value, &list))
	require.Len(t, list, 3)
	require.Equal(t, "Legacy", list[0]["content"])
	require.ElementsMatch(t, []any{"a", "b"}, []any{list[1]["group"], list[2]["group"]})
	require.NotEqual(t, list[1]["id"], list[2]["id"])
	require.Equal(t, stored.Value, cfg.Announcements)
	notices, err := model.ActiveGroupNotices(t.Context())
	require.NoError(t, err)
	require.Len(t, notices, 2)
}
