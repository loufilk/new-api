package service

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// BillingSettlementBatchConfig is an explicit gateway startup choice. No
// collector exists until StartBillingSettlementBatcher is called.
type BillingSettlementBatchConfig struct {
	MaxBatch           int
	Window             time.Duration
	MaxPending         int
	Workers            int
	TransactionTimeout time.Duration
	Trace              bool
}

type billingSettlementBatchResponse struct {
	refund model.BillingWalletRefundSettlement
	err    error
}

type billingSettlementBatchTicket struct {
	item     model.BillingWalletRefundBatchItem
	waiter   context.Context
	enqueued time.Time
	response chan billingSettlementBatchResponse
}

type billingSettlementBatchQueue struct {
	userID   int
	tickets  []*billingSettlementBatchTicket
	inflight bool
}

type billingSettlementBatchJob struct {
	userID  int
	tickets []*billingSettlementBatchTicket
}

type billingSettlementBatchCompletion struct {
	job       billingSettlementBatchJob
	responses []billingSettlementBatchResponse
}

type billingSettlementBatcher struct {
	config     BillingSettlementBatchConfig
	mu         sync.RWMutex
	stopped    bool
	stopping   chan struct{}
	done       chan struct{}
	slots      chan struct{}
	incoming   chan *billingSettlementBatchTicket
	jobs       chan billingSettlementBatchJob
	completed  chan billingSettlementBatchCompletion
	workCtx    context.Context
	cancelWork context.CancelFunc
	workers    sync.WaitGroup
}

var activeBillingSettlementBatcher atomic.Pointer[billingSettlementBatcher]

// StartBillingSettlementBatcher installs one bounded collector and its owned
// workers. Stop closes admission first, flushes low-volume accounts, and waits
// for accepted items. Its deadline cancels SQL; original PG intents remain for
// the existing recovery worker. Queueing never owns a PG connection or session.
func StartBillingSettlementBatcher(parent context.Context, config BillingSettlementBatchConfig) (func(context.Context) error, error) {
	if parent == nil {
		return nil, errors.New("missing billing settlement batch lifecycle context")
	}
	if err := parent.Err(); err != nil {
		return nil, err
	}
	if config.MaxBatch == 0 {
		config.MaxBatch = model.BillingWalletRefundBatchLimit
	}
	if config.Window == 0 {
		config.Window = 10 * time.Millisecond
	}
	if config.MaxPending == 0 {
		config.MaxPending = 256
	}
	if config.Workers == 0 {
		config.Workers = 4
	}
	if config.TransactionTimeout == 0 {
		config.TransactionTimeout = 5 * time.Second
	}
	if config.MaxBatch < 1 || config.MaxBatch > model.BillingWalletRefundBatchLimit ||
		config.Window < time.Millisecond || config.Window > 100*time.Millisecond ||
		config.MaxPending < config.MaxBatch || config.MaxPending > 8192 || config.Workers < 1 || config.Workers > 16 ||
		config.TransactionTimeout < 100*time.Millisecond || config.TransactionTimeout > 5*time.Second {
		return nil, errors.New("invalid billing settlement batch configuration")
	}
	workCtx, cancel := context.WithCancel(context.Background())
	b := &billingSettlementBatcher{config: config, stopping: make(chan struct{}), done: make(chan struct{}),
		slots: make(chan struct{}, config.MaxPending), incoming: make(chan *billingSettlementBatchTicket, config.MaxPending),
		jobs: make(chan billingSettlementBatchJob, config.Workers), completed: make(chan billingSettlementBatchCompletion, config.Workers),
		workCtx: workCtx, cancelWork: cancel}
	if !activeBillingSettlementBatcher.CompareAndSwap(nil, b) {
		cancel()
		return nil, errors.New("billing settlement batcher already running")
	}
	for range config.Workers {
		b.workers.Go(b.worker)
	}
	go b.run()
	go func() {
		select {
		case <-parent.Done():
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = b.stop(ctx)
		case <-b.done:
		}
	}()
	return b.stop, nil
}

func (b *billingSettlementBatcher) stop(ctx context.Context) error {
	if ctx == nil {
		return errors.New("missing billing settlement batch stop context")
	}
	b.mu.Lock()
	if !b.stopped {
		b.stopped = true
		activeBillingSettlementBatcher.CompareAndSwap(b, nil)
		close(b.stopping)
	}
	b.mu.Unlock()
	select {
	case <-b.done:
		return nil
	case <-ctx.Done():
		select {
		case <-b.done:
			return nil
		default:
		}
		b.cancelWork()
		return ctx.Err()
	}
}

