package model

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Concurrent producers must preserve outstanding events and settle overflow
// directly. Restart the consumer to finish the events admitted to the stream.
func TestSpeedBillingPendingCapacityPreservesAcceptedEvents(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.StreamMaxLen = 3
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	stop, err := StartSpeedBilling(ctx, false)
	require.NoError(t, err)
	defer func() { require.NoError(t, stop(context.Background())) }()
	const total = 12
	allowed := map[string]bool{}
	errs := make(chan error, total)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i := range total {
		event := f.event(fmt.Sprintf("capacity-%d", i), 2)
		allowed[event.EventID] = true
		workers.Go(func() { <-start; errs <- EnqueueSpeedBilling(ctx, event) })
	}
	close(start)
	workers.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	entries, err := common.RDB.XRange(ctx, cfg.Stream, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, entries, int(cfg.StreamMaxLen))
	queued := map[string]bool{}
	for _, m := range entries {
		var event SpeedBillingEvent
		require.NoError(t, common.UnmarshalJsonStr(m.Values["event"].(string), &event))
		require.True(t, allowed[event.EventID])
		queued[event.EventID] = true
	}
	var ids []string
	receipts := DB.Model(&SpeedBillingReceipt{}).Where("user_id = ?", f.user.Id)
	require.NoError(t, receipts.Pluck("event_id", &ids).Error)
	require.Len(t, ids, total-len(entries))
	for _, id := range ids {
		require.True(t, allowed[id])
		require.False(t, queued[id])
	}
	require.NoError(t, stop(ctx))
	stop, err = StartSpeedBilling(ctx, true)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return common.RDB.XLen(ctx, cfg.Stream).Val() == 0 }, 3*time.Second, 10*time.Millisecond)
	var count int64
	require.NoError(t, receipts.Count(&count).Error)
	require.EqualValues(t, total, count)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	require.Equal(t, 100-2*total, user.Quota)
	var token Token
	require.NoError(t, DB.First(&token, f.key.Id).Error)
	require.Equal(t, 10000-2*total, token.RemainQuota)
}

func TestSpeedBillingDeadLetterCapacityKeepsSourceUntilAccepted(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.StreamMaxLen = 1
	require.NoError(t, common.SetSpeedBillingConfig(cfg))
	ctx := t.Context()
	client := common.RDB
	require.NoError(t, client.XGroupCreateMkStream(ctx, cfg.Stream, cfg.Group, "0").Err())
	add := func(stream string, e SpeedBillingEvent) string {
		body, err := common.Marshal(e)
		require.NoError(t, err)
		id, err := client.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: map[string]any{"event": string(body)}}).Result()
		require.NoError(t, err)
		return id
	}
	active, failed := f.event("in-flight", 2), f.event("quarantined", 3)
	incoming := add(cfg.Stream, active)
	dead := add(cfg.Stream+":dead", failed)
	_, err := client.XReadGroup(ctx, &redis.XReadGroupArgs{Group: cfg.Group, Consumer: cfg.Consumer, Streams: []string{cfg.Stream, ">"}, Count: 1, Block: -1}).Result()
	require.NoError(t, err)
	runtime := speedBillingRuntime{config: cfg}
	ticket := speedBillingTicket{id: incoming, event: active}
	runtime.deadLetter(ticket, errors.New("test worker error"), cfg.MaxRetries)
	require.EqualValues(t, 1, client.XPending(ctx, cfg.Stream, cfg.Group).Val().Count)
	require.EqualValues(t, 1, client.XLen(ctx, cfg.Stream+":dead").Val())
	require.Error(t, ReplaySpeedBillingDeadLetter(ctx, dead))
	require.EqualValues(t, 1, client.XLen(ctx, cfg.Stream).Val())
	require.Len(t, client.XRange(ctx, cfg.Stream+":dead", dead, dead).Val(), 1)
	_, err = SettleSpeedBillingBatch(ctx, []SpeedBillingEvent{active})
	require.NoError(t, err)
	runtime.acknowledge([]speedBillingTicket{ticket})
	require.NoError(t, ReplaySpeedBillingDeadLetter(ctx, dead))
	rows := client.XRange(ctx, cfg.Stream, "-", "+").Val()
	require.Len(t, rows, 1)
	var replayed SpeedBillingEvent
	require.NoError(t, common.UnmarshalJsonStr(rows[0].Values["event"].(string), &replayed))
	require.Equal(t, failed.EventID, replayed.EventID)
	_, err = SettleSpeedBillingBatch(ctx, []SpeedBillingEvent{replayed})
	require.NoError(t, err)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	require.Equal(t, 95, user.Quota)
}

