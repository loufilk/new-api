package model

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// These exercise the real server through the existing disposable PG/Redis
// fixture. A command hook observes boundaries; it never substitutes a Redis
// reply or decides whether an invalidation succeeded.
type tokenFenceCommandHook struct {
	before func(context.Context, redis.Cmder) error
}

func (h tokenFenceCommandHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h tokenFenceCommandHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h tokenFenceCommandHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if h.before != nil {
			if err := h.before(ctx, cmd); err != nil {
				return err
			}
		}
		return next(ctx, cmd)
	}
}

func TestTokenCacheFenceNativeSingleCommandAndStalePublication(t *testing.T) {
	nativeAuthCacheFixture(t)
	token := nativeAuthToken(t, nativeAuthUser(t, "default"))
	cacheKey, fenceKey := getTokenCacheKey(token.Key), getTokenCacheFenceKey(token.Key)
	require.EqualValues(t, 1, common.RDB.Exists(t.Context(), cacheKey).Val())
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, invalidateTokenCacheForMutationContext(canceled, token.Key), context.Canceled)
	require.EqualValues(t, 0, common.RDB.Exists(t.Context(), fenceKey).Val())
	require.EqualValues(t, 1, common.RDB.Exists(t.Context(), cacheKey).Val())
	var commands []string
	record := true
	common.RDB.AddHook(tokenFenceCommandHook{before: func(_ context.Context, cmd redis.Cmder) error {
		if record {
			commands = append(commands, cmd.Name())
		}
		return nil
	}})
	require.NoError(t, invalidateTokenCacheForMutationContext(t.Context(), token.Key))
	record = false
	// This protects the lock-hold reduction: a cold script cache must not add
	// EVALSHA/NOSCRIPT or a second SET/DEL round trip.
	require.Equal(t, []string{"eval"}, commands)
	require.EqualValues(t, 0, common.RDB.Exists(t.Context(), cacheKey).Val())
	ttl, err := common.RDB.PTTL(t.Context(), fenceKey).Result()
	require.NoError(t, err)
	require.Greater(t, ttl, 9*time.Second)
	require.LessOrEqual(t, ttl, time.Duration(tokenCacheFenceSeconds)*time.Second)
	published, err := cacheInitToken(token)
	require.NoError(t, err)
	require.Zero(t, published, "a pre-mutation snapshot cannot republish while fenced")
	require.EqualValues(t, 0, common.RDB.Exists(t.Context(), cacheKey).Val())

	// A retry with an already absent hash is still successful and refreshes an
	// almost expired fence; a DEL result of zero is not an invalidation error.
	require.NoError(t, common.RDB.PExpire(t.Context(), fenceKey, time.Second).Err())
	require.NoError(t, invalidateTokenCacheForMutationContext(t.Context(), token.Key))
	ttl, err = common.RDB.PTTL(t.Context(), fenceKey).Result()
	require.NoError(t, err)
	require.Greater(t, ttl, 9*time.Second)
}