// accepted=false with no error means no collector took ownership: the caller
// can use its original fixed settlement body. Once accepted, timeout or stop
// must never retry through another funding implementation.
func submitBillingSettlementBatch(ctx context.Context, item model.BillingWalletRefundBatchItem) (model.BillingWalletRefundSettlement, bool, error) {
	b := activeBillingSettlementBatcher.Load()
	if b == nil {
		return model.BillingWalletRefundSettlement{}, false, nil
	}
	if err := ctx.Err(); err != nil {
		return model.BillingWalletRefundSettlement{}, false, err
	}
	item.Recovery.AccountOrder = append([]string(nil), item.Recovery.AccountOrder...)
	ticket := &billingSettlementBatchTicket{item: item, waiter: ctx, enqueued: time.Now(), response: make(chan billingSettlementBatchResponse, 1)}
	b.mu.RLock()
	if b.stopped {
		b.mu.RUnlock()
		return model.BillingWalletRefundSettlement{}, false, nil
	}
	select {
	case b.slots <- struct{}{}:
	default:
		b.mu.RUnlock()
		return model.BillingWalletRefundSettlement{}, false, nil
	}
	// The global slot bound includes all input, waiting and executing tickets,
	// so this buffered send cannot block while admission holds the read lock.
	b.incoming <- ticket
	b.mu.RUnlock()
	select {
	case response := <-ticket.response:
		return response.refund, true, response.err
	case <-ctx.Done():
		return model.BillingWalletRefundSettlement{}, true, ctx.Err()
	}
}

func (b *billingSettlementBatcher) run() {
	pending := make(map[int]*billingSettlementBatchQueue)
	stopping := b.stopping
	draining, running := false, 0
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		now := time.Now()
		running += b.dispatchReady(pending, now, draining)
		if draining && len(b.incoming) == 0 && len(pending) == 0 && running == 0 {
			break
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		var next time.Time
		for _, queue := range pending {
			if queue.inflight || len(queue.tickets) == 0 {
				continue
			}
			due := queue.tickets[0].enqueued.Add(b.config.Window)
			// An already-ready batch that found a full worker queue waits for
			// completion, not a zero-duration timer that spins on overload.
			if due.After(now) && (next.IsZero() || due.Before(next)) {
				next = due
			}
		}
		var timerC <-chan time.Time
		if !next.IsZero() {
			timer.Reset(time.Until(next))
			timerC = timer.C
		}
		select {
		case ticket := <-b.incoming:
			id := ticket.item.Receipt.UserID
			queue := pending[id]
			if queue == nil {
				queue = &billingSettlementBatchQueue{userID: id}
				pending[id] = queue
			}
			queue.tickets = append(queue.tickets, ticket)
		case completion := <-b.completed:
			running--
			queue := pending[completion.job.userID]
			queue.inflight = false
			if len(queue.tickets) == 0 {
				delete(pending, completion.job.userID)
			}
			for i, ticket := range completion.job.tickets {
				ticket.response <- completion.responses[i]
				<-b.slots
			}
		case <-stopping:
			draining = true
			stopping = nil
		case <-timerC:
		}
	}
	close(b.jobs)
	b.workers.Wait()
	b.cancelWork()
	close(b.done)
}

func (b *billingSettlementBatcher) dispatchReady(pending map[int]*billingSettlementBatchQueue, now time.Time, draining bool) int {
	ready := make([]*billingSettlementBatchQueue, 0, len(pending))
	for _, queue := range pending {
		if !queue.inflight && len(queue.tickets) > 0 && (draining || len(queue.tickets) >= b.config.MaxBatch || !now.Before(queue.tickets[0].enqueued.Add(b.config.Window))) {
			ready = append(ready, queue)
		}
	}
	slices.SortFunc(ready, func(a, c *billingSettlementBatchQueue) int {
		return a.tickets[0].enqueued.Compare(c.tickets[0].enqueued)
	})
	started := 0
	for _, queue := range ready {
		n := min(len(queue.tickets), b.config.MaxBatch)
		job := billingSettlementBatchJob{userID: queue.userID, tickets: append([]*billingSettlementBatchTicket(nil), queue.tickets[:n]...)}
		select {
		case b.jobs <- job:
			queue.tickets = queue.tickets[n:]
			queue.inflight = true
			started++
		default:
			return started
		}
	}
	return started
}

