package model

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Runs inside TestGroupRenamePostgresRedis, which owns the disposable database.
func testGroupSettings(t *testing.T) {
	setupGroupRenameTest(t)
	previous := groupCatalogRuntime.Load()
	t.Cleanup(func() {
		groupCatalogRuntime.Store(previous)
		_ = DB.Where("1 = 1").Delete(&UserGroupEntitlement{}).Error
		_ = DB.Where("1 = 1").Delete(&UserGroupPricing{}).Error
	})
	seedGroupRenameOption(t, "GroupRatio", `{"default":1,"line":0.080,"spare":0.5}`)
	seedGroupRenameOption(t, "TopupGroupRatio", `{"line":1.2}`)
	seedGroupRenameOption(t, "UserUsableGroups", `{"default":"Default group","line":"line","auto":"Auto"}`)
	seedGroupRenameOption(t, "GroupGroupRatio", `{"spare":{"default":0.9},"default":{"spare":0.4,"line":0.07}}`)
	seedGroupRenameOption(t, "AutoGroups", `["default","spare"]`)
	seedGroupRenameOption(t, "group_ratio_setting.group_special_usable_group", `{"default":{"+:spare":"spare"}}`)

	root := User{Username: "groups-root", AffCode: "groups-root", Role: common.RoleRootUser, Group: "default", Status: common.UserStatusEnabled, AuthVersion: 1}
	alice := User{Username: "groups-alice", AffCode: "groups-alice", Group: "default", Status: common.UserStatusEnabled, AuthVersion: 1}
	bob := User{Username: "groups-bob", AffCode: "groups-bob", Group: "line", Status: common.UserStatusEnabled, AuthVersion: 1}
	for _, user := range []*User{&root, &alice, &bob} {
		require.NoError(t, DB.Create(user).Error)
	}
	session := UserSession{SID: "groups-session", UserID: root.Id, Version: 1, UserAuthVersion: 1, Status: UserSessionStatusActive, ExpiresAt: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, DB.Create(&session).Error)
	identity := AuthSessionIdentity{UserID: root.Id, SessionID: session.SID, UserAuthVersion: 1, SessionVersion: 1}
	ctx := context.Background()

	read := func() (map[string]GroupSettings, int64) {
		snapshot, err := ReadGroupSettings(ctx)
		require.NoError(t, err)
		groups := make(map[string]GroupSettings, len(snapshot.Groups))
		for _, group := range snapshot.Groups {
			groups[group.Name] = group
		}
		return groups, snapshot.Revision
	}
	option := func(key string) string {
		var row Option
		require.NoError(t, DB.Where(&Option{Key: key}).First(&row).Error)
		return row.Value
	}

	notice := GroupNotice{Level: "down", Message: "maintenance", SuggestGroup: "spare"}
	require.ErrorIs(t, SaveGroupNotice(ctx, "line", notice, AuthSessionIdentity{}), ErrGroupRenamePermission)
	require.ErrorIs(t, SaveGroupNotice(ctx, "line", GroupNotice{Level: "bad", Message: "x"}, identity), ErrInvalidGroupSettings)
	require.ErrorIs(t, SaveGroupNotice(ctx, "line", GroupNotice{Level: "info", Message: "x", SuggestGroup: "missing"}, identity), ErrGroupMissing)
	require.NoError(t, SaveGroupNotice(ctx, "line", notice, identity))
	require.NoError(t, SaveGroupNotice(ctx, "spare", GroupNotice{Level: "info", Message: "expires", EndsAt: time.Now().Unix() - 1}, identity))
	notices, err := ActiveGroupNotices(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string]GroupNotice{"line": notice}, notices)
	require.NoError(t, SaveGroupNotice(ctx, "spare", GroupNotice{Level: "info", Message: "incoming"}, identity))
	require.Error(t, validateOptionValue(groupNoticeOptionKey, "{}"))
	groups, revision := read()
	require.Len(t, groups, 3)
	topup := 1.2
	assert.Equal(t, GroupSettings{Name: "line", Ratio: 0.08, TopupRatio: &topup, Access: GroupAccessEveryone, Badges: []string{}}, groups["line"])
	assert.Equal(t, GroupAccessAssigned, groups["spare"].Access)
	assert.Empty(t, groups["default"].Description, "a shipped source key is not marketplace text")

	// One save covers the rate, access, display and grants together.
	line := groups["line"]
	line.Label, line.Description, line.Access, line.Ratio = "Main line", "Direct route", GroupAccessGranted, 0.1
	next, err := SaveGroupSettings(ctx, revision, GroupSettingsUpdate{GroupSettings: line, GrantUsers: []int{alice.Id, bob.Id, alice.Id}}, identity)
	require.NoError(t, err)
	require.Equal(t, revision+1, next)
	assert.JSONEq(t, `{"default":1,"line":0.1,"spare":0.5}`, option("GroupRatio"))
	assert.JSONEq(t, `{"default":"Default group","auto":"Auto"}`, option("UserUsableGroups"))
	require.True(t, IsExclusiveGroup("line"))
	allowed, err := HasUserExclusiveGroup(ctx, alice.Id, "line")
	require.NoError(t, err)
	require.True(t, allowed)

	// A stale editor is refused and changes nothing.
	line.Ratio = 0.2
	_, err = SaveGroupSettings(ctx, revision, GroupSettingsUpdate{GroupSettings: line}, identity)
	require.ErrorIs(t, err, ErrGroupConfigChanged)
	assert.JSONEq(t, `{"default":1,"line":0.1,"spare":0.5}`, option("GroupRatio"))

	// An unknown account rolls the whole save back, the new rate included.
	_, err = SaveGroupSettings(ctx, next, GroupSettingsUpdate{GroupSettings: line, GrantUsers: []int{999999}}, identity)
	require.Error(t, err)
	assert.JSONEq(t, `{"default":1,"line":0.1,"spare":0.5}`, option("GroupRatio"))

	line.Ratio = 0.1
	next, err = SaveGroupSettings(ctx, next, GroupSettingsUpdate{GroupSettings: line, RevokeUsers: []int{bob.Id}}, identity)
	require.NoError(t, err)
	usage, err := ReadGroupUsage(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 1, usage["line"].Grants)
	assert.EqualValues(t, 1, usage["line"].Users)

	unchanged, err := SaveGroupSettings(ctx, next, GroupSettingsUpdate{GroupSettings: line}, identity)
	require.NoError(t, err)
	assert.Equal(t, next, unchanged, "saving the same values must not invalidate other editors")

	// Opening the group to everyone ends the individual grants with it.
	line.Access = GroupAccessEveryone
	next, err = SaveGroupSettings(ctx, next, GroupSettingsUpdate{GroupSettings: line}, identity)
	require.NoError(t, err)
	assert.False(t, IsExclusiveGroup("line"))
	usage, err = ReadGroupUsage(ctx)
	require.NoError(t, err)
	assert.Zero(t, usage["line"].Grants)
	assert.JSONEq(t, `{"default":"Default group","line":"Direct route","auto":"Auto"}`, option("UserUsableGroups"))

	_, err = SaveGroupSettings(ctx, next, GroupSettingsUpdate{GroupSettings: line, Create: true}, identity)
	require.ErrorIs(t, err, ErrGroupExists)
	next, err = UpdateGroupRates(ctx, next, map[string]float64{"line": 0.12, "spare": 0.6}, identity)
	require.NoError(t, err)
	assert.JSONEq(t, `{"default":1,"line":0.12,"spare":0.6}`, option("GroupRatio"))

	// A display name used to make a group impossible to delete.
	spare := GroupSettings{Name: "spare", Ratio: 0.6, Access: GroupAccessGranted, Label: "Spare"}
	next, err = SaveGroupSettings(ctx, next, GroupSettingsUpdate{GroupSettings: spare, GrantUsers: []int{alice.Id}}, identity)
	require.NoError(t, err)
	const currentAlert = `[{"type":"warning","content":"interruption","publishDate":"2026-12-25T05:00:00Z","group":"spare","id":84}]`
	seedGroupRenameOption(t, announcementOptionKey, currentAlert)
	token := Token{UserId: alice.Id, Key: "synthetic-groups-spare", Group: "spare", Status: common.TokenStatusEnabled}
	require.NoError(t, DB.Create(&token).Error)
	_, err = DeleteGroupSettings(ctx, next, "spare", identity)
	require.ErrorIs(t, err, ErrGroupRenameReferencedGroup)
	assert.JSONEq(t, currentAlert, option(announcementOptionKey))
	groups, _ = read()
	require.Contains(t, groups, "spare")
	assert.Equal(t, "Spare", groups["spare"].Label, "a refused deletion keeps the group's settings")
	require.NoError(t, DB.Unscoped().Delete(&token).Error)
	// The same inter-group rate may be present under both supported option keys.
	// Removing its last usage should clear both names in one transaction.
	seedGroupRenameOption(t, "group_ratio_setting.group_group_ratio", option("GroupGroupRatio"))

	next, err = DeleteGroupSettings(ctx, next, "spare", identity)
	require.NoError(t, err)
	groups, revision = read()
	assert.JSONEq(t, option("GroupGroupRatio"), option("group_ratio_setting.group_group_ratio"))
	assert.NotContains(t, groups, "spare")
	afterDelete, err := ReadGroupSettings(ctx)
	require.NoError(t, err)
	assert.NotContains(t, afterDelete.Notices, "spare")
	assert.JSONEq(t, `[{"type":"warning","content":"interruption","publishDate":"2026-12-25T05:00:00Z","id":84}]`, option(announcementOptionKey), "a reused name must not own the previous group's public incident")
	assert.Empty(t, afterDelete.Notices["line"].SuggestGroup)
	assert.Equal(t, notice.Message, afterDelete.Notices["line"].Message)
	require.NoError(t, SaveGroupNotice(ctx, "line", GroupNotice{Message: "  "}, identity))
	notices, err = ActiveGroupNotices(ctx)
	require.NoError(t, err)
	assert.Empty(t, notices)
	assert.Equal(t, next, revision)
	assert.JSONEq(t, `{"default":{"line":0.07}}`, option("GroupGroupRatio"))
	assert.JSONEq(t, `["default"]`, option("AutoGroups"))
	assert.JSONEq(t, `{}`, option("group_ratio_setting.group_special_usable_group"))
	usage, err = ReadGroupUsage(ctx)
	require.NoError(t, err)
	assert.NotContains(t, usage, "spare")

	// The remaining groups stay editable after a deletion.
	line.Ratio = 0.12
	line.Description = "Edited"
	next, err = SaveGroupSettings(ctx, next, GroupSettingsUpdate{GroupSettings: line}, identity)
	require.NoError(t, err)

	// Publication and group settings commit under the same version.
	published, err := SaveGroupSettings(ctx, next, GroupSettingsUpdate{
		GroupSettings: line, PublicLine: &PublicModelLineSettings{Label: "Listed"},
	}, identity)
	require.NoError(t, err)
	require.Equal(t, next+1, published)
	line.Ratio = 0.75
	_, err = SaveGroupSettings(ctx, published, GroupSettingsUpdate{
		GroupSettings: line, PublicLine: &PublicModelLineSettings{Label: "default"},
	}, identity)
	require.ErrorIs(t, err, ErrInvalidPublicModelLines)
	_, err = SaveGroupSettings(ctx, next, GroupSettingsUpdate{GroupSettings: line, Unpublish: true}, identity)
	require.ErrorIs(t, err, ErrGroupConfigChanged)
	snapshot, err := ReadGroupSettings(ctx)
	require.NoError(t, err)
	assert.Equal(t, published, snapshot.Revision)
	assert.Equal(t, "Listed", snapshot.PublicLines["line"].Label)
	assert.JSONEq(t, `{"default":1,"line":0.12}`, option("GroupRatio"))
	next, err = SaveGroupSettings(ctx, published, GroupSettingsUpdate{GroupSettings: line, Unpublish: true}, identity)
	require.NoError(t, err)
	snapshot, err = ReadGroupSettings(ctx)
	require.NoError(t, err)
	assert.Equal(t, published+1, next)
	assert.NotContains(t, snapshot.PublicLines, "line")
	assert.JSONEq(t, `{"default":1,"line":0.75}`, option("GroupRatio"))

	require.NoError(t, DB.Create(&UserGroupPricing{UserID: bob.Id, RatiosJSON: `{"line":0.05}`, Revision: 1, UpdatedAt: 1, UpdatedBy: root.Id}).Error)
	accounts, truncated, err := ListGroupAccountRules(ctx)
	require.NoError(t, err)
	assert.False(t, truncated)
	assert.Equal(t, []GroupAccountRules{{UserID: bob.Id, Username: "groups-bob", Group: "line", Grants: []string{}, Rates: map[string]float64{"line": 0.05}}}, accounts)
}

