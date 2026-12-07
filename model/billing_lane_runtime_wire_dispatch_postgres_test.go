package model

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func prepareFundedWireOwner(t *testing.T, f *fundedLaneRuntimePGFixture, r *FundedLaneRuntimeV1, grant PaidLaneV1GrantRef, id string, ctx context.Context) (PaidLaneV1OwnerRef, []byte, *FundedLaneV1DispatchAttempt) {
	t.Helper()
	ref, quote, body := f.owner(t, grant, id)
	_, err := r.Reserve(ctx, ref, quote, "127.0.0.1")
	require.NoError(t, err)
	_, attempt, err := r.PrepareFencedDispatch(ctx, ref, sha256.Sum256(body), "127.0.0.1")
	require.NoError(t, err)
	return ref, body, attempt
}

func TestFundedLaneWireDispatchRejectsDefaultAttempt(t *testing.T) {
	for _, attempt := range []*FundedLaneV1DispatchAttempt{nil, {}} {
		called := false
		err := attempt.SendUntilWritten(t.Context(), []byte("body"), func(context.Context, []byte, func(error) error) error { called = true; return nil })
		require.Error(t, err)
		require.False(t, called)
	}
}

func TestFundedLaneWireDispatchPostgresReleaseAtWrite(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r := f.r
	grant := f.grant("wire-release")
	_, err := r.FundGrant(t.Context(), grant, "fund-wire-release", 200, time.Now().Unix()+600, FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
	require.NoError(t, err)
	original, cancelOriginal := context.WithCancel(t.Context())
	defer cancelOriginal()
	caller, cancelCaller := context.WithCancel(t.Context())
	defer cancelCaller()
	ref, body, attempt := prepareFundedWireOwner(t, f, r, grant, "wire-release-owner", original)
	// A single request-pool connection makes release before response headers
	// observable: the peer's reservation cannot complete if Send retains it.
	r.pool.SetMaxOpenConns(1)
	r.pool.SetMaxIdleConns(1)
	beforeWrite, permitWrite := make(chan struct{}), make(chan struct{})
	headers := make(chan struct{})
	var releaseOnce sync.Once
	releaseHeaders := func() { releaseOnce.Do(func() { close(headers) }) }
	defer releaseHeaders()
	arrived := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		wire, readErr := io.ReadAll(req.Body)
		if readErr != nil {
			return
		}
		arrived <- wire
		select {
		case <-headers:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		case <-req.Context().Done():
		}
	}))
	defer func() { releaseHeaders(); server.Close() }()
	ack, result := make(chan error, 1), make(chan error, 1)
	transportContexts := make(chan context.Context, 1)
	const fenceTimeout = 500 * time.Millisecond
	go func() {
		result <- attempt.sendUntilWritten(caller, body, func(ctx context.Context, frozen []byte, onWritten func(error) error) error {
			transportContexts <- ctx
			close(beforeWrite)
			select {
			case <-permitWrite:
			case <-ctx.Done():
				return ctx.Err()
			}
			conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
			if err != nil {
				return err
			}
			defer conn.Close()
			stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
			defer stopClose()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL, bytes.NewReader(frozen))
			if err != nil {
				return err
			}
			req.Close = true
			// Request.Write directly to net.Conn flushes its own internal writer
			// before returning. No net/http.Transport buffer or trace is proof.
			if err = req.Write(conn); err != nil {
				return onWritten(err)
			}
			err = onWritten(nil)
			ack <- err
			if err != nil {
				return err
			}
			response, err := http.ReadResponse(bufio.NewReader(conn), req)
			if err != nil {
				return err
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK {
				return errors.New("owned fixture response status")
			}
			return nil
		}, fenceTimeout)
	}()
	select {
	case <-beforeWrite:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "qualified send did not start")
	}
	// Before actual bytes leave, revocation must still wait for the control
	// fence. PostgreSQL's own lock timeout verifies the lock, not elapsed time.
	blocked := f.admin.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout='50ms'").Error; err != nil {
			return err
		}
		return tx.Model(&Token{}).Where("id=?", f.token.Id).Update("status", common.TokenStatusDisabled).Error
	})
	var lockErr *pgconn.PgError
	require.ErrorAs(t, blocked, &lockErr)
	require.Equal(t, "55P03", lockErr.Code)
	close(permitWrite)
	select {
	case err = <-ack:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		require.FailNow(t, "wire write was not acknowledged")
	}
	require.Equal(t, body, <-arrived)
	transportCtx := <-transportContexts
	require.Zero(t, r.PoolStats().Requests.InUse)
	peer, peerQuote, _ := f.owner(t, grant, "wire-peer-owner")
	bounded, cancelBounded := context.WithTimeout(t.Context(), time.Second)
	_, err = r.Reserve(bounded, peer, peerQuote, "127.0.0.1")
	require.NoError(t, err)
	_, err = r.CancelBeforeDispatch(bounded, peer)
	require.NoError(t, err)
	// Revocation now commits while the original HTTP request still waits for
	// headers: its complete authorized bytes already crossed the wire boundary.
	require.NoError(t, f.admin.WithContext(bounded).Model(&Token{}).Where("id=?", f.token.Id).Update("status", common.TokenStatusDisabled).Error)
	cancelBounded()
	// Exercise the fence deadline after ACK; it must not cancel the still-live
	// response context. This is a deadline-lifecycle assertion, not a benchmark.
	select {
	case <-time.After(2 * fenceTimeout):
	case <-transportCtx.Done():
		require.FailNow(t, "acknowledged fence deadline canceled the response")
	}
	releaseHeaders()
	require.NoError(t, <-result)
	require.NoError(t, transportCtx.Err())
	cancelCaller()
	select {
	case <-transportCtx.Done():
	case <-time.After(time.Second):
		require.FailNow(t, "distinct caller cancellation detached from response body")
	}
	_, _, err = r.Observe(t.Context(), ref, PaidLaneV1TerminalUsageProof{OutboundDigest: sha256.Sum256(body), TerminalResponseDigest: sha256.Sum256([]byte("owned terminal usage")), PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15})
	require.NoError(t, err)
	settled, err := r.Settle(t.Context(), ref)
	require.NoError(t, err)
	require.Equal(t, 15, settled.Actual)
	called := false
	require.Error(t, attempt.SendUntilWritten(t.Context(), body, func(context.Context, []byte, func(error) error) error { called = true; return nil }))
	require.False(t, called)
}

