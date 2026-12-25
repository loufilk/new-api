package model

import (
	"context"
	"io"
	"net"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// postgresLink forwards one loopback port to the test database so a test can
// cut the connection the way a database restart does.
type postgresLink struct {
	addr, target string
	mu           sync.Mutex
	listener     net.Listener
	conns        []net.Conn
}

func (l *postgresLink) up(t *testing.T) {
	t.Helper()
	listener, err := net.Listen("tcp", l.addr)
	require.NoError(t, err)
	l.mu.Lock()
	l.listener, l.addr = listener, listener.Addr().String()
	l.mu.Unlock()
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", l.target)
			if err != nil {
				_ = client.Close()
				continue
			}
			l.mu.Lock()
			l.conns = append(l.conns, client, server)
			l.mu.Unlock()
			go func() { _, _ = io.Copy(server, client); _ = server.Close() }()
			go func() { _, _ = io.Copy(client, server); _ = client.Close() }()
		}
	}()
}

func (l *postgresLink) down() {
	l.mu.Lock()
	defer l.mu.Unlock()
	_ = l.listener.Close()
	for _, conn := range l.conns {
		_ = conn.Close()
	}
	l.conns = nil
}

func startSpeedConsumer(t *testing.T) {
	t.Helper()
	stop, err := StartSpeedBilling(context.Background(), true)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		require.NoError(t, stop(ctx))
	})
}

func pushSpeedEvent(t *testing.T, event SpeedBillingEvent) {
	t.Helper()
	payload, err := common.Marshal(event)
	require.NoError(t, err)
	require.NoError(t, common.RDB.XAdd(t.Context(), &redis.XAddArgs{Stream: common.SpeedBillingConfigSnapshot().Stream,
		Values: map[string]any{"event": string(payload)}}).Err())
}

func settledSpeedEvents(t *testing.T, userID int) int64 {
	t.Helper()
	var count int64
	require.NoError(t, DB.Model(&SpeedBillingReceipt{}).Where("user_id = ?", userID).Count(&count).Error)
	return count
}

func TestSpeedBillingDatabaseOutageKeepsEventsPending(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.ClaimInterval, cfg.ClaimMinIdle = 20*time.Millisecond, 20*time.Millisecond
	cfg.DBTimeout = 500 * time.Millisecond
	require.NoError(t, common.SetSpeedBillingConfig(cfg))

	dsn, err := url.Parse(os.Getenv("TEST_MODEL_POSTGRES_DSN"))
	require.NoError(t, err)
	link := &postgresLink{addr: "127.0.0.1:0", target: dsn.Host}
	link.up(t)
	dsn.Host = link.addr
	linked, err := gorm.Open(postgres.Open(dsn.String()), &gorm.Config{Logger: DB.Logger})
	require.NoError(t, err)
	direct := DB
	DB = linked
	t.Cleanup(func() {
		DB = direct
		pool, poolErr := linked.DB()
		require.NoError(t, poolErr)
		require.NoError(t, pool.Close())
		link.down()
	})
	startSpeedConsumer(t)
	link.down()
	before := SpeedBillingStatus()
	for i := range 3 {
		pushSpeedEvent(t, f.event(string(rune('a'+i)), 10))
	}
	// More failures than the retry budget: the old behavior dead-lettered here.
	require.Eventually(t, func() bool {
		return SpeedBillingStatus().Failures-before.Failures > int64(cfg.MaxRetries)
	}, 20*time.Second, 10*time.Millisecond)
	assert.Zero(t, common.RDB.XLen(t.Context(), cfg.Stream+":dead").Val())
	link.up(t)
	require.Eventually(t, func() bool { return common.RDB.XLen(t.Context(), cfg.Stream).Val() == 0 }, 20*time.Second, 10*time.Millisecond)
	assert.Zero(t, common.RDB.XLen(t.Context(), cfg.Stream+":dead").Val())
	assert.EqualValues(t, 3, settledSpeedEvents(t, f.user.Id))
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, 970, user.Quota)
}

func TestSpeedBillingBadEventDoesNotBlockValidCharges(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	refund := f.event("refund-without-charge", -10)
	refund.Adjustment = true
	pushSpeedEvent(t, f.event("first", 30))
	pushSpeedEvent(t, refund)
	pushSpeedEvent(t, f.event("second", 40))
	startSpeedConsumer(t)
	stream := common.SpeedBillingConfigSnapshot().Stream
	require.Eventually(t, func() bool { return common.RDB.XLen(t.Context(), stream).Val() == 0 }, 10*time.Second, 10*time.Millisecond)
	assert.EqualValues(t, 1, common.RDB.XLen(t.Context(), stream+":dead").Val())
	assert.EqualValues(t, 2, settledSpeedEvents(t, f.user.Id))
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, 930, user.Quota)
}

func TestReplayFailedSpeedBillingCoversBothTransports(t *testing.T) {
	q, f := inboxFixture(t)
	speedBillingNativeRedisFixture(t, f)
	ctx, stream := t.Context(), common.SpeedBillingConfigSnapshot().Stream
	for _, name := range []string{"dead-a", "dead-b"} {
		payload, err := common.Marshal(f.event(name, 10))
		require.NoError(t, err)
		require.NoError(t, common.RDB.XAdd(ctx, &redis.XAddArgs{Stream: stream + ":dead", Values: map[string]any{"event": string(payload)}}).Err())
	}
	require.NoError(t, common.RDB.XAdd(ctx, &redis.XAddArgs{Stream: stream + ":dead", Values: map[string]any{"event": "not json"}}).Err())
	require.NoError(t, q.accept(f.event("review", 10)))
	require.NoError(t, DB.Exec("UPDATE speed_billing_inbox SET state='review',attempts=6 WHERE user_id=?", f.user.Id).Error)

	failures, err := CountFailedSpeedBilling(ctx)
	require.NoError(t, err)
	assert.Equal(t, SpeedBillingFailures{DeadLetters: 3, InboxReview: 1, Total: 4}, failures)
	result, err := ReplayFailedSpeedBilling(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, SpeedBillingReplayResult{Replayed: 1, Remaining: 3}, result, "the limit bounds one call")
	result, err = ReplayFailedSpeedBilling(ctx, 1000)
	require.NoError(t, err)
	assert.Equal(t, SpeedBillingReplayResult{Replayed: 2, Skipped: 1, Remaining: 1}, result, "an unreadable payload is kept for inspection")
	assert.EqualValues(t, 2, common.RDB.XLen(ctx, stream).Val())
	var row struct {
		State    string
		Attempts int
	}
	require.NoError(t, DB.Raw("SELECT state, attempts FROM speed_billing_inbox WHERE user_id=?", f.user.Id).Scan(&row).Error)
	assert.Equal(t, "pending", row.State)
	assert.Zero(t, row.Attempts)
}
