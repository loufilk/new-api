package middleware

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
)

// Only the global API IP window may use this store. Critical, per-user,
// verification and relay limits continue to share their original authority.
var apiLimitRedis *redis.Client
var apiLimitOverlapUntil time.Time

// InitAPIRateLimitRedis runs before route registration. All gateways serving
// the same ingress must share one socket. Never fall back to an empty window.
func InitAPIRateLimitRedis() error {
	socket := os.Getenv("GLOBAL_API_RATE_LIMIT_REDIS_SOCKET")
	overlap := os.Getenv("GLOBAL_API_RATE_LIMIT_OVERLAP_UNTIL")
	if socket == "" && overlap == "" {
		return nil
	}
	if !filepath.IsAbs(socket) || !common.RedisEnabled || common.RDB == nil || !common.GlobalApiRateLimitEnable {
		return errors.New("dedicated API limiter requires an absolute socket path, Redis and global API limiting")
	}
	var until time.Time
	if overlap != "" {
		var err error
		until, err = time.Parse(time.RFC3339, overlap)
		if err != nil {
			return errors.New("invalid API limiter overlap deadline")
		}
	}
	client := redis.NewClient(&redis.Options{
		Network: "unix", Addr: socket, Protocol: 2, DisableIdentity: true,
		PoolSize: 32, MaxActiveConns: 32, PoolTimeout: 250 * time.Millisecond,
		DialTimeout: 500 * time.Millisecond, DialerRetries: 1,
		ReadTimeout: 750 * time.Millisecond, WriteTimeout: 750 * time.Millisecond,
		// EVAL increments a counter. A timeout must never replay it.
		MaxRetries: -1, ContextTimeoutEnabled: true,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return errors.New("dedicated API rate limiter is unavailable")
	}
	apiLimitRedis, apiLimitOverlapUntil = client, until
	return nil
}

func CloseAPIRateLimitRedis() {
	if apiLimitRedis != nil {
		if err := apiLimitRedis.Close(); err != nil {
			common.SysError("failed to close API rate limiter")
		}
		apiLimitRedis = nil
		apiLimitOverlapUntil = time.Time{}
	}
}
