package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	directMu   sync.Mutex
	directTail map[int]*speedBillingDirectBatch

	config   common.SpeedBillingConfig
	consume  bool
	stopping atomic.Bool
	gate     sync.RWMutex
	cancel   context.CancelFunc
	done     chan struct{}
	queues   []chan speedBillingTicket
	inflight sync.Map
	wg       sync.WaitGroup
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
	if !activeSpeedBilling.CompareAndSwap(nil, r) {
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
	streamConsumer := consume && common.RedisEnabled && common.RDB != nil
	if streamConsumer {
		for range cfg.Workers {
			queue := make(chan speedBillingTicket, max(cfg.BatchSize, cfg.LocalBuffer/cfg.Workers))
			r.queues = append(r.queues, queue)
			r.wg.Go(func() { r.worker(queue) })
		}
	}
	if consume {
		r.wg.Go(func() { r.runRetention(readerCtx) })
	}
	go func() {
		if streamConsumer {
			r.readStream(readerCtx, firstRead)
		} else {
			<-readerCtx.Done()
		}
		r.gate.Lock()
		r.stopping.Store(true)
		r.gate.Unlock()
		// Only the stream reader sends to these queues. It has now stopped.
		for _, queue := range r.queues {
			close(queue)
		}
		r.wg.Wait()
		activeSpeedBilling.CompareAndSwap(r, nil)
		close(r.done)
	}()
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

// Unacknowledged deliveries and unreplayed dead letters still own settlement
// responsibility. Refuse a new append at capacity without trimming older data.
const speedBillingStreamCapacity = `
if redis.call('XLEN', KEYS[1]) >= tonumber(ARGV[1]) then
    return redis.error_reply('ERR speed billing stream at capacity')
end
`

var appendSpeedBillingRecord = redis.NewScript(speedBillingStreamCapacity + `
return redis.call('XADD', KEYS[1], '*', unpack(ARGV, 2))
`)

// EnqueueSpeedBilling accepts a Redis append or a committed database receipt.
// With no Redis both combined nodes and gateways settle under the SQL deadline.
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
	var publish func() bool
	if client := common.RDB; common.RedisEnabled && client != nil {
		payload, err := common.Marshal(event)
		if err != nil {
			return err
		}
		publish = func() bool {
			// Usage belongs to the request even after its client disconnected.
			queueCtx, cancel := context.WithTimeout(context.Background(), r.config.RedisTimeout)
			defer cancel()
			err := appendSpeedBillingRecord.Run(queueCtx, client, []string{r.config.Stream}, r.config.StreamMaxLen, "event", payload).Err()
			if err != nil {
				return false
			}
			speedBillingCounters.enqueued.Add(1)
			return true
		}
		if publish() {
			return nil
		}
	}
	speedBillingCounters.fallback.Add(1)
	directCtx, cancel := context.WithTimeout(context.Background(), r.config.DBTimeout)
	defer cancel()
	err := r.settleDirect(directCtx, event)
	if err != nil {
		// Redis can recover while the direct transaction is waiting for PostgreSQL.
		// An ambiguous commit or first XADD is safe to redeliver with the same event ID.
		if publish != nil && errors.Is(err, context.DeadlineExceeded) && publish() {
			return nil
		}
		RecordSpeedBillingLoss(event, err)
		return err
	}
	return nil
}

// The account's first direct write starts immediately. Overlapping requests
// collect into size-limited batches while the preceding transaction runs.
// Each caller waits for its own database outcome before reporting acceptance.
type speedBillingDirectBatch struct {
	events []SpeedBillingEvent
	sealed bool
	done   chan struct{}
	err    error
}

func (r *speedBillingRuntime) settleDirect(ctx context.Context, event SpeedBillingEvent) error {
	single := func() error {
		_, err := SettleSpeedBillingBatch(ctx, []SpeedBillingEvent{event})
		return err
	}
	if r.config.BatchSize < 2 || r.config.HotSwitchEnabled || event.Adjustment || event.FundingSource != "wallet" {
		return single()
	}
	r.directMu.Lock()
	previous := r.directTail[event.UserID]
	batch := previous
	leader := batch == nil || batch.sealed || len(batch.events) >= r.config.BatchSize
	if leader {
		batch = &speedBillingDirectBatch{sealed: previous == nil, done: make(chan struct{}), err: ErrSpeedBillingUnavailable}
		if r.directTail == nil {
			r.directTail = make(map[int]*speedBillingDirectBatch)
		}
		r.directTail[event.UserID] = batch
	}
	index := len(batch.events)
	batch.events = append(batch.events, event)
	r.directMu.Unlock()
	if leader {
		r.commitDirectBatch(ctx, event.UserID, batch, previous)
	} else {
		select {
		case <-batch.done:
		case <-ctx.Done():
			r.directMu.Lock()
			if !batch.sealed {
				batch.events[index] = SpeedBillingEvent{}
				r.directMu.Unlock()
				return ctx.Err()
			}
			r.directMu.Unlock()
			// A write may already have committed. Report its bounded outcome
			// rather than declaring an event lost while its receipt is being published.
			<-batch.done
		}
	}
	if batch.err != nil && len(batch.events) > 1 && ctx.Err() == nil && !IsTransientBillingSettlementError(batch.err) {
		// Another delivery may have failed or the leader's deadline may have
		// expired. Use this caller's remaining time and the same receipt ID.
		return single()
	}
	return batch.err
}

