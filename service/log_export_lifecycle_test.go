package service

// Source-only regressions. Do not run this package without the separately
// verified disposable PG18.6 fixture: service.TestMain initializes a database
// before -run filtering. These callbacks are in-memory lifecycle probes, not
// evidence of real Redis I/O, authentication, or process shutdown validation.

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func awaitExportSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(time.Second):
		t.Fatal("lifecycle did not make progress")
	}
}

func TestLogExportReleaseJoinsRenewalBeforeDelete(t *testing.T) {
	ticks := make(chan time.Time, 1)
	entered, canceled, finishRenewal := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var finishOnce sync.Once
	finish := func() { finishOnce.Do(func() { close(finishRenewal) }) }
	t.Cleanup(finish)
	var calls atomic.Int32
	var stopped atomic.Bool
	lease := startLogExportLease(ticks, func() { stopped.Store(true) }, func(ctx context.Context) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-finishRenewal
	}, func(ctx context.Context) error {
		if !stopped.Load() {
			t.Error("DEL before renewal completed")
		}
		if ctx.Err() != nil {
			t.Error("cleanup reused canceled renewal context")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("cleanup has no deadline")
		}
		calls.Add(1)
		return nil
	}, true, time.Second)
	ticks <- time.Now()
	awaitExportSignal(t, entered)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		if got := lease.release(); got != logExportReleaseComplete {
			t.Errorf("release=%v", got)
		}
	}()
	awaitExportSignal(t, canceled)
	select {
	case <-finished:
		t.Fatal("release did not join renewal")
	default:
	}
	if calls.Load() != 0 {
		t.Fatal("DEL before renewal returned")
	}
	finish()
	awaitExportSignal(t, finished)
	if got := lease.release(); got != logExportReleaseComplete {
		t.Fatalf("repeat=%v", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("DEL count=%d", calls.Load())
	}
}

func TestLogExportReleaseTimeoutRetainsTTL(t *testing.T) {
	ticks := make(chan time.Time, 1)
	entered, finish := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	lease := startLogExportLease(ticks, func() {}, func(context.Context) { close(entered); <-finish }, func(context.Context) error { calls.Add(1); return nil }, true, 20*time.Millisecond)
	ticks <- time.Now()
	awaitExportSignal(t, entered)
	if got := lease.release(); got != logExportReleaseJoinTimedOut {
		t.Errorf("release=%v", got)
	}
	if calls.Load() != 0 {
		t.Error("unknown renewal must not be deleted")
	}
	close(finish)
	awaitExportSignal(t, lease.done)
	if got := lease.release(); got != logExportReleaseJoinTimedOut {
		t.Errorf("unknown changed on repeat: %v", got)
	}
	if calls.Load() != 0 {
		t.Error("late renewal completion caused release replay")
	}
}

func TestLogExportReleaseUnknownDoesNotRetry(t *testing.T) {
	var calls atomic.Int32
	lease := startLogExportLease(make(chan time.Time), func() {}, func(context.Context) { t.Error("unexpected renew") }, func(context.Context) error { calls.Add(1); return errors.New("synthetic uncertain result") }, true, time.Second)
	for i := 0; i < 3; i++ {
		if got := lease.release(); got != logExportReleaseUnknown {
			t.Errorf("release=%v", got)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("uncertain DEL repeated %d times", calls.Load())
	}
}

func TestLogExportReleaseUnboundedCustomClientRetainsTTL(t *testing.T) {
	var calls atomic.Int32
	lease := startLogExportLease(make(chan time.Time), func() {}, func(context.Context) {}, func(context.Context) error { calls.Add(1); return nil }, false, time.Second)
	if got := lease.release(); got != logExportReleaseUnboundedClient {
		t.Fatalf("release=%v", got)
	}
	if calls.Load() != 0 {
		t.Fatal("unbounded custom client issued DEL")
	}
	awaitExportSignal(t, lease.done)
}

func TestLogExportConcurrentReleaseOnce(t *testing.T) {
	var calls atomic.Int32
	lease := startLogExportLease(make(chan time.Time), func() {}, func(context.Context) {}, func(context.Context) error { calls.Add(1); return nil }, true, time.Second)
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := lease.release(); got != logExportReleaseComplete {
				t.Errorf("release=%v", got)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("DEL count=%d", calls.Load())
	}
}

func TestLogExportMemoryOldReleaseCannotDeleteNewOwner(t *testing.T) {
	old := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = old })
	const id = 765432101
	release, ok, err := AcquireLogExportLock(id)
	if err != nil || !ok {
		t.Fatalf("first acquisition=%v %v", ok, err)
	}
	release()
	next, ok, err := AcquireLogExportLock(id)
	if err != nil || !ok {
		t.Fatalf("second acquisition=%v %v", ok, err)
	}
	defer next()
	release()
	unexpected, ok, err := AcquireLogExportLock(id)
	if ok {
		unexpected()
	}
	if err != nil || ok {
		t.Fatalf("old release removed new owner: %v %v", ok, err)
	}
}

