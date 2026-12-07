package model

import (
	"context"
	"crypto/sha256"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestFundedLaneStatisticsCachePostgres(t *testing.T) {
	nativeAuthCacheFixture(t)
	f := newFundedLaneRuntimePGFixture(t, 0)
	ctx := t.Context()
	key, userKey := getTokenCacheKey(f.token.Key), getUserCacheKey(f.user.Id)
	fence := getTokenCacheFenceKey(f.token.Key)
	_, err := GetTokenByKey(f.token.Key, false)
	require.NoError(t, err)
	_, err = GetUserCache(f.user.Id)
	require.NoError(t, err)
	require.EqualValues(t, 2, common.RDB.Exists(ctx, key, userKey).Val())

	grant := f.grant("statistics-cache")
	funded, err := f.r.FundGrant(ctx, grant, "statistics-cache-allocation", 100, time.Now().Unix()+600,
		FundedLaneV1GrantLimits{MaxPending: 2, MaxReservedQuota: 100})
	require.NoError(t, err)
	require.True(t, funded.Committed)
	assert.EqualValues(t, 0, common.RDB.Exists(ctx, key, userKey).Val(), "funding still evicts the old root balance caches")
	ttl, err := common.RDB.PTTL(ctx, fence).Result()
	require.NoError(t, err)
	assert.Greater(t, ttl, 9*time.Second)
	assert.LessOrEqual(t, ttl, 10*time.Second)

	// Redis loss is repaired from the actual post-funding PG rows. This also
	// creates a hot permission cache without changing any grant/financial lease.
	require.NoError(t, common.RDB.FlushDB(ctx).Err())
	cachedToken, err := GetTokenByKey(f.token.Key, false)
	require.NoError(t, err)
	require.Equal(t, 900, cachedToken.RemainQuota)
	require.Equal(t, 7, cachedToken.UsedQuota)
	_, err = GetUserCache(f.user.Id)
	require.NoError(t, err)
	tokenBefore, err := common.RDB.HGetAll(ctx, key).Result()
	require.NoError(t, err)
	userBefore, err := common.RDB.HGetAll(ctx, userKey).Result()
	require.NoError(t, err)
	require.NotEmpty(t, tokenBefore)
	require.NotEmpty(t, userBefore)

	owner, quote, body := f.owner(t, grant, "statistics-cache-owner")
	_, err = f.r.Reserve(ctx, owner, quote, "127.0.0.1")
	require.NoError(t, err)
	_, attempt, err := f.r.PrepareFencedDispatch(ctx, owner, sha256.Sum256(body), "127.0.0.1")
	require.NoError(t, err)
	require.NoError(t, attempt.Send(ctx, body, func(context.Context, []byte) error { return nil }))
	proof := PaidLaneV1TerminalUsageProof{OutboundDigest: sha256.Sum256(body),
		TerminalResponseDigest: sha256.Sum256([]byte("statistics-cache-native-usage")),
		PromptTokens:           10, CompletionTokens: 5, TotalTokens: 15, NativeStream: true}
	_, _, err = f.r.Observe(ctx, owner, proof)
	require.NoError(t, err)
	settled, err := f.r.Settle(ctx, owner)
	require.NoError(t, err)
	require.Equal(t, 15, settled.Actual)
	count, err := f.r.ProjectStatistics(ctx, 32)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	settled, err = f.r.Settle(ctx, owner)
	require.NoError(t, err)
	require.True(t, settled.Replayed)
	count, err = f.r.ProjectStatistics(ctx, 32)
	require.NoError(t, err)
	require.Zero(t, count)

	var user User
	var token Token
	require.NoError(t, f.admin.First(&user, f.user.Id).Error)
	require.NoError(t, f.admin.First(&token, f.token.Id).Error)
	assert.Equal(t, 15, user.UsedQuota)
	assert.Equal(t, 1, user.RequestCount)
	assert.Equal(t, 22, token.UsedQuota)
	assert.Equal(t, 900, user.QuotaPaid)
	assert.Equal(t, 900, token.RemainQuota)
	tokenAfter, err := common.RDB.HGetAll(ctx, key).Result()
	require.NoError(t, err)
	userAfter, err := common.RDB.HGetAll(ctx, userKey).Result()
	require.NoError(t, err)
	assert.Equal(t, tokenBefore, tokenAfter, "statistics do not change permission metadata, MAC, expiry or cached remaining quota")
	assert.Equal(t, userBefore, userAfter)
	assert.EqualValues(t, 0, common.RDB.Exists(ctx, fence).Val(), "statistics must not start another ten-second quota fence")

	var queries atomic.Int32
	const queryHook = "funded-statistics:cache-hit"
	main := DB
	require.NoError(t, main.Callback().Query().Before("gorm:query").Register(queryHook, func(*gorm.DB) { queries.Add(1) }))
	t.Cleanup(func() { require.NoError(t, main.Callback().Query().Remove(queryHook)) })
	cachedToken, err = GetTokenByKey(f.token.Key, false)
	require.NoError(t, err)
	_, err = GetUserCache(f.user.Id)
	require.NoError(t, err)
	assert.Zero(t, queries.Load(), "authenticated cache reads remain independent of the ordinary SQL pool")
	assert.Equal(t, 7, cachedToken.UsedQuota, "usage display must use its separate current-DB read")

	_, err = f.r.StopGrant(ctx, grant)
	require.NoError(t, err)
	closed, err := f.r.CloseGrant(ctx, grant, "statistics-cache-return", "statistics-cache-allocation")
	require.NoError(t, err)
	require.True(t, closed.Committed)
	assert.Equal(t, 85, closed.ReturnedQuota)
	assert.EqualValues(t, 0, common.RDB.Exists(ctx, key, userKey).Val(), "returning unused escrow still invalidates balances")
	ttl, err = common.RDB.PTTL(ctx, fence).Result()
	require.NoError(t, err)
	assert.Greater(t, ttl, 9*time.Second)
	assert.LessOrEqual(t, ttl, 10*time.Second)

	// A subsequent permission change retains its non-expiring revision fence.
	// An old cache publication cannot revive the original enabled credential.
	require.NoError(t, common.RDB.FlushDB(ctx).Err())
	cachedToken, err = GetTokenByKey(f.token.Key, false)
	require.NoError(t, err)
	stale := *cachedToken
	cachedToken.Status = common.TokenStatusDisabled
	require.NoError(t, cachedToken.SelectUpdate())
	published, err := cacheInitToken(stale)
	require.NoError(t, err)
	require.Zero(t, published)
	disabled, err := ValidateUserTokenIdentity(f.token.Key)
	require.ErrorIs(t, err, ErrTokenInvalid)
	require.NotNil(t, disabled)
	assert.Equal(t, common.TokenStatusDisabled, disabled.Status)
	assert.Greater(t, disabled.CacheRevision, stale.CacheRevision)
}
