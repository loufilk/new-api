package model

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTokenAutoGroupsRoundTripThroughRedisHashCache(t *testing.T) {
	useUserCacheMiniRedis(t)
	token := Token{
		Id:         42,
		UserId:     7,
		Key:        "token-auto-groups-cache-key",
		Name:       "auto-cache",
		Group:      "auto",
		AutoGroups: `["vip","default"]`,
	}

	require.NoError(t, cacheSetTokenForTest(token))
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, token.AutoGroups, cached.AutoGroups)
	groups, err := cached.GetAutoGroups()
	require.NoError(t, err)
	assert.Equal(t, []string{"vip", "default"}, groups)
}

func TestTokenAllowUserQuotaQueryRoundTripsThroughRedisHashCache(t *testing.T) {
	server := useUserCacheMiniRedis(t)
	token := Token{Id: 43, UserId: 7, Key: "token-user-quota-cache-key", Name: "user-quota-cache", AllowUserQuotaQuery: true}

	require.NoError(t, cacheSetTokenForTest(token))
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.True(t, cached.AllowUserQuotaQuery)
	assert.Positive(t, server.TTL(getTokenCacheKey(token.Key)))
}

func TestTokenSmartRoutingRoundTripsAndRevokesCachedPolicy(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)
	owner := createAccessTokenTestUser(t, "smart-cache-owner")
	token := Token{UserId: owner.Id, Key: "synthetic-smart-cache", Name: "smart-cache", Group: "default",
		SmartRouting: true, RoutingStrategy: "price", NoRetryWithinGroup: true, ProjectLabel: "Team A",
		Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}
	require.NoError(t, token.Insert())
	require.NoError(t, cacheSetTokenForTest(token))
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.True(t, cached.SmartRouting)
	assert.True(t, cached.NoRetryWithinGroup)
	assert.Equal(t, "price", cached.RoutingStrategy)
	assert.Equal(t, "Team A", cached.ProjectLabel)
	token.SmartRouting, token.NoRetryWithinGroup = false, false
	token.RoutingStrategy, token.ProjectLabel = "speed", "Team B"
	require.NoError(t, token.Update())
	_, err = cacheGetTokenByKey(token.Key)
	require.Error(t, err)
	reloaded, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.False(t, reloaded.SmartRouting)
	assert.False(t, reloaded.NoRetryWithinGroup)
	assert.Equal(t, "speed", reloaded.RoutingStrategy)
	assert.Equal(t, "Team B", reloaded.ProjectLabel)
}

func TestTokenUpdateRevokesCachedUserQuotaQueryPermission(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)
	owner := createAccessTokenTestUser(t, "token-quota-cache-owner")
	token := Token{UserId: owner.Id, Key: "token-user-quota-revoked-key", Name: "user-quota-revoked", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true, Group: "default", AllowUserQuotaQuery: true}
	require.NoError(t, token.Insert())
	require.NoError(t, cacheSetTokenForTest(token))
	preheated, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	require.True(t, preheated.AllowUserQuotaQuery)

	token.AllowUserQuotaQuery = false
	require.NoError(t, token.Update())
	_, err = cacheGetTokenByKey(token.Key)
	require.Error(t, err, "revocation must invalidate a previously granted cached permission")
	reloaded, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.False(t, reloaded.AllowUserQuotaQuery)
	assert.NotEmpty(t, reloaded.Key, "permission revocation must preserve the token identity")
}

func TestTokenUpdateSynchronouslyNarrowsPreheatedAutoGroupsCache(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)
	owner := createAccessTokenTestUser(t, "token-auto-cache-owner")
	token := Token{
		UserId:          owner.Id,
		Key:             "token-auto-groups-update-cache-key",
		Name:            "auto-cache-update",
		Status:          common.TokenStatusEnabled,
		ExpiredTime:     -1,
		UnlimitedQuota:  true,
		Group:           "auto",
		CrossGroupRetry: true,
		AutoGroups:      `["default","vip"]`,
	}
	require.NoError(t, token.Insert())
	require.NoError(t, cacheSetTokenForTest(token))

	preheated, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.JSONEq(t, `["default","vip"]`, preheated.AutoGroups)

	require.NoError(t, token.SetAutoGroups([]string{"vip"}))
	require.NoError(t, token.Update())
	// Update 是限制性变更：写库前删除缓存并设置 fence。缓存不再提供旧的
	// 宽分组值，下一次读取必须看到收紧后的分组。
	_, cacheErr := cacheGetTokenByKey(token.Key)
	require.Error(t, cacheErr, "the pre-update cache entry must be invalidated")
	reloaded, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.JSONEq(t, `["vip"]`, reloaded.AutoGroups)
}

// cacheSetTokenForTest 以测试身份写入完整 token 缓存（含额度字段），
// 模拟“已水合”的缓存状态。
func cacheSetTokenForTest(token Token) error {
	token.CacheRevision = max(token.CacheRevision, 1)
	pending, _ := tokenPermissionKeys(token.Key)
	claim, err := claimPermissionCacheAuthority(context.Background(), pending)
	if err != nil {
		return err
	}
	_, err = publishTokenSnapshot(context.Background(), token, claim)
	return err
}
