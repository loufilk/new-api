package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/QuantumNous/new-api/common"
)

const logExportLockTTL = time.Minute

const logExportLockRenewScript = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('PEXPIRE', KEYS[1], ARGV[2])
end
return 0`

const logExportLockReleaseScript = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
  return redis.call('DEL', KEYS[1])
end
return 0`

// logExportLocks holds the running exports when Redis is disabled.
var logExportLocks sync.Map

// AcquireLogExportLock reserves the one log export a user may run at a time.
// With Redis the reservation spans all nodes and lapses within a minute if
// this node dies. ok is false while another export of the user is running;
// otherwise release must be called when the export ends.
func AcquireLogExportLock(userId int) (release func(), ok bool, err error) {
	if !common.RedisEnabled {
		if _, running := logExportLocks.LoadOrStore(userId, struct{}{}); running {
			return nil, false, nil
		}
		var once sync.Once
		return func() { once.Do(func() { logExportLocks.Delete(userId) }) }, true, nil
	}

	// Capture the client that owns this lease. A later global client replacement
	// must not redirect renewal or release into another Redis database.
	client := common.RDB
	ctx := context.Background()
	key := fmt.Sprintf("log_export:%d", userId)
	owner := common.GetRandomString(16)
	acquired, err := client.SetNX(ctx, key, owner, logExportLockTTL).Result()
	if err != nil || !acquired {
		return nil, false, err
	}

	ticker := time.NewTicker(logExportLockTTL / 3)
	lease := startLogExportLease(ticker.C, ticker.Stop,
		func(ctx context.Context) {
			client.Eval(ctx, logExportLockRenewScript, []string{key}, owner, logExportLockTTL.Milliseconds())
		},
		func(ctx context.Context) error {
			return client.Eval(ctx, logExportLockReleaseScript, []string{key}, owner).Err()
		},
		logExportReleaseIOBounded(client.Options()), logExportLockTTL/3)
	var releaseOnce sync.Once
	return func() {
		releaseOnce.Do(func() {
			if lease.release() != logExportReleaseComplete {
				// No key, user, owner, Redis URL or provider error is logged. On an
				// unknown outcome the existing lease TTL remains authoritative.
				common.SysError("log export lease cleanup not confirmed; retain lease TTL")
			}
		})
	}, true, nil
}

// logExportReleaseIOBounded inspects the normalized client.Options() values
// for the standard go-redis transport. Its reader and writer skip setting
// even a context deadline for negative socket timeouts. In go-redis v9.23.0,
// raw -2 normalizes to -1 (skip setting deadlines); raw -1 normalizes to zero
// (no fixed socket timeout but an enabled context deadline still applies).
// This check does not provide a bound for an arbitrary custom hook or dialer
// that ignores context. Unsupported socket settings do not change acquisition
// or owner semantics; after stopping renewal, cleanup leaves the TTL alone.
func logExportReleaseIOBounded(opt *redis.Options) bool {
	if opt == nil || opt.ReadTimeout < 0 || opt.WriteTimeout < 0 {
		return false
	}
	if opt.ContextTimeoutEnabled {
		return true
	}
	limit := logExportLockTTL / 3
	return opt.ReadTimeout > 0 && opt.ReadTimeout <= limit &&
		opt.WriteTimeout > 0 && opt.WriteTimeout <= limit
}

type logExportReleaseResult uint8

const (
	logExportReleaseComplete logExportReleaseResult = iota
	logExportReleaseJoinTimedOut
	logExportReleaseUnboundedClient
	logExportReleaseUnknown
)

// logExportLease owns the existing single renewal goroutine, not Redis itself.
// A timed-out join is never described as a completed drain. This bounded
// compatibility release cannot authorize a process to close shared resources.
// A late in-flight renewal may still extend the original TTL once; stop prevents
// starting another cycle, and no uncertain lease is forcibly deleted or reused.
type logExportLease struct {
	stop      chan struct{}
	done      chan struct{}
	cancel    context.CancelFunc
	once      sync.Once
	result    logExportReleaseResult
	releaseFn func(context.Context) error
	boundedIO bool
	grace     time.Duration
}

func startLogExportLease(ticks <-chan time.Time, stopTicker func(), renew func(context.Context), release func(context.Context) error, boundedIO bool, grace time.Duration) *logExportLease {
	ctx, cancel := context.WithCancel(context.Background())
	lease := &logExportLease{stop: make(chan struct{}), done: make(chan struct{}), cancel: cancel, releaseFn: release, boundedIO: boundedIO, grace: grace}
	go func() {
		defer close(lease.done)
		defer stopTicker()
		for {
			select {
			case <-lease.stop:
				return
			case _, open := <-ticks:
				if !open {
					return
				}
				// Prefer stop over a tick already queued at release. A renewal
				// already past this check remains owned until it returns.
				select {
				case <-lease.stop:
					return
				default:
				}
				opCtx, opCancel := context.WithTimeout(ctx, grace)
				renew(opCtx)
				opCancel()
			}
		}
	}()
	return lease
}

func (l *logExportLease) release() logExportReleaseResult {
	l.once.Do(func() {
		close(l.stop)
		l.cancel()
		timer := time.NewTimer(l.grace)
		defer timer.Stop()
		select {
		case <-l.done:
		case <-timer.C:
			l.result = logExportReleaseJoinTimedOut
			return // No DEL while the renewal outcome is unknown.
		}
		if !l.boundedIO {
			l.result = logExportReleaseUnboundedClient
			return // Custom unbounded client: keep its original TTL.
		}
		// Fresh cleanup context: the stopped renewal context is canceled.
		// The application invokes the compare-owner DEL operation once; the
		// Redis client may perform its own configured transport retries.
		ctx, cancel := context.WithTimeout(context.Background(), l.grace)
		defer cancel()
		if err := l.releaseFn(ctx); err != nil {
			l.result = logExportReleaseUnknown
			return // Compare-owner DEL outcome unknown; no application retry.
		}
		l.result = logExportReleaseComplete
	})
	return l.result
}