func deliverSpeedBillingFixture(t testing.TB, cfg common.SpeedBillingConfig, events []SpeedBillingEvent) []speedBillingTicket {
	t.Helper()
	ctx := t.Context()
	pipe := common.RDB.Pipeline()
	for _, e := range events {
		blob, err := common.Marshal(e)
		require.NoError(t, err)
		pipe.XAdd(ctx, &redis.XAddArgs{Stream: cfg.Stream, Values: map[string]any{"event": blob}})
	}
	_, err := pipe.Exec(ctx)
	require.NoError(t, err)
	streams, err := common.RDB.XReadGroup(ctx, &redis.XReadGroupArgs{Group: cfg.Group, Consumer: cfg.Consumer, Streams: []string{cfg.Stream, ">"}, Count: int64(len(events)), Block: -1}).Result()
	require.NoError(t, err)
	require.Len(t, streams, 1)
	require.Len(t, streams[0].Messages, len(events))
	tickets := make([]speedBillingTicket, len(events))
	for i, msg := range streams[0].Messages {
		tickets[i] = speedBillingTicket{id: msg.ID, event: events[i]}
	}
	return tickets
}

func TestSpeedBillingRetryBudgetIsPerDelivery(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.MaxRetries = 3
	require.NoError(t, common.RDB.XGroupCreateMkStream(t.Context(), cfg.Stream, cfg.Group, "0").Err())
	invalid, fresh := f.event("unmatched-refund", -3), f.event("fresh", 7)
	invalid.Adjustment = true
	tickets := deliverSpeedBillingFixture(t, cfg, []SpeedBillingEvent{invalid, fresh})
	require.NoError(t, common.RDB.HSet(t.Context(), cfg.Stream+":retries", tickets[0].id, 2).Err())
	runtime := speedBillingRuntime{config: cfg}
	runtime.flush(tickets)
	letters, err := ListSpeedBillingDeadLetters(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, letters, 1)
	require.Equal(t, invalid.EventID, letters[0].Event.EventID)
	require.Equal(t, "3", letters[0].Attempts)
	var receipt SpeedBillingReceipt
	require.NoError(t, DB.Where("event_id = ?", fresh.EventID).Take(&receipt).Error)
	require.Equal(t, 7, receipt.Quota)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	require.Equal(t, 93, user.Quota)
	require.Zero(t, common.RDB.XPending(t.Context(), cfg.Stream, cfg.Group).Val().Count)
}

// Time only the terminal worker path. Setup and checks run outside the timer.
func BenchmarkSpeedBillingRedisWorkerFailure(b *testing.B) {
	f := newSpeedBillingPostgresFixture(b, 100, 0, 0)
	speedBillingNativeRedisFixture(b, f)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.DBTimeout = time.Nanosecond
	cfg.MaxRetries = 1
	require.NoError(b, common.RDB.XGroupCreateMkStream(b.Context(), cfg.Stream, cfg.Group, "0").Err())
	runtime := speedBillingRuntime{config: cfg}
	for _, size := range []int{1, 256} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				events := make([]SpeedBillingEvent, size)
				for n := range size {
					events[n] = f.event(fmt.Sprintf("delayed-%d-%d", i, n), 1)
				}
				tickets := deliverSpeedBillingFixture(b, cfg, events)
				b.StartTimer()
				runtime.flush(tickets)
				b.StopTimer()
				dead := common.RDB.XRange(b.Context(), cfg.Stream+":dead", "-", "+").Val()
				require.Len(b, dead, size)
				for n, record := range dead {
					require.Equal(b, tickets[n].id, record.Values["source_id"])
				}
				require.Zero(b, common.RDB.XPending(b.Context(), cfg.Stream, cfg.Group).Val().Count)
				require.NoError(b, common.RDB.Del(b.Context(), cfg.Stream+":dead").Err())
			}
		})
	}
}

