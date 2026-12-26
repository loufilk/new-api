package model

import (
	"context"
	"fmt"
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
	// Replay reads the PostgreSQL queue directly, without a disk spool.
	f := speedInboxDatabaseFixture(t)
	speedBillingNativeRedisFixture(t, f)
	ctx, stream := t.Context(), common.SpeedBillingConfigSnapshot().Stream
	for _, name := range []string{"dead-a", "dead-b"} {
		payload, err := common.Marshal(f.event(name, 10))
		require.NoError(t, err)
		require.NoError(t, common.RDB.XAdd(ctx, &redis.XAddArgs{Stream: stream + ":dead", Values: map[string]any{"event": string(payload)}}).Err())
	}
	require.NoError(t, common.RDB.XAdd(ctx, &redis.XAddArgs{Stream: stream + ":dead", Values: map[string]any{"event": "not json"}}).Err())
	q := speedInbox{db: DB}
	event := f.event("review", 10)
	payload, err := common.Marshal(event)
	require.NoError(t, err)
	require.NoError(t, q.insert(ctx, event, payload))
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

func TestSpeedBillingReplayKeepsDeadLetterOnFailedAppend(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	ctx, stream := t.Context(), common.SpeedBillingConfigSnapshot().Stream
	payload, err := common.Marshal(f.event("dead", 100))
	require.NoError(t, err)
	id, err := common.RDB.XAdd(ctx, &redis.XAddArgs{Stream: stream + ":dead", Values: map[string]any{"event": payload}}).Result()
	require.NoError(t, err)
	require.NoError(t, common.RDB.Set(ctx, stream, "wrong-type", 0).Err())
	_, err = ReplayFailedSpeedBilling(ctx, 1)
	require.ErrorContains(t, err, "WRONGTYPE")
	require.ErrorContains(t, ReplaySpeedBillingDeadLetter(ctx, id), "WRONGTYPE")
	retained, err := common.RDB.XRange(ctx, stream+":dead", "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, retained, 1)
	assert.Equal(t, id, retained[0].ID)
	assert.Equal(t, string(payload), retained[0].Values["event"])
}

func TestSpeedBillingReplayPreservesUnsettledChargesAtCapacity(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	ctx, cfg := t.Context(), common.SpeedBillingConfigSnapshot()
	cfg.StreamMaxLen = 100
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	stop, err := StartSpeedBilling(ctx, false)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stop(context.Background())) })

	// Fill one page in each stream. No consumer is running, so every
	// original event must still be present after replay and a fresh enqueue.
	var expected []string
	for i := range 200 {
		stream := cfg.Stream
		if i >= 100 {
			stream += ":dead"
		}
		payload, err := common.Marshal(f.event(fmt.Sprintf("item-%d", i), 1))
		require.NoError(t, err)
		expected = append(expected, string(payload))
		require.NoError(t, common.RDB.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: map[string]any{"event": payload}}).Err())
	}
	result, err := ReplayFailedSpeedBilling(ctx, 100)
	require.NoError(t, err)
	assert.Equal(t, SpeedBillingReplayResult{Replayed: 100}, result)
	require.NoError(t, EnqueueSpeedBilling(ctx, f.event("new", 15)))
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, 985, user.Quota, "new arrivals settle directly while the stream is full")
	rows, err := common.RDB.XRange(ctx, cfg.Stream, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, rows, len(expected))
	for i, row := range rows {
		assert.Equal(t, expected[i], row.Values["event"])
	}
}

func TestSpeedBillingReplayMovesEachDeadLetterOnlyOnce(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	ctx, stream := t.Context(), common.SpeedBillingConfigSnapshot().Stream
	payload, err := common.Marshal(f.event("concurrent", 10))
	require.NoError(t, err)
	id, err := common.RDB.XAdd(ctx, &redis.XAddArgs{Stream: stream + ":dead", Values: map[string]any{"event": payload}}).Result()
	require.NoError(t, err)
	// A bulk reader validated this payload just before a single replay.
	require.NoError(t, ReplaySpeedBillingDeadLetter(ctx, id))
	moved, err := moveSpeedBillingDeadLetter(ctx, stream, id, string(payload))
	require.NoError(t, err)
	assert.False(t, moved)
	assert.EqualValues(t, 1, common.RDB.XLen(ctx, stream).Val())
	assert.Zero(t, common.RDB.XLen(ctx, stream+":dead").Val())
}