func (b *billingSettlementBatcher) worker() {
	for job := range b.jobs {
		started := time.Now()
		ctx, cancel := context.WithTimeout(b.workCtx, b.config.TransactionTimeout)
		var observation *model.BillingWalletRefundBatchObservation
		if b.config.Trace {
			ctx, observation = model.WithBillingWalletRefundBatchObservation(ctx)
		}
		responses := settleBillingSettlementBatchJob(ctx, job)
		returned := time.Now()
		cancel()
		if observation != nil {
			emitBillingSettlementBatchTrace(job, responses, observation.Snapshot(), started, returned)
		}
		b.completed <- billingSettlementBatchCompletion{job: job, responses: responses}
	}
}

func emitBillingSettlementBatchTrace(job billingSettlementBatchJob, responses []billingSettlementBatchResponse, observed model.BillingWalletRefundBatchObserved, started, returned time.Time) {
	ids := make([]string, 0, len(job.tickets))
	seen := make(map[string]bool, len(job.tickets))
	oldest := started
	applied, failed := 0, 0
	for i, ticket := range job.tickets {
		id := ticket.item.Receipt.RequestID
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
		if ticket.enqueued.Before(oldest) {
			oldest = ticket.enqueued
		}
		if responses[i].refund.Applied {
			applied++
		}
		if responses[i].err != nil {
			failed++
		}
	}
	slices.Sort(ids)
	report := struct {
		RequestIDs        []string `json:"request_ids"`
		BatchSize         int      `json:"batch_size"`
		TicketCount       int      `json:"ticket_count"`
		OldestQueueWaitMS float64  `json:"oldest_queue_wait_ms"`
		SettleMS          float64  `json:"settle_ms"`
		AppliedRequests   int      `json:"applied_requests"`
		FailedTickets     int      `json:"failed_tickets"`
		model.BillingWalletRefundBatchObserved
	}{RequestIDs: ids, BatchSize: len(ids), TicketCount: len(job.tickets), OldestQueueWaitMS: float64(started.Sub(oldest)) / float64(time.Millisecond),
		SettleMS: float64(returned.Sub(started)) / float64(time.Millisecond), AppliedRequests: applied, FailedTickets: failed,
		BillingWalletRefundBatchObserved: observed}
	if wire, err := common.Marshal(report); err == nil {
		common.SysLog("billing_settlement_batch_trace " + string(wire))
	}
}

func settleBillingSettlementBatchJob(ctx context.Context, job billingSettlementBatchJob) []billingSettlementBatchResponse {
	items := make([]model.BillingWalletRefundBatchItem, 0, len(job.tickets))
	for _, ticket := range job.tickets {
		items = append(items, ticket.item)
	}
	results, err := model.SettleMeasuredWalletRefundBatch(ctx, items)
	responses := make([]billingSettlementBatchResponse, len(items))
	if err != nil {
		// One bad owner cannot permanently starve other users of this batch.
		// Only a proven rollback/reconciliation permits this bounded split;
		// every retry retains the same fixed primitive and immutable PG intent.
		canSplit := len(items) > 1 && model.BillingWalletRefundBatchCanSplit(err) && ctx.Err() == nil &&
			!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) && !model.IsTransientBillingSettlementError(err)
		for i, item := range items {
			responses[i].err = err
			if canSplit && ctx.Err() == nil {
				single, retryErr := model.SettleMeasuredWalletRefundBatch(ctx, []model.BillingWalletRefundBatchItem{item})
				responses[i] = billingSettlementBatchResponse{refund: single[item.Receipt.RequestID], err: retryErr}
			}
		}
		return responses
	}
	// Prefer a still-waiting caller for fresh hydration. Duplicate waiters may
	// all observe success, but only one receives Applied=true for each owner.
	freshRecipient := make(map[string]int, len(results))
	for i, ticket := range job.tickets {
		id := ticket.item.Receipt.RequestID
		if _, exists := freshRecipient[id]; !exists || job.tickets[freshRecipient[id]].waiter.Err() != nil {
			freshRecipient[id] = i
		}
	}
	for i, item := range items {
		refund, exists := results[item.Receipt.RequestID]
		if !exists {
			responses[i].err = errors.New("billing settlement batch result identity missing")
			continue
		}
		if freshRecipient[item.Receipt.RequestID] != i {
			refund = model.BillingWalletRefundSettlement{}
		}
		responses[i].refund = refund
	}
	return responses
}