func (r *speedBillingRuntime) commitDirectBatch(ctx context.Context, userID int, batch, previous *speedBillingDirectBatch) {
	defer func() {
		r.directMu.Lock()
		if r.directTail[userID] == batch {
			delete(r.directTail, userID)
		}
		close(batch.done)
		r.directMu.Unlock()
	}()
	if previous != nil {
		select {
		case <-previous.done:
		case <-ctx.Done():
		}
		r.directMu.Lock()
		batch.sealed = true
		r.directMu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		batch.err = err
		return
	}
	batch.events = slices.DeleteFunc(batch.events, func(e SpeedBillingEvent) bool { return e.EventID == "" })
	_, batch.err = SettleSpeedBillingBatch(ctx, batch.events)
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
				if claimErr == nil {
					claimCursor = cursor
					r.dispatch(ctx, messages)
				}
				nextClaim = now.Add(r.config.ClaimInterval)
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
		pending := group
		for attempt := 1; len(pending) > 0 && attempt <= r.config.MaxRetries; attempt++ {
			pending = r.settleWorkerAttempt(pending, attempt)
			if len(pending) > 0 {
				// Retry outside the transaction so the connection is available to other users.
				speedBillingWait(context.Background(), time.Duration(attempt)*50*time.Millisecond)
			}
		}
		for _, ticket := range group {
			if ticket.id != "" {
				r.inflight.Delete(ticket.id)
			}
		}
	}
}

// When the ledger identifies unpayable refunds, resubmit the rest of the
// rolled-back transaction without charging their delivery retry budgets.
func (r *speedBillingRuntime) settleWorkerAttempt(group []speedBillingTicket, attempt int) []speedBillingTicket {
	var retry []speedBillingTicket
	for len(group) > 0 {
		events := make([]SpeedBillingEvent, len(group))
		for i, t := range group {
			events[i] = t.event
		}
		ctx, cancel := context.WithTimeout(context.Background(), r.config.DBTimeout)
		_, err := SettleSpeedBillingBatch(ctx, events)
		cancel()
		if err == nil {
			r.acknowledge(group)
			break
		}
		speedBillingCounters.failures.Add(1)
		var failed []speedBillingTicket
		var refunds *speedBillingRefundFailures
		if errors.As(err, &refunds) {
			var unaffected []speedBillingTicket
			for _, t := range group {
				if refunds.eventIDs[t.event.EventID] {
					failed = append(failed, t)
				} else {
					unaffected = append(unaffected, t)
				}
			}
			group = unaffected
		} else {
			failed, group = group, nil
		}
		pending, exhausted := r.classifyFailedDeliveries(failed, attempt)
		r.storeDeadLetters(exhausted, err)
		retry = append(retry, pending...)
	}
	return retry
}

type speedBillingFailure struct {
	ticket   speedBillingTicket
	attempts int64
}

// A reclaimed delivery can still be in the former consumer's local worker.
const speedBillingOwnsDelivery = `
local function ownsDelivery(stream, group, consumer, id)
    local pending = redis.call('XPENDING', stream, group, id, id, 1)
    return #pending == 1 and pending[1][2] == consumer
end
`

var countSpeedBillingFailure = redis.NewScript(speedBillingOwnsDelivery + `
if not ownsDelivery(KEYS[1], ARGV[1], ARGV[2], ARGV[3]) then return 0 end
return redis.call('HINCRBY', KEYS[2], ARGV[3], 1)
`)

// A PostgreSQL rollback affects the whole user's batch. The retry budget
// belongs to each delivery, including attempts made by an earlier consumer.
func (r *speedBillingRuntime) classifyFailedDeliveries(tickets []speedBillingTicket, attempt int) ([]speedBillingTicket, []speedBillingFailure) {
	var counts []*redis.Cmd
	if common.RedisEnabled && common.RDB != nil {
		ctx, cancel := context.WithTimeout(context.Background(), r.config.RedisTimeout)
		defer cancel()
		counts = make([]*redis.Cmd, len(tickets))
		_, _ = common.RDB.Pipelined(ctx, func(pipe redis.Pipeliner) error {
			key := r.config.Stream + ":retries"
			keys := []string{r.config.Stream, key}
			for i, t := range tickets {
				if t.id != "" {
					counts[i] = countSpeedBillingFailure.Eval(ctx, pipe, keys, r.config.Group, r.config.Consumer, t.id)
				}
			}
			pipe.Expire(ctx, key, 7*24*time.Hour)
			return nil
		})
	}
	var pending []speedBillingTicket
	var exhausted []speedBillingFailure
	for i, t := range tickets {
		tries := int64(attempt)
		if counts != nil && counts[i] != nil {
			if count, err := counts[i].Int64(); err == nil {
				if count == 0 {
					continue
				}
				tries = max(tries, count)
			}
		}
		if tries >= int64(r.config.MaxRetries) {
			exhausted = append(exhausted, speedBillingFailure{t, tries})
		} else {
			pending = append(pending, t)
		}
	}
	return pending, exhausted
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
	r.storeDeadLetters([]speedBillingFailure{{ticket, int64(attempts)}}, cause)
}

