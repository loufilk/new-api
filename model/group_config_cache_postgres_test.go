package model

import (
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestGroupConfigLocalSettingsKeepWarmIdentities(t *testing.T) {
	nativeAuthCacheFixture(t)
	setupGroupRenameTest(t)
	seedGroupRenameOption(t, "GroupRatio", `{"regular":1}`)
	user := nativeAuthUser(t, "regular")
	token := nativeAuthToken(t, user)
	_, err := GetUserCache(user.Id)
	require.NoError(t, err)
	setGroupConfigAppliedVersion(0)
	setGroupGuardOption(t, "GroupRatio", `{"regular":0.5}`)
	setGroupGuardOption(t, groupConfigVersionOptionKey, "1")
	// A settings-only commit must still be usable when identity tables
	// are busy. No global user/token sweep belongs in this critical section.
	const hook = "settings_busy_identities"
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" || tx.Statement.Table == "tokens" {
			tx.AddError(errors.New("busy identity table"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, DB.Callback().Query().Remove(hook)) })
	require.NoError(t, applyCommittedGroupConfigInvalidation(1, nil))
	assert.Equal(t, 0.5, ratio_setting.GetGroupRatio("regular"))
	assert.EqualValues(t, 1, groupConfigAppliedVersion.Load())
	_, err = cacheGetUserBase(user.Id)
	require.NoError(t, err)
	_, err = cacheGetTokenByKey(token.Key)
	require.NoError(t, err)

	// A gap in local history cannot use the settings-only shortcut.
	setGroupGuardOption(t, groupConfigVersionOptionKey, "3")
	require.ErrorContains(t, applyCommittedGroupConfigInvalidation(3, nil), "busy identity table")
	assert.EqualValues(t, 1, groupConfigAppliedVersion.Load())
	assert.True(t, groupConfigRuntimeInvalid.Load())
}

func TestGroupConfigMissedRenameRevokesStalePermissions(t *testing.T) {
	nativeAuthCacheFixture(t)
	setupGroupRenameTest(t)
	user := nativeAuthUser(t, "old")
	token := nativeAuthToken(t, user)
	_, err := GetUserCache(user.Id)
	require.NoError(t, err)
	require.NoError(t, common.RDB.HSet(t.Context(), getUserCacheKey(user.Id), "Quota", 4321).Err())
	// Simulate a missed event from a writer using a different cache.
	setGroupConfigAppliedVersion(0)
	setGroupGuardOption(t, "GroupRatio", `{"new":1}`)
	setGroupGuardOption(t, groupConfigVersionOptionKey, "2")
	require.NoError(t, DB.Model(&User{}).Where("id = ?", user.Id).Updates(map[string]any{"group": "new", "cache_revision": user.CacheRevision + 1}).Error)
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", token.Id).Updates(map[string]any{"group": "new", "cache_revision": token.CacheRevision + 1}).Error)
	_, tokenFloor := tokenPermissionKeys(token.Key)
	require.NoError(t, common.RDB.Del(t.Context(), tokenFloor).Err())
	require.NoError(t, common.RDB.LPush(t.Context(), tokenFloor, "wrong-type").Err())
	require.Error(t, applyGroupConfigInvalidation(2, nil, true))
	assert.True(t, groupConfigRuntimeInvalid.Load())
	assert.Zero(t, groupConfigAppliedVersion.Load())
	require.NoError(t, common.RDB.Del(t.Context(), tokenFloor).Err())
	require.NoError(t, common.RDB.Set(t.Context(), tokenFloor, token.CacheRevision, 0).Err())
	require.NoError(t, applyGroupConfigInvalidation(2, nil, true))
	assert.False(t, groupConfigRuntimeInvalid.Load())
	assert.EqualValues(t, 2, groupConfigAppliedVersion.Load())
	_, err = cacheGetUserBase(user.Id)
	assert.ErrorIs(t, err, ErrPermissionCacheStale)
	_, err = cacheGetTokenByKey(token.Key)
	assert.ErrorIs(t, err, ErrPermissionCacheStale)
	assert.ErrorIs(t, writeUserCache(user.ToBaseUser(), true), ErrPermissionCacheStale)
	written, err := cacheInitToken(token)
	require.NoError(t, err)
	assert.Zero(t, written)
	currentUser, err := GetUserCache(user.Id)
	require.NoError(t, err)
	currentToken, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.Equal(t, "new", currentUser.Group)
	assert.Equal(t, "new", currentToken.Group)
	cached, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 4321, cached.Quota)

	// A delayed repair must not roll back a newer publication or cancel
	// another writer's claim. A pending identity must remain unreadable.
	pending, floor := userPermissionKeys(user.Id)
	require.NoError(t, common.RDB.Set(t.Context(), pending, "new-writer", 0).Err())
	require.NoError(t, revokeStaleGroupRevisions(map[string]int64{floor: user.CacheRevision, tokenFloor: currentToken.CacheRevision}))
	assert.Equal(t, "new-writer", common.RDB.Get(t.Context(), pending).Val())
	revision, err := common.RDB.Get(t.Context(), floor).Int64()
	require.NoError(t, err)
	assert.Equal(t, currentUser.CacheRevision, revision)
	_, err = cacheGetUserBase(user.Id)
	assert.ErrorIs(t, err, ErrPermissionCacheStale)
	_, err = cacheGetTokenByKey(token.Key)
	assert.NoError(t, err)
}