func BenchmarkSpeedBillingRedisPublish(b *testing.B) {
	f := newSpeedBillingPostgresFixture(b, 100, 0, 0)
	speedBillingNativeRedisFixture(b, f)
	cfg := common.SpeedBillingConfigSnapshot()
	payload, err := common.Marshal(f.event("publish", 1))
	require.NoError(b, err)
	for _, capped := range []bool{false, true} {
		b.Run(fmt.Sprintf("bounded_%t", capped), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				// A publish microbenchmark does not run a payment consumer.
				for range 128 {
					var err error
					if capped {
						err = appendSpeedBillingRecord.Run(b.Context(), common.RDB, []string{cfg.Stream}, cfg.StreamMaxLen, "event", payload).Err()
					} else {
						err = common.RDB.XAdd(b.Context(), &redis.XAddArgs{Stream: cfg.Stream, MaxLen: cfg.StreamMaxLen, Approx: true, Values: map[string]any{"event": payload}}).Err()
					}
					if err != nil {
						b.Fatal(err)
					}
				}
			}
			b.StopTimer()
			expected := int64(b.N) * 128
			require.Equal(b, expected, common.RDB.XLen(b.Context(), cfg.Stream).Val())
			require.NoError(b, common.RDB.Del(b.Context(), cfg.Stream).Err())
		})
	}
}

