package model

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	speedInboxAcceptBatchLimit = 256
	speedInboxAcceptFlushers   = 3
)

var errSpeedInboxClosed = errors.New("billing inbox is closed")

type speedInboxAcceptEntry struct {
	event    SpeedBillingEvent
	payload  []byte
	digest   string
	deadline time.Time
	result   chan error
}

type speedInboxAcceptBatcher struct {
	q            *speedInbox
	queue        chan *speedInboxAcceptEntry
	stop         chan struct{}
	collectToken chan struct{}
	done         sync.WaitGroup
	stopOnce     sync.Once
}

func newSpeedInboxAcceptBatcher(q *speedInbox) *speedInboxAcceptBatcher {
	b := &speedInboxAcceptBatcher{
		q:            q,
		queue:        make(chan *speedInboxAcceptEntry, speedInboxAcceptBatchLimit),
		stop:         make(chan struct{}),
		collectToken: make(chan struct{}, 1),
	}
	b.collectToken <- struct{}{}
	for range speedInboxAcceptFlushers {
		b.done.Go(b.run)
	}
	return b
}

func (b *speedInboxAcceptBatcher) submit(e SpeedBillingEvent, payload []byte, digest string, deadline time.Time) error {
	entry := &speedInboxAcceptEntry{
		event: e, payload: payload, digest: digest, deadline: deadline, result: make(chan error, 1),
	}
	wait := time.NewTimer(time.Until(deadline))
	defer wait.Stop()
	select {
	case b.queue <- entry:
	case <-b.stop:
		return errSpeedInboxClosed
	case <-wait.C:
		return context.DeadlineExceeded
	}
	select {
	case err := <-entry.result:
		return err
	case <-b.stop:
		return errSpeedInboxClosed
	case <-wait.C:
		return context.DeadlineExceeded
	}
}

func (b *speedInboxAcceptBatcher) run() {
	for {
		select {
		case <-b.stop:
			return
		case <-b.collectToken:
			batch, stopped := b.collect()
			b.collectToken <- struct{}{}
			if stopped {
				for _, entry := range batch {
					entry.result <- errSpeedInboxClosed
				}
				return
			}
			b.execute(batch)
		}
	}
}

func (b *speedInboxAcceptBatcher) collect() ([]*speedInboxAcceptEntry, bool) {
	var batch []*speedInboxAcceptEntry
	select {
	case <-b.stop:
		return nil, true
	case first := <-b.queue:
		batch = append(batch, first)
	}
	window := time.Duration(common.GetSpeedBillingPerformanceConfig().InboxGroupCommitMs) * time.Millisecond
	if window <= 0 {
		window = time.Millisecond
	}
	timer := time.NewTimer(window)
	defer timer.Stop()
	for len(batch) < speedInboxAcceptBatchLimit {
		select {
		case <-b.stop:
			return batch, true
		default:
		}
		select {
		case <-b.stop:
			return batch, true
		case entry := <-b.queue:
			batch = append(batch, entry)
		case <-timer.C:
			select {
			case <-b.stop:
				return batch, true
			default:
			}
			return batch, false
		}
	}
	select {
	case <-b.stop:
		return batch, true
	default:
		return batch, false
	}
}

func (b *speedInboxAcceptBatcher) execute(batch []*speedInboxAcceptEntry) {
	deadline := batch[0].deadline
	for _, entry := range batch[1:] {
		if entry.deadline.Before(deadline) {
			deadline = entry.deadline
		}
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	returned, err := b.insertBatch(ctx, batch)
	cancel()
	if err != nil && len(batch) > 1 {
		for _, entry := range batch {
			entryCtx, stop := context.WithDeadline(context.Background(), entry.deadline)
			err := b.q.insert(entryCtx, entry.event, entry.payload)
			stop()
			entry.result <- err
		}
		return
	}
	if err != nil {
		batch[0].result <- err
		return
	}
	seenReturned := make(map[string]bool, len(returned))
	for _, entry := range batch {
		if returned[entry.event.EventID] && !seenReturned[entry.event.EventID] {
			seenReturned[entry.event.EventID] = true
			entry.result <- nil
			continue
		}
		entryCtx, stop := context.WithDeadline(context.Background(), entry.deadline)
		checkErr := b.q.checkExisting(entryCtx, entry.event, entry.digest)
		stop()
		entry.result <- checkErr
	}
}

func (b *speedInboxAcceptBatcher) insertBatch(ctx context.Context, batch []*speedInboxAcceptEntry) (map[string]bool, error) {
	var query strings.Builder
	query.WriteString("INSERT INTO speed_billing_inbox(event_id,user_id,digest,payload) VALUES ")
	args := make([]any, 0, len(batch)*4)
	for i, entry := range batch {
		if i > 0 {
			query.WriteByte(',')
		}
		query.WriteString("(?,?,?,?)")
		args = append(args, entry.event.EventID, entry.event.UserID, entry.digest, string(entry.payload))
	}
	query.WriteString(" ON CONFLICT (event_id) DO NOTHING RETURNING event_id")
	rows, err := b.q.db.WithContext(ctx).Raw(query.String(), args...).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	returned := make(map[string]bool, len(batch))
	for rows.Next() {
		var eventID string
		if err := rows.Scan(&eventID); err != nil {
			return nil, err
		}
		returned[eventID] = true
	}
	return returned, rows.Err()
}

func (b *speedInboxAcceptBatcher) close() {
	b.stopOnce.Do(func() { close(b.stop) })
	b.done.Wait()
	for {
		select {
		case entry := <-b.queue:
			entry.result <- errSpeedInboxClosed
		default:
			return
		}
	}
}
