package model

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type pausePermissionPublish struct {
	match            string
	paused           atomic.Bool
	started, release chan struct{}
}

func (*pausePermissionPublish) DialHook(next redis.DialHook) redis.DialHook { return next }
func (*pausePermissionPublish) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (p *pausePermissionPublish) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "eval" && strings.Contains(fmt.Sprint(cmd.Args()[1]), p.match) && p.paused.CompareAndSwap(false, true) {
			close(p.started)
			select {
			case <-p.release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return next(ctx, cmd)
	}
}

func TestAuthCacheNativePublishReleasesRowBeforeRedis(t *testing.T) {
	for _, kind := range []string{"user", "token"} {
		t.Run(kind, func(t *testing.T) {
			nativeAuthCacheFixture(t)
			user := nativeAuthUser(t, "enterprise")
			token := nativeAuthToken(t, user)
			gate := &pausePermissionPublish{started: make(chan struct{}), release: make(chan struct{}), match: "ARGV[14] == '1'"}
			read := func() error { _, err := GetUserCache(user.Id); return err }
			_, floor := userPermissionKeys(user.Id)
			if kind == "token" {
				gate.match = "ARGV[20] == '1'"
				_, floor = tokenPermissionKeys(token.Key)
				read = func() error { _, err := GetTokenByKey(token.Key, false); return err }
			}
			require.NoError(t, common.RDB.Del(t.Context(), floor).Err())
			common.RDB.AddHook(gate)
			done := make(chan error, 1)
			go func() { done <- read() }()
			select {
			case <-gate.started:
			case <-time.After(3 * time.Second):
				t.Fatal("recovery did not reach publication")
			}
			err := DB.Transaction(func(tx *gorm.DB) error {
				if err := tx.Exec("SET LOCAL lock_timeout = '350ms'").Error; err != nil {
					return err
				}
				if kind == "user" {
					return updateUserGroupTx(tx, user.Id, "default")
				}
				if err := advanceTokenPermissionRevisionTx(tx, token.Id); err != nil {
					return err
				}
				return tx.Model(&Token{}).Where("id = ?", token.Id).Update("status", common.TokenStatusDisabled).Error
			})
			close(gate.release)
			readErr := <-done
			require.NoError(t, err)
			require.ErrorIs(t, readErr, ErrPermissionCacheStale)
			if kind == "user" {
				got, err := GetUserCache(user.Id)
				require.NoError(t, err)
				require.Equal(t, "default", got.Group)
			} else {
				got, err := GetTokenByKey(token.Key, false)
				require.NoError(t, err)
				require.Equal(t, common.TokenStatusDisabled, got.Status)
			}
		})
	}
}
