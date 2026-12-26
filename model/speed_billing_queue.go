package model

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
)

type speedBillingTicket struct {
	id    string
	event SpeedBillingEvent
}

type speedBillingRuntime struct {
	config   common.SpeedBillingConfig
	consume  bool
	stopping atomic.Bool
	gate     sync.RWMutex
	cancel   context.CancelFunc
	done     chan struct{}
	queues   []chan speedBillingTicket
	inflight sync.Map
	wg       sync.WaitGroup
	inbox    *speedInbox
}

var activeSpeedBilling atomic.Pointer[speedBillingRuntime]

// StartSpeedBilling starts either a producer-only gateway or a consumer that
// also accepts requests. Consumers share one Redis group and retain a stable
// host identity across restarts so their own PEL is drained first.
func StartSpeedBilling(parent context.Context, consume bool) (func(context.Context) error, error) {
	if !common.SpeedBillingRuntimeEnabled() && (DB == nil || !DB.Migrator().HasTable(&SpeedBillingReceipt{})) {
		return func(context.Context) error { return nil }, nil
	}
	if DB == nil || !DB.Migrator().HasTable(&SpeedBillingReceipt{}) || !DB.Migrator().HasTable(&SpeedBillingUsageBucket{}) {
		return nil, errors.New("speed billing tables are missing; run the speed billing migration")
	}
	cfg := common.SpeedBillingConfigSnapshot()
	readerCtx, cancel := context.WithCancel(parent)
	r := &speedBillingRuntime{config: cfg, consume: consume, cancel: cancel, done: make(chan struct{})}
	inbox, err := openSpeedInbox(readerCtx, cfg, consume)
	if err != nil {
		cancel()
		return nil, err
	}
	r.inbox = inbox
	if !activeSpeedBilling.CompareAndSwap(nil, r) {
		inbox.close()
		cancel()
		return nil, errors.New("speed billing runtime is already running")
	}
	var firstRead []redis.XStream
	if consume && cfg.HotSwitchEnabled {
		var readyErr error
		if !common.RedisEnabled || common.RDB == nil {
			readyErr = errors.New("shared Redis is required")
		} else {
			// A node must prove its real consumer commands work before its
			// composition root can acknowledge the hot-switch capability. This
			// uses no ACL-management permission and does not discard PEL work.
			readyCtx, readyCancel := context.WithTimeout(readerCtx, min(5*time.Second, max(time.Second, 2*cfg.RedisTimeout)))
			readyErr = common.RDB.XGroupCreateMkStream(readyCtx, cfg.Stream, cfg.Group, "0").Err()
			if readyErr == nil || strings.Contains(readyErr.Error(), "BUSYGROUP") {
				firstRead, readyErr = common.RDB.XReadGroup(readyCtx, &redis.XReadGroupArgs{
					Group: cfg.Group, Consumer: cfg.Consumer, Streams: []string{cfg.Stream, "0"},
					Count: int64(cfg.BatchSize), Block: -1,
				}).Result()
				if errors.Is(readyErr, redis.Nil) {
					readyErr = nil
				}
			}
			readyCancel()
		}
		if readyErr != nil {
			// No worker goroutine has started. Unpublish this failed runtime so
			// a qualified retry can start, without claiming consumer readiness.
			r.gate.Lock()
			r.stopping.Store(true)
			cancel()
			activeSpeedBilling.CompareAndSwap(r, nil)
			close(r.done)
			r.gate.Unlock()
			return nil, fmt.Errorf("speed billing Redis consumer is not ready: %w", readyErr)
		}
	}
	if inbox != nil && inbox.worker {
		r.wg.Go(func() { inbox.recoverFiles(readerCtx) })
		for range 4 {
			r.wg.Go(func() { inbox.process(readerCtx) })
		}
	}
	if consume {
		for range cfg.Workers {
			queue := make(chan speedBillingTicket, max(cfg.BatchSize, cfg.LocalBuffer/cfg.Workers))
			r.queues = append(r.queues, queue)
			r.wg.Add(1)
			go func() {
				defer r.wg.Done()
				r.worker(queue)
			}()
		}
		r.wg.Add(1)
		go func() { defer r.wg.Done(); r.runRetention(readerCtx) }()
		go func() {
			if common.RedisEnabled && common.RDB != nil {
				r.readStream(readerCtx, firstRead)
			} else {
				<-readerCtx.Done()
			}
			r.gate.Lock()
			r.stopping.Store(true)
			for _, queue := range r.queues {
				close(queue)
			}
			r.gate.Unlock()
			r.wg.Wait()
			inbox.close()
			activeSpeedBilling.CompareAndSwap(r, nil)
			close(r.done)
		}()
	} else {
		go func() {
			<-readerCtx.Done()
			r.gate.Lock()
			r.stopping.Store(true)
			r.gate.Unlock()
			inbox.close()
			activeSpeedBilling.CompareAndSwap(r, nil)
			close(r.done)
		}()
	}
	return r.stop, nil
}