func TestLogExportCleanupSocketBounds(t *testing.T) {
	if logExportReleaseIOBounded(nil) {
		t.Fatal("missing client options cannot prove a socket deadline")
	}
	cases := []struct {
		name string
		opt  redis.Options
		want bool
	}{
		{"application-context", redis.Options{ContextTimeoutEnabled: true}, true},
		{"standard-programmatic", redis.Options{}, true},
		{"context-without-fixed-socket-timeout", redis.Options{ContextTimeoutEnabled: true, ReadTimeout: -1, WriteTimeout: -1}, true},
		{"context-cannot-bound-skipped-read-deadline", redis.Options{ContextTimeoutEnabled: true, ReadTimeout: -2, WriteTimeout: time.Second}, false},
		{"context-cannot-bound-skipped-write-deadline", redis.Options{ContextTimeoutEnabled: true, ReadTimeout: time.Second, WriteTimeout: -2}, false},
		{"no-context-no-read-bound", redis.Options{ReadTimeout: -1, WriteTimeout: time.Second}, false},
		{"no-context-no-write-bound", redis.Options{ReadTimeout: time.Second, WriteTimeout: -1}, false},
		{"no-context-long-socket", redis.Options{ReadTimeout: time.Minute, WriteTimeout: time.Second}, false},
		{"context-bounds-long-socket", redis.Options{ContextTimeoutEnabled: true, ReadTimeout: time.Minute, WriteTimeout: time.Minute}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := redis.NewClient(&tc.opt)
			defer client.Close()
			// NewClient normalizes sentinel values without requiring a network request.
			normalized := client.Options()
			if got := logExportReleaseIOBounded(normalized); got != tc.want {
				t.Errorf("bounded=%v want %v (normalized read=%v write=%v)", got, tc.want, normalized.ReadTimeout, normalized.WriteTimeout)
			}
		})
	}
}

// These simulator cases must also be followed by the separate real Redis 8.8.0
// isolation regression; miniredis cannot validate socket-timeout behavior.
func TestLogExportRedisReleaseKeepsAcquisitionClient(t *testing.T) {
	firstServer, secondServer := miniredis.RunT(t), miniredis.RunT(t)
	first := redis.NewClient(&redis.Options{Addr: firstServer.Addr(), ContextTimeoutEnabled: true})
	second := redis.NewClient(&redis.Options{Addr: secondServer.Addr(), ContextTimeoutEnabled: true})
	defer first.Close()
	defer second.Close()
	oldEnabled, oldClient := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = true, first
	t.Cleanup(func() { common.RedisEnabled, common.RDB = oldEnabled, oldClient })
	const id = 765432102
	const key = "log_export:765432102"
	release, ok, err := AcquireLogExportLock(id)
	if err != nil || !ok {
		t.Fatalf("acquire=%v %v", ok, err)
	}
	defer release()
	secondServer.Set(key, "synthetic-new-owner")
	common.RDB = second
	release()
	if firstServer.Exists(key) {
		t.Error("original lease not released")
	}
	value, err := secondServer.Get(key)
	if err != nil || value != "synthetic-new-owner" {
		t.Error("cleanup touched replacement client")
	}
}

func TestLogExportRedisOldOwnerCannotReleaseReplacement(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), ContextTimeoutEnabled: true})
	defer client.Close()
	oldEnabled, oldClient := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = true, client
	t.Cleanup(func() { common.RedisEnabled, common.RDB = oldEnabled, oldClient })
	const key = "log_export:765432103"
	release, ok, err := AcquireLogExportLock(765432103)
	if err != nil || !ok {
		t.Fatalf("acquire=%v %v", ok, err)
	}
	defer release()
	server.Set(key, "synthetic-next-generation")
	release()
	release()
	value, err := server.Get(key)
	if err != nil || value != "synthetic-next-generation" {
		t.Error("old owner deleted replacement")
	}
}

func TestLogExportRedisNoSocketDeadlineLeavesOriginalTTL(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), ContextTimeoutEnabled: true, ReadTimeout: -2})
	defer client.Close()
	oldEnabled, oldClient := common.RedisEnabled, common.RDB
	common.RedisEnabled, common.RDB = true, client
	t.Cleanup(func() { common.RedisEnabled, common.RDB = oldEnabled, oldClient })
	const id = 765432104
	const key = "log_export:765432104"
	release, ok, err := AcquireLogExportLock(id)
	if err != nil || !ok {
		t.Fatalf("unchanged acquire=%v %v", ok, err)
	}
	defer release()
	owner, err := server.Get(key)
	if err != nil || owner == "" {
		t.Fatal("expected original owner")
	}
	release()
	if got, err := server.Get(key); err != nil || got != owner {
		t.Fatal("unbounded cleanup changed original owner")
	}
	if got := server.TTL(key); got != logExportLockTTL {
		t.Fatalf("original TTL=%v want %v", got, logExportLockTTL)
	}
	server.FastForward(logExportLockTTL)
	if server.Exists(key) {
		t.Fatal("lease did not expire by TTL")
	}
}