// Check the PEL even if an older producer trimmed the stream entry. A pending
// ID can still be quarantined for review when its original payload is gone.
var moveSpeedBillingFailure = redis.NewScript(speedBillingOwnsDelivery + `
if not ownsDelivery(KEYS[2], ARGV[2], ARGV[3], ARGV[4]) then return 0 end
` + speedBillingStreamCapacity + `
if redis.acl_check_cmd and (not redis.acl_check_cmd('XACK', KEYS[2], ARGV[2], ARGV[4])
    or not redis.acl_check_cmd('XDEL', KEYS[2], ARGV[4])) then
    return redis.error_reply('ERR speed billing source cannot be acknowledged')
end
redis.call('XADD', KEYS[1], '*', unpack(ARGV, 5))
redis.call('XACK', KEYS[2], ARGV[2], ARGV[4])
redis.call('XDEL', KEYS[2], ARGV[4])
redis.pcall('HDEL', KEYS[3], ARGV[4])
return 1
`)

func (r *speedBillingRuntime) storeDeadLetters(failures []speedBillingFailure, cause error) {
	if len(failures) == 0 {
		return
	}
	if !common.RedisEnabled || common.RDB == nil {
		for _, f := range failures {
			RecordSpeedBillingLoss(f.ticket.event, cause)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.config.RedisTimeout)
	defer cancel()
	keys := []string{r.config.Stream + ":dead", r.config.Stream, r.config.Stream + ":retries"}
	reason, now := common.MaskSensitiveLogInfo(cause.Error()), time.Now().Unix()
	cmds := make([]*redis.Cmd, len(failures))
	_, _ = common.RDB.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i, f := range failures {
			if f.ticket.id == "" {
				RecordSpeedBillingLoss(f.ticket.event, cause)
				continue
			}
			payload, err := common.Marshal(f.ticket.event)
			if err != nil {
				continue
			}
			// An uncached EVAL also works on the first pipeline after a Redis restart.
			cmds[i] = moveSpeedBillingFailure.Eval(ctx, pipe, keys,
				r.config.StreamMaxLen, r.config.Group, r.config.Consumer, f.ticket.id,
				"event", payload, "source_id", f.ticket.id, "attempts", f.attempts, "error", reason, "failed_at", now)
		}
		return nil
	})
	var stored int64
	var unconfirmed int
	for i, cmd := range cmds {
		if cmd != nil && cmd.Err() == nil {
			if moved, _ := cmd.Int64(); moved == 1 {
				stored++
			}
		} else if failures[i].ticket.id != "" {
			unconfirmed++
		}
	}
	if unconfirmed > 0 {
		common.SysError(fmt.Sprintf("speed billing dead-letter transfer unconfirmed for %d deliveries", unconfirmed))
	}
	speedBillingCounters.deadLetters.Add(stored)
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

// Validate the event in Go before replay. Move only that record and payload
// so overlapping operators, retries and a rebuilt stream cannot enqueue twice.
var replaySpeedBillingRecord = redis.NewScript(`
local rows = redis.call('XRANGE', KEYS[2], ARGV[2], ARGV[2], 'COUNT', 1)
if #rows == 0 then return redis.error_reply('ERR speed billing dead letter not found') end
local fields = rows[1][2]
local payload
for i=1,#fields,2 do
    if fields[i] == 'event' then payload=fields[i+1] end
end
if payload ~= ARGV[3] then return redis.error_reply('ERR speed billing dead letter changed') end
` + speedBillingStreamCapacity + `
if redis.acl_check_cmd and not redis.acl_check_cmd('XDEL', KEYS[2], ARGV[2]) then
    return redis.error_reply('ERR speed billing dead letter cannot be removed')
end
redis.call('XADD', KEYS[1], '*', 'event', payload)
return redis.call('XDEL', KEYS[2], ARGV[2])
`)

func ReplaySpeedBillingDeadLetter(ctx context.Context, id string) error {
	if id == "" || !common.RedisEnabled || common.RDB == nil {
		return ErrSpeedBillingUnavailable
	}
	cfg := common.SpeedBillingConfigSnapshot()
	messages, err := common.RDB.XRangeN(ctx, cfg.Stream+":dead", id, id, 1).Result()
	if err != nil {
		return err
	}
	if len(messages) != 1 {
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
	return replaySpeedBillingRecord.Run(ctx, common.RDB, []string{cfg.Stream, cfg.Stream + ":dead"}, cfg.StreamMaxLen, messages[0].ID, payload).Err()
}