func (r *speedBillingRuntime) stop(ctx context.Context) error {
	r.gate.Lock()
	r.stopping.Store(true)
	r.cancel()
	r.gate.Unlock()
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("speed billing drain: %w", ctx.Err())
	}
}

// Every entry is unsettled until the consumer removes it. MAXLEN would
// discard unread or pending work. Refuse new writes at capacity so producers
// fall back to PostgreSQL and failed dead-letter writes stay pending.
var speedBillingAppend = redis.NewScript(`
if redis.call('XLEN', KEYS[1]) >= tonumber(ARGV[1]) then
  return redis.error_reply('ERR speed billing stream full')
end
return redis.call('XADD', KEYS[1], '*', unpack(ARGV, 2))`)

func (r *speedBillingRuntime) enqueueRedis(payload []byte) error {
	// Usage belongs to the request even after its client disconnected.
	ctx, cancel := context.WithTimeout(context.Background(), r.config.RedisTimeout)
	defer cancel()
	err := speedBillingAppend.Run(ctx, common.RDB, []string{r.config.Stream},
		r.config.StreamMaxLen, "event", payload).Err()
	if err == nil {
		speedBillingCounters.enqueued.Add(1)
	}
	return err
}

// EnqueueSpeedBilling never waits for a normal PostgreSQL settlement. Redis
// failures use one bounded synchronous transaction as the explicit fallback.
// With Redis disabled, a bounded in-process queue is used by combined nodes.
func EnqueueSpeedBilling(ctx context.Context, event SpeedBillingEvent) error {
	if err := event.normalize(); err != nil {
		return err
	}
	if err := trackBillingModeSpeedEvent(ctx, event); err != nil {
		return err
	}
	r := activeSpeedBilling.Load()
	if r == nil {
		// Persisted v3 tasks retain their accounting mode when new traffic
		// returns to strict billing. Their correction remains executable even
		// in a producer without an active speed runtime.
		speedBillingCounters.fallback.Add(1)
		fallbackCtx, cancel := context.WithTimeout(context.Background(), common.SpeedBillingConfigSnapshot().DBTimeout)
		defer cancel()
		_, err := SettleSpeedBillingBatch(fallbackCtx, []SpeedBillingEvent{event})
		if err != nil {
			RecordSpeedBillingLoss(event, err)
		}
		return err
	}
	r.gate.RLock()
	defer r.gate.RUnlock()
	if r.stopping.Load() {
		return ErrSpeedBillingUnavailable
	}
	if r.inbox != nil {
		if err := r.inbox.accept(event); err != nil {
			RecordSpeedBillingLoss(event, err)
			return err
		}
		speedBillingCounters.enqueued.Add(1)
		return nil
	}
	var payload []byte
	if common.RedisEnabled && common.RDB != nil {
		var err error
		payload, err = common.Marshal(event)
		if err != nil {
			return err
		}
		if r.enqueueRedis(payload) == nil {
			return nil
		}
	} else if r.consume {
		queue := r.queues[event.UserID%len(r.queues)]
		select {
		case queue <- speedBillingTicket{event: event}:
			speedBillingCounters.enqueued.Add(1)
			return nil
		default:
			// A full volatile queue falls through to the same bounded durable
			// fallback instead of growing goroutines or silently dropping.
		}
	}
	speedBillingCounters.fallback.Add(1)
	directCtx, cancel := context.WithTimeout(context.Background(), r.config.DBTimeout)
	defer cancel()
	_, err := SettleSpeedBillingBatch(directCtx, []SpeedBillingEvent{event})
	if err != nil {
		// The Redis path can recover while the wallet row is blocked. Either
		// write may have committed without an acknowledgement. Reuse the exact
		// original event so the worker's receipt check covers both races.
		if payload != nil && (errors.Is(err, context.DeadlineExceeded) || directCtx.Err() == context.DeadlineExceeded) {
			if r.enqueueRedis(payload) == nil {
				return nil
			}
		}
		RecordSpeedBillingLoss(event, err)
		return err
	}
	return nil
}