func TestFundedLaneWireDispatchPostgresFailures(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r := f.r
	grant := f.grant("wire-failures")
	_, err := r.FundGrant(t.Context(), grant, "fund-wire-failures", 200, time.Now().Unix()+600, FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
	require.NoError(t, err)
	writeFailure := errors.New("owned connection partial write failed")
	for _, tc := range []struct {
		name string
		send func(context.Context, []byte, func(error) error) error
	}{
		{"write-error", func(_ context.Context, _ []byte, confirm func(error) error) error { return confirm(writeFailure) }},
		{"missing-confirmation", func(context.Context, []byte, func(error) error) error { return nil }},
		{"duplicate-confirmation", func(_ context.Context, _ []byte, confirm func(error) error) error {
			if err := confirm(nil); err != nil {
				return err
			}
			return confirm(nil)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref, body, attempt := prepareFundedWireOwner(t, f, r, grant, "wire-"+tc.name, t.Context())
			err := attempt.SendUntilWritten(t.Context(), body, tc.send)
			require.Error(t, err)
			if tc.name == "write-error" {
				require.ErrorIs(t, err, writeFailure)
			}
			stored, err := r.Lookup(t.Context(), ref)
			require.NoError(t, err)
			require.Equal(t, "lane_dispatched_v1", stored.State)
			_, err = r.CancelBeforeDispatch(t.Context(), ref)
			require.Error(t, err)
			require.Zero(t, r.PoolStats().Requests.InUse)
		})
	}
	ref, body, attempt := prepareFundedWireOwner(t, f, r, grant, "wire-cancelled-owner", t.Context())
	caller, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, sawCancel, quiescent := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var quiescentOnce sync.Once
	releaseWriter := func() { quiescentOnce.Do(func() { close(quiescent) }) }
	defer releaseWriter()
	result := make(chan error, 1)
	go func() {
		result <- attempt.SendUntilWritten(caller, body, func(ctx context.Context, _ []byte, _ func(error) error) error {
			close(entered)
			<-ctx.Done()
			close(sawCancel)
			<-quiescent // controlled owned-writer shutdown, then no more writes
			return ctx.Err()
		})
	}()
	<-entered
	cancel()
	<-sawCancel
	blocked := f.admin.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout='50ms'").Error; err != nil {
			return err
		}
		return tx.Model(&Token{}).Where("id=?", f.token.Id).Update("status", common.TokenStatusDisabled).Error
	})
	var lockErr *pgconn.PgError
	require.ErrorAs(t, blocked, &lockErr)
	require.Equal(t, "55P03", lockErr.Code, "SQL cancellation must wait until the owned writer stops")
	releaseWriter()
	require.ErrorIs(t, <-result, context.Canceled)
	stored, err := r.Lookup(t.Context(), ref)
	require.NoError(t, err)
	require.Equal(t, "lane_dispatched_v1", stored.State)
	_, err = r.StopGrant(t.Context(), grant)
	require.NoError(t, err)
	snapshot, err := r.SnapshotGrant(t.Context(), grant)
	require.NoError(t, err)
	require.Equal(t, 200, snapshot.Held)
	require.Equal(t, 4, snapshot.OpenRequests)
	require.Zero(t, snapshot.Spent)
	require.Zero(t, r.PoolStats().Requests.InUse)
}