func TestSaveGroupSettingsRejectsInvalidInput(t *testing.T) {
	valid := GroupSettings{Name: "line", Ratio: 1, Access: GroupAccessEveryone}
	negative := -1.0
	for name, change := range map[string]func(*GroupSettingsUpdate){
		"reserved name":           func(u *GroupSettingsUpdate) { u.Name = "auto" },
		"comma in name":           func(u *GroupSettingsUpdate) { u.Name = "a,b" },
		"negative rate":           func(u *GroupSettingsUpdate) { u.Ratio = -0.1 },
		"rate above the limit":    func(u *GroupSettingsUpdate) { u.Ratio = 10001 },
		"negative top-up rate":    func(u *GroupSettingsUpdate) { u.TopupRatio = &negative },
		"unknown access":          func(u *GroupSettingsUpdate) { u.Access = "public" },
		"grants on an open group": func(u *GroupSettingsUpdate) { u.GrantUsers = []int{1} },
	} {
		t.Run(name, func(t *testing.T) {
			update := GroupSettingsUpdate{GroupSettings: valid}
			change(&update)
			_, err := SaveGroupSettings(context.Background(), 0, update, AuthSessionIdentity{})
			require.ErrorIs(t, err, ErrInvalidGroupSettings)
		})
	}
	_, err := DeleteGroupSettings(context.Background(), 0, "default", AuthSessionIdentity{})
	require.ErrorIs(t, err, ErrInvalidGroupSettings)
}