func (r *speedBillingRuntime) readStream(ctx context.Context, firstRead []redis.XStream) {
	mode := "0"
	read := 0
	for _, stream := range firstRead {
		read += len(stream.Messages)
		if len(stream.Messages) > 0 {
			mode = stream.Messages[len(stream.Messages)-1].ID
		}
		r.dispatch(ctx, stream.Messages)
	}
	if r.config.HotSwitchEnabled && read == 0 {
		mode = ">"
	}
	claimCursor := "0-0"
	nextClaim := time.Now().Add(r.config.ClaimInterval)
	nextMetrics := time.Time{}
	for ctx.Err() == nil {
		groupCtx, groupCancel := context.WithTimeout(ctx, r.config.RedisTimeout)
		err := common.RDB.XGroupCreateMkStream(groupCtx, r.config.Stream, r.config.Group, "0").Err()
		groupCancel()
		if err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
			if !speedBillingWait(ctx, time.Second) {
				return
			}
			continue
		}
		for ctx.Err() == nil {
			now := time.Now()
			if now.After(nextClaim) {
				claimCtx, cancel := context.WithTimeout(ctx, r.config.RedisTimeout)
				messages, cursor, claimErr := common.RDB.XAutoClaim(claimCtx, &redis.XAutoClaimArgs{Stream: r.config.Stream,
					Group: r.config.Group, Consumer: r.config.Consumer, MinIdle: r.config.ClaimMinIdle,
					Start: claimCursor, Count: int64(r.config.BatchSize)}).Result()
				cancel()
				nextClaim = now.Add(r.config.ClaimInterval)
				if claimErr == nil {
					claimCursor = cursor
					r.dispatch(ctx, messages)
					// A full page means more idle work is waiting, for example
					// after an outage. Continue instead of one page a minute.
					if len(messages) >= r.config.BatchSize {
						nextClaim = time.Now()
					}
				}
			}
			if now.After(nextMetrics) {
				metricsCtx, cancel := context.WithTimeout(ctx, r.config.RedisTimeout)
				if n, err := common.RDB.XLen(metricsCtx, r.config.Stream).Result(); err == nil {
					speedBillingCounters.queueLength.Store(n)
				}
				if pending, err := common.RDB.XPending(metricsCtx, r.config.Stream, r.config.Group).Result(); err == nil {
					speedBillingCounters.pending.Store(pending.Count)
				}
				cancel()
				nextMetrics = now.Add(5 * time.Second)
			}
			block := 100 * time.Millisecond
			if mode != ">" {
				block = -1
			}
			streams, err := common.RDB.XReadGroup(ctx, &redis.XReadGroupArgs{Group: r.config.Group, Consumer: r.config.Consumer,
				Streams: []string{r.config.Stream, mode}, Count: int64(r.config.BatchSize), Block: block}).Result()
			if ctx.Err() != nil {
				return
			}
			if err != nil && err != redis.Nil {
				if !speedBillingWait(ctx, time.Second) {
					return
				}
				break
			}
			read := 0
			for _, stream := range streams {
				read += len(stream.Messages)
				if mode != ">" && len(stream.Messages) > 0 {
					mode = stream.Messages[len(stream.Messages)-1].ID
				}
				r.dispatch(ctx, stream.Messages)
			}
			if mode != ">" && read == 0 {
				mode = ">"
			}
		}
	}
}

func (r *speedBillingRuntime) dispatch(ctx context.Context, messages []redis.XMessage) {
	for _, message := range messages {
		if _, loaded := r.inflight.LoadOrStore(message.ID, true); loaded {
			continue
		}
		var event SpeedBillingEvent
		payload, ok := message.Values["event"].(string)
		err := common.UnmarshalJsonStr(payload, &event)
		if !ok || err != nil {
			r.deadLetter(speedBillingTicket{id: message.ID}, errors.New("invalid or trimmed settlement payload"), r.config.MaxRetries)
			r.inflight.Delete(message.ID)
			continue
		}
		if err := event.normalize(); err != nil {
			r.deadLetter(speedBillingTicket{id: message.ID, event: event}, err, r.config.MaxRetries)
			r.inflight.Delete(message.ID)
			continue
		}
		queue := r.queues[event.UserID%len(r.queues)]
		select {
		case queue <- speedBillingTicket{id: message.ID, event: event}:
		case <-ctx.Done():
			r.inflight.Delete(message.ID)
			return
		}
	}
}