func TestTokenCacheFenceNativeWinsAgainstAlreadyReadPublisher(t *testing.T) {
	nativeAuthCacheFixture(t)
	token := nativeAuthToken(t, nativeAuthUser(t, "default"))
	cacheKey := getTokenCacheKey(token.Key)
	entered, resume := make(chan struct{}), make(chan struct{})
	var intercepted atomic.Bool
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(resume) }) })
	common.RDB.AddHook(tokenFenceCommandHook{before: func(ctx context.Context, cmd redis.Cmder) error {
		args := cmd.Args()
		// cacheInitToken has already read its revision/hash and prepared a
		// stale publication when it reaches this real final EVAL.
		if cmd.Name() == "eval" && len(args) > 3 && args[3] == cacheKey && intercepted.CompareAndSwap(false, true) {
			close(entered)
			select {
			case <-resume:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}})
	type publication struct {
		code int
		err  error
	}
	done := make(chan publication, 1)
	go func() {
		code, err := cacheInitToken(token)
		done <- publication{code, err}
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("publisher did not reach the post-read barrier")
	}
	require.NoError(t, invalidateTokenCacheForMutationContext(t.Context(), token.Key))
	release.Do(func() { close(resume) })
	select {
	case result := <-done:
		require.NoError(t, result.err)
		require.Zero(t, result.code)
	case <-time.After(2 * time.Second):
		t.Fatal("publisher did not finish after invalidation")
	}
	require.EqualValues(t, 0, common.RDB.Exists(t.Context(), cacheKey).Val())
	require.EqualValues(t, 1, common.RDB.Exists(t.Context(), getTokenCacheFenceKey(token.Key)).Val())
}

func TestTokenCacheFenceNativeScriptErrorRetainsRaisedFence(t *testing.T) {
	nativeAuthCacheFixture(t)
	token := nativeAuthToken(t, nativeAuthUser(t, "default"))
	admin := common.RDB
	const username, password = "fixture-token-fence", "synthetic-token-fence-only"
	require.NoError(t, admin.Do(t.Context(), "ACL", "SETUSER", username, "reset", "on", ">"+password, "~*", "+@all", "-eval").Err())
	t.Cleanup(func() { require.NoError(t, admin.Do(context.Background(), "ACL", "DELUSER", username).Err()) })
	options := *admin.Options()
	options.Username, options.Password, options.MaxRetries = username, password, -1
	restricted := redis.NewClient(&options)
	require.NoError(t, restricted.Ping(t.Context()).Err())
	common.RDB = restricted
	t.Cleanup(func() { common.RDB = admin; require.NoError(t, restricted.Close()) })
	err := invalidateTokenCacheForMutationContext(t.Context(), token.Key)
	require.Error(t, err, "EVAL denial must not fall back to allowed SET and DEL commands")
	require.Contains(t, err.Error(), "NOPERM")
	require.EqualValues(t, 0, admin.Exists(t.Context(), getTokenCacheFenceKey(token.Key)).Val())
	require.EqualValues(t, 1, admin.Exists(t.Context(), getTokenCacheKey(token.Key)).Val())
	require.NoError(t, admin.Do(t.Context(), "ACL", "SETUSER", username, "+eval", "-del").Err())
	err = invalidateTokenCacheForMutationContext(t.Context(), token.Key)
	require.Error(t, err, "a DEL denied inside EVAL must not become success")
	require.Contains(t, err.Error(), "permission")
	// Lua errors do not undo an earlier command: this is the same safe
	// partial failure as the previous SET-success/DEL-failure sequence.
	require.EqualValues(t, 1, admin.Exists(t.Context(), getTokenCacheFenceKey(token.Key)).Val())
	require.EqualValues(t, 1, admin.Exists(t.Context(), getTokenCacheKey(token.Key)).Val())
	require.NoError(t, admin.Do(t.Context(), "ACL", "SETUSER", username, "+del").Err())
	require.NoError(t, invalidateTokenCacheForMutationContext(t.Context(), token.Key))
	require.EqualValues(t, 0, admin.Exists(t.Context(), getTokenCacheKey(token.Key)).Val())
}

// Swallow a real server reply and close that TCP connection. The server has
// executed EVAL, but the caller sees EOF and cannot infer its result. No mocked
// command result or timing race stands in for this acknowledgement loss.
type tokenFenceDropReplyConn struct {
	net.Conn
	drop *atomic.Bool
}

func (c *tokenFenceDropReplyConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.drop.CompareAndSwap(true, false) {
		_ = c.Conn.Close()
		return 0, io.EOF
	}
	return n, err
}

func TestTokenCacheFenceNativeLostReplyReplayAndLiveTransaction(t *testing.T) {
	nativeAuthCacheFixture(t)
	token := nativeAuthToken(t, nativeAuthUser(t, "default"))
	require.NoError(t, DB.Model(&token).Update("remain_quota", 1000).Error)
	admin := common.RDB
	options := *admin.Options()
	require.Nil(t, options.TLSConfig, "this lost-reply fixture owns a plain loopback listener")
	options.MaxRetries, options.Protocol, options.DisableIdentity = -1, 2, true
	options.MaintNotificationsConfig = &maintnotifications.Config{Mode: maintnotifications.ModeDisabled}
	var drop atomic.Bool
	options.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &tokenFenceDropReplyConn{Conn: conn, drop: &drop}, nil
	}
	client := redis.NewClient(&options)
	require.NoError(t, client.Ping(t.Context()).Err()) // finish auth/SELECT/HELLO before arming
	common.RDB = client
	t.Cleanup(func() { common.RDB = admin; require.NoError(t, client.Close()) })
	drop.Store(true)
	err := invalidateTokenCacheForMutationContext(t.Context(), token.Key)
	require.ErrorIs(t, err, io.EOF)
	require.False(t, drop.Load(), "the real server reply must have been swallowed")
	require.EqualValues(t, 1, admin.Exists(t.Context(), getTokenCacheFenceKey(token.Key)).Val())
	require.EqualValues(t, 0, admin.Exists(t.Context(), getTokenCacheKey(token.Key)).Val())
	require.NoError(t, invalidateTokenCacheForMutationContext(t.Context(), token.Key))

	// Keep the existing live-context policy at the financial caller: a cache
	// error is logged, while the authoritative SQL transaction can commit.
	drop.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	require.NoError(t, DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return ApplyTokenQuotaDeltaTx(tx, token.Id, token.Key, -17)
	}))
	require.False(t, drop.Load())
	var stored Token
	require.NoError(t, DB.First(&stored, token.Id).Error)
	require.Equal(t, 983, stored.RemainQuota)
	require.Equal(t, 17, stored.UsedQuota)
	require.Equal(t, token.Status, stored.Status)
}