func TestSpeedBillingDeadLetterCapacityAcknowledgesOnlyStoredDeliveries(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.StreamMaxLen = 2
	cfg.MaxRetries = 1
	cfg.DBTimeout = time.Nanosecond
	ctx := t.Context()
	require.NoError(t, common.RDB.XGroupCreateMkStream(ctx, cfg.Stream, cfg.Group, "0").Err())
	// All three came from a queue created before the operator lowered its limit.
	tickets := deliverSpeedBillingFixture(t, cfg, []SpeedBillingEvent{f.event("a", 1), f.event("b", 2), f.event("c", 3)})
	runtime := speedBillingRuntime{config: cfg}
	runtime.flush(tickets)
	rows, err := common.RDB.XRange(ctx, cfg.Stream+":dead", "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, rows, 2)
	for i, row := range rows {
		require.Equal(t, tickets[i].id, row.Values["source_id"])
	}
	live, err := common.RDB.XRange(ctx, cfg.Stream, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, live, 1)
	require.Equal(t, tickets[2].id, live[0].ID)
	pending, err := common.RDB.XPending(ctx, cfg.Stream, cfg.Group).Result()
	require.NoError(t, err)
	require.EqualValues(t, 1, pending.Count)
	require.Equal(t, tickets[2].id, pending.Lower)
	require.True(t, common.RDB.HExists(ctx, cfg.Stream+":retries", tickets[2].id).Val())
}

// Each operation commits 128 independent charges for one hot account while its
// Redis stream is full. Verify the database receipts and both balances after timing.
func BenchmarkSpeedBillingDirectAtCapacity(b *testing.B) {
	for _, workers := range []int{1, 32, 128} {
		b.Run(fmt.Sprint(workers), func(b *testing.B) {
			f := newSpeedBillingPostgresFixture(b, 100000, 0, 0)
			speedBillingNativeRedisFixture(b, f)
			cfg := common.SpeedBillingConfigSnapshot()
			cfg.StreamMaxLen = 1
			require.NoError(b, common.SetSpeedBillingConfig(cfg))
			stop, err := StartSpeedBilling(b.Context(), false)
			require.NoError(b, err)
			defer func() { require.NoError(b, stop(context.Background())) }()
			require.NoError(b, EnqueueSpeedBilling(b.Context(), f.event("queued", 1)))
			benchmarkSpeedBillingCharges(b, f, workers, false)
		})
	}
}

// Compare caller-visible success to the time the complete set of receipts can
// be read in a separate SQL query, including versions with a volatile queue.
func BenchmarkSpeedBillingNoRedisReceipts(b *testing.B) {
	for _, workers := range []int{1, 128} {
		b.Run(fmt.Sprint(workers), func(b *testing.B) {
			f := newSpeedBillingPostgresFixture(b, 100000, 0, 0)
			cfg := common.SpeedBillingConfigSnapshot()
			cfg.FlushInterval = 100 * time.Millisecond
			require.NoError(b, common.SetSpeedBillingConfig(cfg))
			stop, err := StartSpeedBilling(b.Context(), true)
			require.NoError(b, err)
			defer func() { require.NoError(b, stop(context.Background())) }()
			benchmarkSpeedBillingCharges(b, f, workers, true)
		})
	}
}

func benchmarkSpeedBillingCharges(b *testing.B, f speedBillingFixture, workers int, measureReceiptTime bool) {
	before := speedBillingCounters.batchCount.Load()
	var ackTime, receiptTime time.Duration
	b.ReportAllocs()
	b.ResetTimer()
	for batch := 0; batch < b.N; batch++ {
		started := time.Now()
		var group sync.WaitGroup
		start := make(chan struct{})
		for w := range workers {
			group.Go(func() {
				<-start
				for i := w; i < 128; i += workers {
					event := f.event(fmt.Sprintf("direct-%d-%d", batch, i), 1)
					if err := EnqueueSpeedBilling(b.Context(), event); err != nil {
						b.Error(err)
						return
					}
				}
			})
		}
		close(start)
		group.Wait()
		if measureReceiptTime {
			ackTime += time.Since(started)
			waitSpeedBillingReceipts(b, f.user.Id, int64((batch+1)*128))
			receiptTime += time.Since(started)
		}
	}
	b.StopTimer()
	if measureReceiptTime {
		b.ReportMetric(float64(ackTime)/float64(time.Millisecond)/float64(b.N), "ack-ms/op")
		b.ReportMetric(float64(receiptTime)/float64(time.Millisecond)/float64(b.N), "receipt-ms/op")
	}
	n := 128 * b.N
	var count int64
	require.NoError(b, DB.Model(&SpeedBillingReceipt{}).Where("user_id = ?", f.user.Id).Count(&count).Error)
	require.EqualValues(b, n, count)
	var user User
	require.NoError(b, DB.First(&user, f.user.Id).Error)
	require.Equal(b, 100000-n, user.Quota)
	var token Token
	require.NoError(b, DB.First(&token, f.key.Id).Error)
	require.Equal(b, 10000-n, token.RemainQuota)
	b.ReportMetric(float64(speedBillingCounters.batchCount.Load()-before)/float64(b.N), "commits/op")
}

func waitSpeedBillingReceipts(b *testing.B, userID int, want int64) {
	b.Helper()
	ctx, cancel := context.WithTimeout(b.Context(), 6*time.Second)
	defer cancel()
	for {
		var count int64
		require.NoError(b, DB.WithContext(ctx).Model(&SpeedBillingReceipt{}).Where("user_id = ?", userID).Count(&count).Error)
		if count == want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestSpeedBillingDeadLetterOnlyCurrentConsumerCanMove(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	cfg := common.SpeedBillingConfigSnapshot()
	ctx := t.Context()
	client := common.RDB
	require.NoError(t, client.XGroupCreateMkStream(ctx, cfg.Stream, cfg.Group, "0").Err())
	ticket := deliverSpeedBillingFixture(t, cfg, []SpeedBillingEvent{f.event("claimed", 3)})[0]
	next := cfg
	next.Consumer = cfg.Consumer + "-next"
	claimed, err := client.XClaim(ctx, &redis.XClaimArgs{Stream: cfg.Stream, Group: cfg.Group, Consumer: next.Consumer, Messages: []string{ticket.id}}).Result()
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	old, current := speedBillingRuntime{config: cfg}, speedBillingRuntime{config: next}
	cause := errors.New("fixture rollback")
	pending, exhausted := old.classifyFailedDeliveries([]speedBillingTicket{ticket}, 1)
	require.Empty(t, pending)
	require.Empty(t, exhausted)
	require.False(t, client.HExists(ctx, cfg.Stream+":retries", ticket.id).Val())
	old.deadLetter(ticket, cause, cfg.MaxRetries)
	require.Zero(t, client.XLen(ctx, cfg.Stream+":dead").Val())
	require.EqualValues(t, 1, client.XPending(ctx, cfg.Stream, cfg.Group).Val().Count)
	current.deadLetter(ticket, cause, cfg.MaxRetries)
	current.deadLetter(ticket, cause, cfg.MaxRetries)
	require.EqualValues(t, 1, client.XLen(ctx, cfg.Stream+":dead").Val())
	require.Zero(t, client.XLen(ctx, cfg.Stream).Val())
	require.Zero(t, client.XPending(ctx, cfg.Stream, cfg.Group).Val().Count)

	// Older producers could trim an entry while it was pending. Preserve the
	// ID in the dead-letter stream even when a restart reads an empty payload.
	legacy := deliverSpeedBillingFixture(t, next, []SpeedBillingEvent{f.event("legacy-trim", 1)})[0]
	require.NoError(t, client.XDel(ctx, next.Stream, legacy.id).Err())
	current.dispatch(ctx, []redis.XMessage{{ID: legacy.id}})
	rows, err := client.XRange(ctx, next.Stream+":dead", "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, legacy.id, rows[1].Values["source_id"])
	require.Zero(t, client.XPending(ctx, next.Stream, next.Group).Val().Count)
}

func TestSpeedBillingConcurrentReplayMovesOneDelivery(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	cfg := common.SpeedBillingConfigSnapshot()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	blob, err := common.Marshal(f.event("replay-once", 3))
	require.NoError(t, err)
	id, err := common.RDB.XAdd(ctx, &redis.XAddArgs{Stream: cfg.Stream + ":dead", Values: map[string]any{"event": blob}}).Result()
	require.NoError(t, err)
	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	common.RDB.AddHook(tokenFenceCommandHook{before: func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "evalsha" {
			ready <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}})
	result := make(chan error, 2)
	for range 2 {
		go func() { result <- ReplaySpeedBillingDeadLetter(ctx, id) }()
	}
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	close(release)
	var successes int
	for range 2 {
		if <-result == nil {
			successes++
		}
	}
	require.Equal(t, 1, successes)
	require.Zero(t, common.RDB.XLen(ctx, cfg.Stream+":dead").Val())
	live, err := common.RDB.XRange(ctx, cfg.Stream, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, live, 1)
	require.Equal(t, string(blob), live[0].Values["event"])
}

func TestSpeedBillingUnmatchedRefundDoesNotQuarantineValidCharges(t *testing.T) {
	f := newSpeedBillingPostgresFixture(t, 100, 0, 0)
	speedBillingNativeRedisFixture(t, f)
	cfg := common.SpeedBillingConfigSnapshot()
	cfg.MaxRetries = 1
	require.NoError(t, common.RDB.XGroupCreateMkStream(t.Context(), cfg.Stream, cfg.Group, "0").Err())
	unmatched := f.event("no-original", -3)
	unmatched.Adjustment = true
	spend := f.event("service", 10)
	refund := spend
	refund.EventID, refund.Adjustment, refund.Quota = "refund:"+spend.RequestID, true, -2
	other := f.event("independent", 7)
	// The original can appear after the refund in one read. Preserve the
	// normal batch's spend-before-adjustment ordering across a rollback.
	alsoUnmatched := f.event("other-missing-original", -1)
	alsoUnmatched.Adjustment = true
	batch := []SpeedBillingEvent{unmatched, refund, other, spend, alsoUnmatched}
	result, err := SettleSpeedBillingBatch(t.Context(), batch)
	require.ErrorIs(t, err, ErrLedgerInvalidEntry)
	require.Zero(t, result.Applied)
	var count int64
	require.NoError(t, DB.Model(&SpeedBillingReceipt{}).Where("user_id = ?", f.user.Id).Count(&count).Error)
	require.Zero(t, count, "direct batch failure must roll back all receipts")
	tickets := deliverSpeedBillingFixture(t, cfg, batch)
	worker := speedBillingRuntime{config: cfg}
	worker.flush(tickets)
	letters, err := ListSpeedBillingDeadLetters(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, letters, 2)
	require.ElementsMatch(t, []string{unmatched.EventID, alsoUnmatched.EventID}, []string{letters[0].Event.EventID, letters[1].Event.EventID})
	for _, letter := range letters {
		require.Equal(t, "1", letter.Attempts)
	}
	var ids []string
	require.NoError(t, DB.Model(&SpeedBillingReceipt{}).Where("user_id = ?", f.user.Id).Pluck("event_id", &ids).Error)
	require.ElementsMatch(t, []string{spend.EventID, refund.EventID, other.EventID}, ids)
	var user User
	require.NoError(t, DB.First(&user, f.user.Id).Error)
	require.Equal(t, 85, user.Quota)
	var token Token
	require.NoError(t, DB.First(&token, f.key.Id).Error)
	require.Equal(t, 9985, token.RemainQuota)
	require.Zero(t, common.RDB.XPending(t.Context(), cfg.Stream, cfg.Group).Val().Count)
}