func TestSpeedBillingFullDeadStreamKeepsOriginalPending(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	ctx, cfg := t.Context(), common.SpeedBillingConfigSnapshot()
	cfg.StreamMaxLen = 1
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	payload, err := common.Marshal(f.event("previous", 10))
	require.NoError(t, err)
	id, err := common.RDB.XAdd(ctx, &redis.XAddArgs{Stream: cfg.Stream + ":dead", Values: map[string]any{"event": payload}}).Result()
	require.NoError(t, err)
	event := f.event("new", 20)
	pushSpeedEvent(t, event)
	require.NoError(t, common.RDB.XGroupCreate(ctx, cfg.Stream, cfg.Group, "0").Err())
	read, err := common.RDB.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: cfg.Group, Consumer: cfg.Consumer, Streams: []string{cfg.Stream, ">"}, Count: 1, Block: -1,
	}).Result()
	require.NoError(t, err)
	r := speedBillingRuntime{config: cfg}
	r.deadLetter(speedBillingTicket{id: read[0].Messages[0].ID, event: event}, context.DeadlineExceeded, cfg.MaxRetries)
	pending, err := common.RDB.XPending(ctx, cfg.Stream, cfg.Group).Result()
	require.NoError(t, err)
	assert.EqualValues(t, 1, pending.Count)
	assert.EqualValues(t, 1, common.RDB.XLen(ctx, cfg.Stream).Val())
	assert.EqualValues(t, 1, common.RDB.XLen(ctx, cfg.Stream+":dead").Val())
	require.NoError(t, ReplaySpeedBillingDeadLetter(ctx, id))
	assert.EqualValues(t, 2, common.RDB.XLen(ctx, cfg.Stream).Val())
}

func TestSpeedBillingSplitBatchSettlesSpendBeforeRefund(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	ctx, cfg := t.Context(), common.SpeedBillingConfigSnapshot()
	spend := f.event("job", 50)
	refund := spend
	refund.EventID, refund.Quota, refund.Adjustment = "refund:"+spend.RequestID, -50, true
	bad := f.event("other", -10)
	bad.Adjustment = true
	r := speedBillingRuntime{config: cfg}
	var tickets []speedBillingTicket
	for _, event := range []SpeedBillingEvent{refund, spend, bad} {
		payload, err := common.Marshal(event)
		require.NoError(t, err)
		id, err := common.RDB.XAdd(ctx, &redis.XAddArgs{Stream: cfg.Stream, Values: map[string]any{"event": payload}}).Result()
		require.NoError(t, err)
		tickets = append(tickets, speedBillingTicket{id: id, event: event})
	}
	r.flush(tickets)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	assert.Equal(t, 1000, user.Quota)
	assert.EqualValues(t, 2, settledSpeedEvents(t, user.Id))
	dead, err := ListSpeedBillingDeadLetters(ctx, 10)
	require.NoError(t, err)
	require.Len(t, dead, 1)
	assert.Equal(t, bad.EventID, dead[0].Event.EventID)
}

// Run a real consumer after the transfer but before the next page read.
type replayConsumerHook struct {
	run     func()
	running bool
}

func (*replayConsumerHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (*replayConsumerHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (h *replayConsumerHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if !h.running && err == nil && (cmd.Name() == "evalsha" || cmd.Name() == "eval") && len(cmd.Args()) > 4 && cmd.Args()[3] == common.SpeedBillingConfigSnapshot().Stream+":dead" {
			h.running = true
			h.run()
			h.running = false
		}
		return err
	}
}

func TestSpeedBillingReplayStopsAtOriginalTail(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 1000, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	ctx := t.Context()
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.MaxRetries = 1
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	bad := f.event("already-under-review", -10)
	bad.Adjustment = true
	payload, err := common.Marshal(bad)
	require.NoError(t, err)
	require.NoError(t, common.RDB.XAdd(ctx, &redis.XAddArgs{Stream: cfg.Stream + ":dead", Values: map[string]any{"event": payload}}).Err())
	require.NoError(t, common.RDB.XGroupCreateMkStream(ctx, cfg.Stream, cfg.Group, "0").Err())
	r := speedBillingRuntime{config: cfg}
	attempts := 0
	common.RDB.AddHook(&replayConsumerHook{run: func() {
		read, readErr := common.RDB.XReadGroup(ctx, &redis.XReadGroupArgs{Group: cfg.Group, Consumer: cfg.Consumer, Streams: []string{cfg.Stream, ">"}, Count: 1, Block: -1}).Result()
		require.NoError(t, readErr)
		attempts++
		r.flush([]speedBillingTicket{{id: read[0].Messages[0].ID, event: bad}})
	}})
	result, err := ReplayFailedSpeedBilling(ctx, 3)
	require.NoError(t, err)
	assert.Equal(t, SpeedBillingReplayResult{Replayed: 1, Remaining: 1}, result)
	assert.Equal(t, 1, attempts)
	assert.Zero(t, settledSpeedEvents(t, f.user.Id))
}