// Keep native *sql.DB/*sql.Tx and all real PG statements/locks. Only the driver
// COMMIT return is altered after the real boundary, exercising runtime's exact
// production pool qualification rather than admitting a fake GORM capability.
type fundedWireCommitFaultConnector struct {
	driver.Connector
	mode    atomic.Int32
	applied atomic.Bool
}

func (c *fundedWireCommitFaultConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	pg, ok := conn.(*stdlib.Conn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("commit fixture requires native pgx connection")
	}
	return &fundedWireCommitFaultConn{Conn: pg, fault: c}, nil
}

type fundedWireCommitFaultConn struct {
	*stdlib.Conn
	fault *fundedWireCommitFaultConnector
}

func (c *fundedWireCommitFaultConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &fundedWireCommitFaultTx{Tx: tx, fault: c.fault}, nil
}

type fundedWireCommitFaultTx struct {
	driver.Tx
	fault *fundedWireCommitFaultConnector
}

func (tx *fundedWireCommitFaultTx) Commit() error {
	mode := tx.fault.mode.Swap(0)
	if mode == 1 {
		return errors.Join(errLaneFixtureCommitRejected, tx.Tx.Rollback())
	}
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	if mode == 2 {
		tx.fault.applied.Store(true)
		return errLaneFixtureCommitACK
	}
	return nil
}

func TestFundedLaneWireDispatchPostgresCommitAmbiguity(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	dialect, ok := f.r.main.Dialector.(*postgres.Dialector)
	require.True(t, ok)
	cfg, err := pgx.ParseConfig(dialect.Config.DSN)
	require.NoError(t, err)
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	fault := &fundedWireCommitFaultConnector{Connector: stdlib.GetConnector(*cfg)}
	pool := sql.OpenDB(fault)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	pool.SetMaxOpenConns(2)
	pool.SetMaxIdleConns(2)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true, Logger: logger.Discard})
	require.NoError(t, err)
	r, err := NewFundedLaneRuntimeV1(t.Context(), db, f.cfg)
	require.NoError(t, err)
	grant := f.grant("wire-commit")
	_, err = f.r.FundGrant(t.Context(), grant, "fund-wire-commit", 200, time.Now().Unix()+600, FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
	require.NoError(t, err)
	for _, tc := range []struct {
		name string
		mode int32
		err  error
	}{{"rejected", 1, errLaneFixtureCommitRejected}, {"lost-ack", 2, errLaneFixtureCommitACK}} {
		t.Run(tc.name, func(t *testing.T) {
			ref, body, attempt := prepareFundedWireOwner(t, f, r, grant, "wire-commit-"+tc.name, t.Context())
			var transportCtx context.Context
			err := attempt.SendUntilWritten(t.Context(), body, func(ctx context.Context, _ []byte, confirm func(error) error) error {
				transportCtx = ctx
				fault.mode.Store(tc.mode)
				return confirm(nil)
			})
			require.ErrorIs(t, err, tc.err)
			require.ErrorIs(t, transportCtx.Err(), context.Canceled)
			require.Equal(t, tc.mode == 2, fault.applied.Load())
			stored, err := f.r.Lookup(t.Context(), ref)
			require.NoError(t, err)
			require.Equal(t, "lane_dispatched_v1", stored.State)
			_, err = f.r.CancelBeforeDispatch(t.Context(), ref)
			require.Error(t, err)
			called := false
			require.Error(t, attempt.SendUntilWritten(t.Context(), body, func(context.Context, []byte, func(error) error) error { called = true; return nil }))
			require.False(t, called)
			require.Zero(t, pool.Stats().InUse)
		})
	}
}