func (r *speedBillingRuntime) worker(queue <-chan speedBillingTicket) {
	ticker := time.NewTicker(r.config.FlushInterval)
	defer ticker.Stop()
	tickets := make([]speedBillingTicket, 0, r.config.BatchSize)
	for {
		select {
		case ticket, open := <-queue:
			if !open {
				if len(tickets) > 0 {
					r.flush(tickets)
				}
				return
			}
			tickets = append(tickets, ticket)
			if len(tickets) >= r.config.BatchSize {
				r.flush(tickets)
				tickets = tickets[:0]
			}
		case <-ticker.C:
			if len(tickets) > 0 {
				r.flush(tickets)
				tickets = tickets[:0]
			}
		}
	}
}

func (r *speedBillingRuntime) flush(tickets []speedBillingTicket) {
	groups := make(map[int][]speedBillingTicket)
	for _, ticket := range tickets {
		groups[ticket.event.UserID] = append(groups[ticket.event.UserID], ticket)
	}
	for _, group := range groups {
		events := make([]SpeedBillingEvent, 0, len(group))
		for _, ticket := range group {
			events = append(events, ticket.event)
		}
		var err error
		for attempt := 1; attempt <= r.config.MaxRetries; attempt++ {
			ctx, cancel := context.WithTimeout(context.Background(), r.config.DBTimeout)
			_, err = SettleSpeedBillingBatch(ctx, events)
			cancel()
			if err == nil {
				r.acknowledge(group)
				break
			}
			speedBillingCounters.failures.Add(1)
			// During a database outage every event fails for the same reason.
			// Keep queued events pending without spending their retry budget;
			// readStream claims them again once they have been idle.
			if group[0].id != "" && !speedBillingDatabaseReachable() {
				common.SysError(fmt.Sprintf("speed billing database unavailable; %d events stay pending", len(group)))
				break
			}
			maxAttempts := attempt
			if common.RedisEnabled && common.RDB != nil {
				ctx, cancel := context.WithTimeout(context.Background(), r.config.RedisTimeout)
				pipe := common.RDB.Pipeline()
				var counts []*redis.IntCmd
				for _, ticket := range group {
					if ticket.id != "" {
						counts = append(counts, pipe.HIncrBy(ctx, r.config.Stream+":retries", ticket.id, 1))
					}
				}
				pipe.Expire(ctx, r.config.Stream+":retries", 7*24*time.Hour)
				_, pipeErr := pipe.Exec(ctx)
				cancel()
				if pipeErr == nil {
					for _, count := range counts {
						maxAttempts = max(maxAttempts, int(count.Val()))
					}
				}
			}
			if maxAttempts >= r.config.MaxRetries {
				r.settleSeparately(group, err, maxAttempts)
				break
			}
			// Retry work is bounded and belongs to the background worker. It
			// does not hold a PostgreSQL connection while waiting.
			speedBillingWait(context.Background(), time.Duration(attempt)*50*time.Millisecond)
		}
		for _, ticket := range group {
			if ticket.id != "" {
				r.inflight.Delete(ticket.id)
			}
		}
	}
}

// settleSeparately gives every event of a failed batch its own transaction, so
// one event that cannot settle does not take the account's valid charges with
// it to the dead-letter stream.
func (r *speedBillingRuntime) settleSeparately(group []speedBillingTicket, cause error, attempts int) {
	// Preserve the batch settlement order even when a refund was delivered
	// before its original charge. The batch transaction has rolled back.
	sort.SliceStable(group, func(i, j int) bool {
		return !group[i].event.Adjustment && group[j].event.Adjustment
	})
	for _, ticket := range group {
		err := cause
		if len(group) > 1 {
			ctx, cancel := context.WithTimeout(context.Background(), r.config.DBTimeout)
			_, err = SettleSpeedBillingBatch(ctx, []SpeedBillingEvent{ticket.event})
			cancel()
			if err == nil {
				r.acknowledge([]speedBillingTicket{ticket})
				continue
			}
			if ticket.id != "" && !speedBillingDatabaseReachable() {
				// Keep this spend and any dependent adjustments pending together.
				return
			}
		}
		r.deadLetter(ticket, err, attempts)
	}
}

