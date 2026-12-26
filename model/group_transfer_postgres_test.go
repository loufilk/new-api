package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testGroupKeyTransfer(t *testing.T) {
	setupGroupRenameTest(t)
	t.Setenv(UserGroupPricingEnabledEnv, "true")
	require.NoError(t, DB.Where("1=1").Delete(&GroupKeyTransfer{}).Error)
	require.NoError(t, DB.Where("1=1").Delete(&UserGroupPricing{}).Error)
	seedGroupRenameOption(t, "GroupRatio", `{"default":1,"retiring":0.5,"live":1,"other":1}`)
	seedGroupRenameOption(t, "UserUsableGroups", `{"default":"Default","retiring":"legacy","live":"new"}`)
	seedGroupRenameOption(t, "GroupGroupRatio", `{"blocked":{"live":0.1},"default":{"live":0.8}}`)
	seedGroupRenameOption(t, "group_ratio_setting.group_special_usable_group", `{"blocked":{"-:live":"hidden"}}`)
	ctx := t.Context()
	now := time.Now().Unix()
	actor := func(name, group string, role int) AuthSessionIdentity {
		u := User{Username: name, AffCode: name, Group: group, Role: role, Email: name + "@example.invalid", Status: common.UserStatusEnabled, AuthVersion: 1}
		MarkNewUserEmailVerified(&u)
		require.NoError(t, DB.Create(&u).Error)
		s := UserSession{SID: "session-" + name, UserID: u.Id, Version: 1, UserAuthVersion: 1, Status: UserSessionStatusActive, ExpiresAt: now + 7200}
		require.NoError(t, DB.Create(&s).Error)
		return AuthSessionIdentity{UserID: u.Id, SessionID: s.SID, UserAuthVersion: 1, SessionVersion: 1}
	}
	root := actor("transfer-root", "default", common.RoleRootUser)
	owner := actor("transfer-owner", "default", common.RoleCommonUser)
	special := actor("transfer-special", "default", common.RoleCommonUser)
	denied := actor("transfer-denied", "blocked", common.RoleCommonUser)
	require.NoError(t, DB.Create(&UserGroupPricing{UserID: special.UserID, RatiosJSON: `{"live":0.2}`, Revision: 1, UpdatedAt: now, UpdatedBy: root.UserID}).Error)
	ch := Channel{Name: "successor", Key: "synthetic", Group: "live", Status: common.ChannelStatusEnabled, Models: "one"}
	require.NoError(t, DB.Create(&ch).Error)
	require.NoError(t, DB.Create(&Ability{Group: "live", Model: "one", ChannelId: ch.Id, Enabled: true}).Error)
	seed := func(owner int, name string, opt bool) Token {
		token := Token{UserId: owner, Key: "fixture-" + name, Name: name, Status: common.TokenStatusEnabled, Group: "retiring", AutoTransfer: opt, RemainQuota: 900, DailyQuota: 100, ModelLimitsEnabled: true, ModelLimits: "one", ExpiredTime: -1}
		require.NoError(t, DB.Create(&token).Error)
		return token
	}
	expensive := seed(owner.UserID, "pause", true)
	decline := seed(owner.UserID, "decline", true)
	cheaper := seed(special.UserID, "no-increase", true)
	optout := seed(special.UserID, "keep", false)
	forbidden := seed(denied.UserID, "denied", true)
	read := func(id int) Token { current, err := GetTokenById(id); require.NoError(t, err); return *current }
	snapshot, err := ReadGroupSettings(ctx)
	require.NoError(t, err)
	_, err = SetGroupSuccessor(ctx, owner, snapshot.Revision, "retiring", "live", false)
	require.ErrorIs(t, err, ErrGroupRenamePermission)
	preview, err := SetGroupSuccessor(ctx, root, snapshot.Revision, "retiring", "live", true)
	require.NoError(t, err)
	assert.Equal(t, 1, preview.Applied)
	assert.Equal(t, 2, preview.Pending)
	assert.Equal(t, 1, preview.Skipped)
	assert.Equal(t, "retiring", read(cheaper.Id).Group)
	require.Zero(t, read(expensive.Id).PendingTransferID)
	result, err := SetGroupSuccessor(ctx, root, snapshot.Revision, "retiring", "live", false)
	require.NoError(t, err)
	assert.Equal(t, snapshot.Revision+1, result.Revision)
	_, err = SetGroupSuccessor(ctx, root, snapshot.Revision, "retiring", "live", false)
	require.ErrorIs(t, err, ErrGroupConfigChanged)
	assert.Equal(t, "retiring", read(optout.Id).Group)
	assert.Equal(t, "retiring", read(forbidden.Id).Group)
	moved := read(cheaper.Id)
	assert.Equal(t, "live", moved.Group)
	assert.Equal(t, common.TokenStatusEnabled, moved.Status)
	assert.Equal(t, cheaper.Key, moved.Key)
	assert.Equal(t, cheaper.RemainQuota, moved.RemainQuota)
	assert.Equal(t, cheaper.DailyQuota, moved.DailyQuota)
	assert.Equal(t, cheaper.ModelLimits, moved.ModelLimits)
	paused := read(expensive.Id)
	require.Equal(t, common.TokenStatusDisabled, paused.Status)
	require.Positive(t, paused.PendingTransferID)
	paused.Status = common.TokenStatusEnabled
	_, err = paused.UpdateStatusAtGroupConfigVersion(1, result.Revision, func(*Token) error { return nil })
	require.ErrorIs(t, err, ErrTokenSettingsChanged)
	_, err = ReviewTokenTransfer(ctx, denied, expensive.Id, nil)
	require.Error(t, err)
	quote, err := ReviewTokenTransfer(ctx, owner, expensive.Id, nil)
	require.NoError(t, err)
	require.NotNil(t, quote.TargetRatio)
	assert.Equal(t, 0.8, *quote.TargetRatio)
	assert.Equal(t, 0.5, quote.OriginalRatio)
	mail, recipient, err := ClaimGroupTransferMail(ctx, now+10)
	require.NoError(t, err)
	require.NotNil(t, mail)
	require.NotNil(t, recipient)
	assert.Equal(t, owner.UserID, recipient.Id)
	require.NoError(t, FinishGroupTransferMail(ctx, mail, now+10, false))
	decision := TokenTransferDecision{TransferID: quote.TransferID, ExpectedVersion: quote.Version, ExpectedRatio: quote.TargetRatio, Successor: "live", Decision: "confirm"}
	require.NoError(t, DB.Create(&UserGroupPricing{UserID: owner.UserID, RatiosJSON: `{"live":1.3}`, Revision: 1, UpdatedAt: now, UpdatedBy: root.UserID}).Error)
	_, err = ReviewTokenTransfer(ctx, owner, expensive.Id, &decision)
	require.ErrorIs(t, err, ErrTransferChanged)
	assert.Equal(t, common.TokenStatusDisabled, read(expensive.Id).Status)
	decision.ExpectedRatio = new(1.3)
	_, err = ReviewTokenTransfer(ctx, owner, expensive.Id, &decision)
	require.NoError(t, err)
	_, err = ReviewTokenTransfer(ctx, owner, expensive.Id, &decision)
	require.ErrorIs(t, err, ErrTransferChanged)
	confirmed := read(expensive.Id)
	assert.Equal(t, common.TokenStatusEnabled, confirmed.Status)
	assert.Equal(t, "live", confirmed.Group)
	assert.Equal(t, expensive.Key, confirmed.Key)
	assert.Zero(t, confirmed.PendingTransferID)
	other, err := ReviewTokenTransfer(ctx, owner, decline.Id, nil)
	require.NoError(t, err)
	_, err = ReviewTokenTransfer(ctx, owner, decline.Id, &TokenTransferDecision{TransferID: other.TransferID, ExpectedVersion: other.Version, Decision: "decline"})
	require.NoError(t, err)
	refused := read(decline.Id)
	assert.False(t, refused.AutoTransfer)
	assert.Zero(t, refused.PendingTransferID)
	assert.Equal(t, common.TokenStatusDisabled, refused.Status)
	assert.Equal(t, "retiring", refused.Group)
	history, err := ListGroupTransfers(ctx, "retiring", 0)
	require.NoError(t, err)
	require.Len(t, history, 3)
	encoded, err := common.Marshal(history)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "fixture-")
	assert.NotContains(t, string(encoded), "@example.invalid")
	mail, _, err = ClaimGroupTransferMail(ctx, now+3600)
	require.NoError(t, err)
	assert.Nil(t, mail)
}