func TestTokenCacheFenceNativeRedisDeadlineRollsBackWalletAndToken(t *testing.T) {
	nativeAuthCacheFixture(t)
	user := nativeAuthUser(t, "default")
	token := nativeAuthToken(t, user)
	require.NoError(t, DB.Model(&user).Updates(map[string]any{"quota": 1000, "quota_paid": 1000}).Error)
	require.NoError(t, DB.Model(&token).Update("remain_quota", 1000).Error)
	var attempted atomic.Bool
	fenceKey := getTokenCacheFenceKey(token.Key)
	common.RDB.AddHook(tokenFenceCommandHook{before: func(_ context.Context, cmd redis.Cmder) error {
		args := cmd.Args()
		if cmd.Name() == "eval" && len(args) > 3 && args[3] == fenceKey {
			attempted.Store(true)
		}
		return nil
	}})
	requestID := fmt.Sprintf("synthetic-token-fence-deadline-%d", user.Id)
	entry := LedgerEntry{UserId: user.Id, Delta: 17, Reason: LedgerReasonBillingPreConsume,
		ReferenceType: "relay", ReferenceId: requestID, RequestId: requestID, IdempotencyKey: "billing:preconsume:" + requestID}
	sourceTouched := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		if _, err := DebitQuotaTx(tx, entry, AccountPaid); err != nil {
			return err
		}
		sourceTouched = true
		if err := common.RDB.Do(t.Context(), "CLIENT", "PAUSE", 250, "ALL").Err(); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		return ApplyTokenQuotaDeltaTx(tx.WithContext(ctx), token.Id, token.Key, -17)
	})
	require.True(t, sourceTouched)
	require.True(t, attempted.Load(), "deadline must occur in the real Redis fence attempt")
	require.True(t, errors.Is(err, context.DeadlineExceeded), "expired cache budget must fail the transaction: %v", err)
	// A server may execute an already queued command after the caller's socket
	// deadline. Either outcome leaves SQL rolled back; a late fence is safe.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	require.NoError(t, common.RDB.Ping(ctx).Err())
	require.NoError(t, DB.First(&user, user.Id).Error)
	require.Equal(t, 1000, user.QuotaPaid)
	require.Equal(t, 1000, user.Quota)
	require.NoError(t, DB.First(&token, token.Id).Error)
	require.Equal(t, 1000, token.RemainQuota)
	require.Zero(t, token.UsedQuota)
	var count int64
	require.NoError(t, DB.Model(&BalanceLedgerOperation{}).Where("idempotency_key = ?", entry.IdempotencyKey).Count(&count).Error)
	require.Zero(t, count)
}
