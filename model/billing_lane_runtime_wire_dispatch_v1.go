package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
)

// SendUntilWritten retains the original authorization fence until the trusted
// owned transport confirms that the complete immutable HTTP request has reached
// its actual connection Write/Flush boundary. onWritten(nil) must be called
// exactly once only after that write succeeds, and waits for the fence COMMIT
// acknowledgement. A body EOF or httptrace.WroteRequest alone is insufficient:
// a transport can still have bytes buffered after either event.
//
// send runs inline on the caller's goroutine, must obey its context and prohibit
// redirects/retries. Before returning without a successful write confirmation,
// it must stop its connection's writer; early response headers alone do not
// prove that a concurrent writer has stopped. The managed database worker is
// joined on every return. All failures consume this attempt and retain the
// previously committed dispatched owner; none authorize a refund or another send.
func (a *FundedLaneV1DispatchAttempt) SendUntilWritten(ctx context.Context, body []byte, send func(context.Context, []byte, func(error) error) error) error {
	return a.sendUntilWritten(ctx, body, send, 30*time.Second)
}

// Cancellation interrupts SQL immediately before sending starts. Once the
// owned writer is active, cancel that transport first and retain the SQL fence
// until its write confirmation or callback return establishes quiescence.
// Beginning a transaction with the transport's canceled context would instead
// let database/sql roll back and unlock while socket cancellation is pending.
type fundedLaneV1WireFence struct {
	mu                               sync.Mutex
	started, quiescent, acknowledged bool
	err                              error
	cancelSQL, cancelTransport       context.CancelFunc
}

func (f *fundedLaneV1WireFence) abort(err error, beforeAcknowledgementOnly bool) {
	f.mu.Lock()
	if beforeAcknowledgementOnly && f.acknowledged {
		f.mu.Unlock()
		return
	}
	if f.err == nil {
		f.err = err
	}
	if !f.started || f.quiescent {
		f.cancelSQL()
	}
	f.mu.Unlock()
	f.cancelTransport()
}

func (f *fundedLaneV1WireFence) start() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.started = true
	return nil
}

func (f *fundedLaneV1WireFence) finishWriting() {
	f.mu.Lock()
	f.quiescent = true
	if f.err != nil {
		f.cancelSQL()
	}
	f.mu.Unlock()
}

func (f *fundedLaneV1WireFence) acknowledge(err error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	err = errors.Join(err, f.err)
	if err == nil {
		f.acknowledged = true
	}
	return err
}

func (f *fundedLaneV1WireFence) failure() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

func (a *FundedLaneV1DispatchAttempt) sendUntilWritten(ctx context.Context, body []byte, send func(context.Context, []byte, func(error) error) error, fenceTimeout time.Duration) error {
	if a == nil || a.state == nil || !a.state.used.CompareAndSwap(false, true) || ctx == nil || ctx.Err() != nil || send == nil || fenceTimeout <= 0 {
		return errBillingLaneV1Owner
	}
	s := a.state
	frozen := bytes.Clone(body)
	if s.originalCtx == nil || s.originalCtx.Err() != nil || sha256.Sum256(frozen) != s.outbound || !s.runtime.valid() {
		return errBillingLaneV1Owner
	}
	transportCtx, cancelTransport := context.WithCancel(s.originalCtx)
	// Keep both request cancellations attached through the response body. This
	// registration removes itself when the transport lifetime ends, not merely
	// when headers arrive or the short database fence is acknowledged.
	stopCaller := context.AfterFunc(ctx, cancelTransport)
	stopCallerCleanup := context.AfterFunc(transportCtx, func() { stopCaller() })
	sqlCtx, cancelSQL := context.WithCancel(context.WithoutCancel(transportCtx))
	fence := &fundedLaneV1WireFence{cancelSQL: cancelSQL, cancelTransport: cancelTransport}
	stopTransportAbort := context.AfterFunc(transportCtx, func() { fence.abort(transportCtx.Err(), false) })
	timer := time.AfterFunc(fenceTimeout, func() { fence.abort(context.DeadlineExceeded, true) })
	ready := make(chan struct{})
	written := make(chan error, 1)
	sendFinished := make(chan struct{})
	done := make(chan struct{})
	var finishOnce sync.Once
	finish := func() { finishOnce.Do(func() { close(sendFinished) }) }
	var reported atomic.Bool
	var transactionErr error // published by close(done), then immutable
	go func() {
		err := s.runtime.transaction(sqlCtx, func(tx *gorm.DB) error {
			if err := s.lockAuthorizationTx(tx); err != nil {
				return err
			}
			close(ready)
			var writeErr error
			select {
			case writeErr = <-written:
			case <-sendFinished:
				// A response can race the transport's write callback. A supplied
				// confirmation still needs its exact COMMIT ACK before return.
				select {
				case writeErr = <-written:
				default:
					return errBillingLaneV1Owner
				}
			case <-sqlCtx.Done():
				return sqlCtx.Err()
			}
			if writeErr != nil {
				return writeErr
			}
			if err := fence.failure(); err != nil {
				return err
			}
			var alive int
			return tx.Session(&gorm.Session{NewDB: true}).Raw("SELECT 1").Scan(&alive).Error
		})
		err = fence.acknowledge(errors.Join(err, transportCtx.Err()))
		timer.Stop()
		stopTransportAbort()
		if err != nil {
			cancelTransport()
		}
		cancelSQL()
		transactionErr = err
		close(done)
	}()
	completed := false
	defer func() {
		if !completed {
			fence.abort(errBillingLaneV1Owner, false)
			stopCaller()
			stopCallerCleanup()
		}
		fence.finishWriting()
		finish()
		cancelSQL()
		timer.Stop()
		<-done // includes callback errors, panics, cancellation and early denial
	}()
	onWritten := func(writeErr error) error {
		if !reported.CompareAndSwap(false, true) {
			fence.abort(errBillingLaneV1Owner, false)
			<-done
			return errors.Join(errBillingLaneV1Owner, transactionErr)
		}
		fence.finishWriting()
		written <- writeErr
		if writeErr != nil {
			fence.abort(writeErr, false)
		}
		<-done
		return errors.Join(writeErr, transactionErr)
	}
	select {
	case <-ready:
	case <-done:
		return transactionErr
	case <-transportCtx.Done():
		return transportCtx.Err()
	}
	if transportCtx.Err() != nil {
		return transportCtx.Err()
	}
	if err := fence.start(); err != nil {
		return err
	}
	sendErr := send(transportCtx, frozen, onWritten)
	fence.finishWriting()
	finish()
	if sendErr != nil {
		fence.abort(sendErr, false)
	}
	<-done
	if err := errors.Join(sendErr, transactionErr, fence.failure(), transportCtx.Err()); err != nil {
		return err
	}
	completed = true
	return nil
}