func (r *speedBillingRuntime) acknowledge(tickets []speedBillingTicket) {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	var ids []string
	for _, ticket := range tickets {
		if ticket.id != "" {
			ids = append(ids, ticket.id)
		}
	}
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.config.RedisTimeout)
	defer cancel()
	_, _ = common.RDB.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.XAck(ctx, r.config.Stream, r.config.Group, ids...)
		pipe.XDel(ctx, r.config.Stream, ids...)
		pipe.HDel(ctx, r.config.Stream+":retries", ids...)
		return nil
	})
}

func (r *speedBillingRuntime) deadLetter(ticket speedBillingTicket, cause error, attempts int) {
	if !common.RedisEnabled || common.RDB == nil || ticket.id == "" {
		RecordSpeedBillingLoss(ticket.event, cause)
		return
	}
	payload, _ := common.Marshal(ticket.event)
	ctx, cancel := context.WithTimeout(context.Background(), r.config.RedisTimeout)
	defer cancel()
	err := speedBillingAppend.Run(ctx, common.RDB, []string{r.config.Stream + ":dead"},
		r.config.StreamMaxLen, "event", payload, "source_id", ticket.id, "attempts", attempts,
		"error", common.MaskSensitiveLogInfo(cause.Error()), "failed_at", time.Now().Unix()).Err()
	if err != nil {
		// The original PEL item remains unacknowledged for the next claim.
		common.SysError("speed billing dead-letter write failed; original message remains pending")
		return
	}
	speedBillingCounters.deadLetters.Add(1)
	r.acknowledge([]speedBillingTicket{ticket})
}

func speedBillingWait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type SpeedBillingDeadLetter struct {
	ID       string            `json:"id"`
	Event    SpeedBillingEvent `json:"event"`
	Attempts string            `json:"attempts"`
	Error    string            `json:"error"`
}

func ListSpeedBillingDeadLetters(ctx context.Context, limit int) ([]SpeedBillingDeadLetter, error) {
	if !common.RedisEnabled || common.RDB == nil {
		return nil, ErrSpeedBillingUnavailable
	}
	limit = min(max(limit, 1), 200)
	messages, err := common.RDB.XRevRangeN(ctx, common.SpeedBillingConfigSnapshot().Stream+":dead", "+", "-", int64(limit)).Result()
	if err != nil {
		return nil, err
	}
	out := make([]SpeedBillingDeadLetter, 0, len(messages))
	for _, message := range messages {
		row := SpeedBillingDeadLetter{ID: message.ID, Attempts: fmt.Sprint(message.Values["attempts"]), Error: common.MaskSensitiveLogInfo(fmt.Sprint(message.Values["error"]))}
		if payload, ok := message.Values["event"].(string); ok {
			_ = common.UnmarshalJsonStr(payload, &row.Event)
		}
		out = append(out, row)
	}
	return out, nil
}

func ReplaySpeedBillingDeadLetter(ctx context.Context, id string) error {
	if id == "" || !common.RedisEnabled || common.RDB == nil {
		return ErrSpeedBillingUnavailable
	}
	cfg := common.SpeedBillingConfigSnapshot()
	messages, err := common.RDB.XRangeN(ctx, cfg.Stream+":dead", id, id, 1).Result()
	if err != nil {
		return err
	}
	if len(messages) != 1 || messages[0].ID != id {
		return errors.New("speed billing dead letter not found")
	}
	payload, ok := messages[0].Values["event"].(string)
	if !ok {
		return errors.New("speed billing dead letter has no event")
	}
	var event SpeedBillingEvent
	if err := common.UnmarshalJsonStr(payload, &event); err != nil {
		return err
	}
	if err := event.normalize(); err != nil {
		return err
	}
	moved, err := moveSpeedBillingDeadLetter(ctx, cfg.Stream, id, payload)
	if err != nil {
		return err
	}
	if !moved {
		return errors.New("speed billing dead letter not found")
	}
	return nil
}
