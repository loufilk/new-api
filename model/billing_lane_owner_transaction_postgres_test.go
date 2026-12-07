package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Observe actual native driver calls; BEGIN/COMMIT are counted separately from
// SQL statements. The optional lost-ACK fault follows a real PostgreSQL COMMIT.
type fundedOwnerTransactionConnector struct {
	driver.Connector
	mu         sync.Mutex
	statements []string
	begins     int
	commits    int
	loseACK    atomic.Bool
	applied    atomic.Bool
}

func (c *fundedOwnerTransactionConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	pg, ok := conn.(*stdlib.Conn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("owner transaction fixture requires native pgx connection")
	}
	return &fundedOwnerTransactionConn{Conn: pg, observer: c}, nil
}

func (c *fundedOwnerTransactionConnector) snapshot() (int, int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.statements), c.begins, c.commits
}

type fundedOwnerTransactionConn struct {
	*stdlib.Conn
	observer *fundedOwnerTransactionConnector
}

func (c *fundedOwnerTransactionConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.observer.mu.Lock()
	c.observer.statements = append(c.observer.statements, query)
	c.observer.mu.Unlock()
	return c.Conn.QueryContext(ctx, query, args)
}

func (c *fundedOwnerTransactionConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.observer.mu.Lock()
	c.observer.statements = append(c.observer.statements, query)
	c.observer.mu.Unlock()
	return c.Conn.ExecContext(ctx, query, args)
}

func (c *fundedOwnerTransactionConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	c.observer.mu.Lock()
	c.observer.begins++
	c.observer.mu.Unlock()
	return &fundedOwnerTransactionTx{Tx: tx, observer: c.observer}, nil
}

type fundedOwnerTransactionTx struct {
	driver.Tx
	observer *fundedOwnerTransactionConnector
}

func (tx *fundedOwnerTransactionTx) Commit() error {
	tx.observer.mu.Lock()
	tx.observer.commits++
	tx.observer.mu.Unlock()
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	if tx.observer.loseACK.Swap(false) {
		tx.observer.applied.Store(true)
		return errLaneFixtureCommitACK
	}
	return nil
}

func newFundedOwnerObservedRuntime(t *testing.T, f *fundedLaneRuntimePGFixture) (*FundedLaneRuntimeV1, *fundedOwnerTransactionConnector) {
	t.Helper()
	dialect, ok := f.r.main.Dialector.(*postgres.Dialector)
	require.True(t, ok)
	cfg, err := pgx.ParseConfig(dialect.Config.DSN)
	require.NoError(t, err)
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	observer := &fundedOwnerTransactionConnector{Connector: stdlib.GetConnector(*cfg)}
	pool := sql.OpenDB(observer)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	pool.SetMaxOpenConns(4)
	pool.SetMaxIdleConns(4)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{SkipDefaultTransaction: true, Logger: logger.Discard})
	require.NoError(t, err)
	r, err := NewFundedLaneRuntimeV1(t.Context(), db, f.cfg)
	require.NoError(t, err)
	return r, observer
}

type fundedOwnerStage struct {
	ref   PaidLaneV1OwnerRef
	quote []byte
	body  []byte
	proof PaidLaneV1TerminalUsageProof
}

func prepareFundedOwnerStage(t *testing.T, f *fundedLaneRuntimePGFixture, r *FundedLaneRuntimeV1, grant PaidLaneV1GrantRef, id, stage string) fundedOwnerStage {
	t.Helper()
	ref, quote, body := f.owner(t, grant, id)
	p := fundedOwnerStage{ref: ref, quote: quote, body: body, proof: PaidLaneV1TerminalUsageProof{
		OutboundDigest: sha256.Sum256(body), TerminalResponseDigest: sha256.Sum256([]byte(id)),
		PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, NativeStream: true}}
	if stage == "reserve" {
		return p
	}
	_, err := r.Reserve(t.Context(), ref, quote, "127.0.0.1")
	require.NoError(t, err)
	if stage == "prepare" {
		return p
	}
	_, attempt, err := r.PrepareFencedDispatch(t.Context(), ref, p.proof.OutboundDigest, "127.0.0.1")
	require.NoError(t, err)
	require.NoError(t, attempt.SendUntilWritten(t.Context(), body, func(_ context.Context, _ []byte, written func(error) error) error { return written(nil) }))
	if stage == "settle" {
		_, _, err = r.Observe(t.Context(), ref, p.proof)
		require.NoError(t, err)
	}
	return p
}

func runFundedOwnerStage(ctx context.Context, r *FundedLaneRuntimeV1, stage string, p fundedOwnerStage) (PaidLaneV1Receipt, error) {
	switch stage {
	case "reserve":
		return r.Reserve(ctx, p.ref, p.quote, "127.0.0.1")
	case "prepare":
		receipt, attempt, err := r.PrepareFencedDispatch(ctx, p.ref, p.proof.OutboundDigest, "127.0.0.1")
		if err != nil && attempt != nil {
			return receipt, errors.New("failed prepare returned a transport attempt")
		}
		return receipt, err
	case "observe":
		receipt, echo, err := r.Observe(ctx, p.ref, p.proof)
		if err != nil && echo != (PaidLaneV1TerminalUsageProof{}) {
			return receipt, errors.New("failed observation returned a proof acknowledgement")
		}
		return receipt, err
	case "settle":
		return r.Settle(ctx, p.ref)
	default:
		return PaidLaneV1Receipt{}, errors.New("invalid owner transaction test stage")
	}
}

func fundedOwnerFinancialSnapshot(t *testing.T, f *fundedLaneRuntimePGFixture, p fundedOwnerStage) string {
	t.Helper()
	var snapshot string
	require.NoError(t, f.admin.Raw(`SELECT jsonb_build_object(
 'grant',(SELECT to_jsonb(g) FROM public.billing_lane_grants_v1 g WHERE lane_id=? AND funding_epoch=?),
 'owner',(SELECT to_jsonb(o) FROM public.billing_finalizations o WHERE request_id=?),
 'usage',(SELECT to_jsonb(u) FROM public.billing_lane_usage_evidence_v1 u WHERE request_id=?),
 'event',(SELECT to_jsonb(e) FROM public.billing_lane_settlement_events_v1 e WHERE request_id=?),
 'outbox',(SELECT to_jsonb(e) FROM public.billing_projection_events e WHERE request_id=?),
 'statistics',(SELECT to_jsonb(p) FROM public.billing_lane_projection_pending_v1 p WHERE request_id=?),
 'log',(SELECT to_jsonb(p) FROM public.billing_lane_log_pending_v1 p WHERE request_id=?))::text`,
		p.ref.LaneID, p.ref.Epoch, p.ref.RequestID, p.ref.RequestID, p.ref.RequestID, p.ref.RequestID, p.ref.RequestID, p.ref.RequestID).Scan(&snapshot).Error)
	require.NotEmpty(t, snapshot)
	return snapshot
}

func TestFundedLaneOwnerOuterTransactionPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, observer := newFundedOwnerObservedRuntime(t, f)
	grant := f.grant("owner-outer")
	_, err := f.r.FundGrant(t.Context(), grant, "owner-outer-fund", 200, time.Now().Unix()+600, FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
	require.NoError(t, err)

	t.Run("normal_owner_uses_49_sql_and_five_acknowledged_commits", func(t *testing.T) {
		p := prepareFundedOwnerStage(t, f, r, grant, "owner-outer-normal", "reserve")
		firstSQL, firstBegin, firstCommit := observer.snapshot()
		var attempt *FundedLaneV1DispatchAttempt
		for _, stage := range []struct {
			name string
			sql  int
		}{{"reserve", 10}, {"prepare", 9}, {"send", 10}, {"observe", 7}, {"settle", 13}} {
			beforeSQL, beforeBegin, beforeCommit := observer.snapshot()
			switch stage.name {
			case "prepare":
				_, attempt, err = r.PrepareFencedDispatch(t.Context(), p.ref, p.proof.OutboundDigest, "127.0.0.1")
			case "send":
				err = attempt.SendUntilWritten(t.Context(), p.body, func(_ context.Context, _ []byte, written func(error) error) error { return written(nil) })
			default:
				_, err = runFundedOwnerStage(t.Context(), r, stage.name, p)
			}
			require.NoError(t, err)
			afterSQL, afterBegin, afterCommit := observer.snapshot()
			assert.Equal(t, stage.sql, afterSQL-beforeSQL, stage.name)
			assert.Equal(t, 1, afterBegin-beforeBegin, stage.name)
			assert.Equal(t, 1, afterCommit-beforeCommit, stage.name)
			t.Logf("%s: %d client SQL, %d BEGIN, %d COMMIT", stage.name, afterSQL-beforeSQL, afterBegin-beforeBegin, afterCommit-beforeCommit)
		}
		lastSQL, lastBegin, lastCommit := observer.snapshot()
		assert.Equal(t, 49, lastSQL-firstSQL)
		assert.Equal(t, 5, lastBegin-firstBegin)
		assert.Equal(t, 5, lastCommit-firstCommit)
		observer.mu.Lock()
		statements := append([]string(nil), observer.statements[firstSQL:lastSQL]...)
		observer.mu.Unlock()
		for _, statement := range statements {
			assert.NotContains(t, strings.ToUpper(statement), "SAVEPOINT")
		}
		settled, err := r.Lookup(t.Context(), p.ref)
		require.NoError(t, err)
		assert.Equal(t, "lane_settled_v1", settled.State)
		assert.Equal(t, 15, settled.Actual)
	})

	for _, stage := range []string{"reserve", "prepare", "observe", "settle"} {
		t.Run(stage+"_partial_write_aborts_complete_outer_transaction", func(t *testing.T) {
			p := prepareFundedOwnerStage(t, f, r, grant, "owner-outer-fail-"+stage, stage)
			before := fundedOwnerFinancialSnapshot(t, f, p)
			injected := errors.New("original owner partial-write failure")
			var fired atomic.Bool
			table := "billing_finalizations"
			if stage == "observe" {
				table = "billing_lane_usage_evidence_v1"
			} else if stage == "settle" {
				table = "billing_projection_events"
			}
			hook := func(tx *gorm.DB) {
				if tx.Error == nil && strings.TrimPrefix(tx.Statement.Table, "public.") == table && fired.CompareAndSwap(false, true) {
					tx.AddError(injected) // The matching INSERT/UPDATE has already executed.
				}
			}
			const name = "funded-owner-outer:partial-write"
			if stage == "prepare" {
				require.NoError(t, r.main.Callback().Update().After("gorm:update").Register(name, hook))
			} else {
				require.NoError(t, r.main.Callback().Create().After("gorm:create").Register(name, hook))
			}
			receipt, callErr := runFundedOwnerStage(t.Context(), r, stage, p)
			if stage == "prepare" {
				require.NoError(t, r.main.Callback().Update().Remove(name))
			} else {
				require.NoError(t, r.main.Callback().Create().Remove(name))
			}
			require.True(t, fired.Load())
			require.ErrorIs(t, callErr, injected)
			assert.Equal(t, PaidLaneV1Receipt{}, receipt)
			assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, p))
			if stage == "prepare" {
				_, err := r.CancelBeforeDispatch(t.Context(), p.ref)
				require.NoError(t, err)
			} else if stage == "observe" {
				_, _, err := r.Observe(t.Context(), p.ref, p.proof)
				require.NoError(t, err)
				_, err = r.Settle(t.Context(), p.ref)
				require.NoError(t, err)
			} else if stage == "settle" {
				_, err := r.Settle(t.Context(), p.ref)
				require.NoError(t, err)
			}
		})
	}

	t.Run("deferred_commit_rejection_rolls_back_all_settlement_records", func(t *testing.T) {
		p := prepareFundedOwnerStage(t, f, r, grant, "owner-outer-deferred", "settle")
		before := fundedOwnerFinancialSnapshot(t, f, p)
		require.NoError(t, f.admin.Exec(`CREATE FUNCTION public.owner_outer_commit_reject() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'original owner deferred commit rejection' USING ERRCODE='23514'; END $$;
 CREATE CONSTRAINT TRIGGER owner_outer_commit_reject AFTER INSERT ON public.billing_projection_events
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.request_id='owner-outer-deferred')
 EXECUTE FUNCTION public.owner_outer_commit_reject()`).Error)
		t.Cleanup(func() {
			require.NoError(t, f.admin.Exec("DROP TRIGGER owner_outer_commit_reject ON public.billing_projection_events; DROP FUNCTION public.owner_outer_commit_reject()").Error)
		})
		receipt, callErr := r.Settle(t.Context(), p.ref)
		require.ErrorContains(t, callErr, "original owner deferred commit rejection")
		assert.Equal(t, PaidLaneV1Receipt{}, receipt)
		assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, p))
	})

	t.Run("cancellation_after_usage_insert_preserves_original_dispatched_hold", func(t *testing.T) {
		p := prepareFundedOwnerStage(t, f, r, grant, "owner-outer-cancel", "observe")
		before := fundedOwnerFinancialSnapshot(t, f, p)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var fired atomic.Bool
		const name = "funded-owner-outer:cancel"
		require.NoError(t, r.main.Callback().Create().After("gorm:create").Register(name, func(tx *gorm.DB) {
			if tx.Error == nil && tx.Statement.Table == "billing_lane_usage_evidence_v1" && fired.CompareAndSwap(false, true) {
				cancel()
				tx.AddError(context.Canceled)
			}
		}))
		receipt, echo, callErr := r.Observe(ctx, p.ref, p.proof)
		require.NoError(t, r.main.Callback().Create().Remove(name))
		require.True(t, fired.Load())
		require.ErrorIs(t, callErr, context.Canceled)
		assert.Equal(t, PaidLaneV1Receipt{}, receipt)
		assert.Equal(t, PaidLaneV1TerminalUsageProof{}, echo)
		assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, p))
		_, err := r.CancelBeforeDispatch(t.Context(), p.ref)
		require.Error(t, err)
	})
}

func TestFundedLaneOwnerOuterCommitUnknownPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, observer := newFundedOwnerObservedRuntime(t, f)
	grant := f.grant("owner-unknown")
	_, err := f.r.FundGrant(t.Context(), grant, "owner-unknown-fund", 200, time.Now().Unix()+600, FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
	require.NoError(t, err)
	for _, stage := range []string{"reserve", "prepare", "observe", "settle"} {
		t.Run(stage+"_unknown_ack_retains_original_id", func(t *testing.T) {
			p := prepareFundedOwnerStage(t, f, r, grant, "owner-unknown-"+stage, stage)
			observer.applied.Store(false)
			observer.loseACK.Store(true)
			receipt, callErr := runFundedOwnerStage(t.Context(), r, stage, p)
			require.ErrorIs(t, callErr, errLaneFixtureCommitACK)
			require.True(t, observer.applied.Load())
			assert.Equal(t, PaidLaneV1Receipt{}, receipt)
			stored, err := r.Lookup(t.Context(), p.ref)
			require.NoError(t, err)
			assert.Equal(t, p.ref, stored.Owner)
			want := map[string]string{"reserve": "lane_held_v1", "prepare": "lane_dispatched_v1", "observe": "lane_observed_v1", "settle": "lane_settled_v1"}[stage]
			assert.Equal(t, want, stored.State)
			if stage == "reserve" {
				replayed, err := r.Reserve(t.Context(), p.ref, p.quote, "127.0.0.1")
				require.NoError(t, err)
				assert.True(t, replayed.Replayed)
				_, err = r.CancelBeforeDispatch(t.Context(), p.ref)
				require.NoError(t, err)
				return
			}
			_, attempt, err := r.PrepareFencedDispatch(t.Context(), p.ref, p.proof.OutboundDigest, "127.0.0.1")
			require.Error(t, err)
			assert.Nil(t, attempt)
			_, err = r.CancelBeforeDispatch(t.Context(), p.ref)
			require.Error(t, err)
			if stage == "observe" || stage == "settle" {
				settled, err := r.Settle(t.Context(), p.ref)
				require.NoError(t, err)
				assert.Equal(t, p.ref.RequestID, settled.AccountingEventID)
				assert.Equal(t, 15, settled.Actual)
				assert.Equal(t, stage == "settle", settled.Replayed)
			}
		})
	}
}

func TestFundedLaneOwnerMutationScopePostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, _ := newFundedOwnerObservedRuntime(t, f)
	t.Run("scope_is_exact_transaction_runtime_and_single_use", func(t *testing.T) {
		tx := r.main.WithContext(t.Context()).Begin()
		require.NoError(t, tx.Error)
		defer tx.Rollback()
		cap, err := r.store.ownerMutationCapability(tx)
		require.NoError(t, err)
		other := r.main.WithContext(t.Context()).Begin()
		require.NoError(t, other.Error)
		defer other.Rollback()
		called := false
		apply := func(*gorm.DB) error { called = true; return nil }
		require.Error(t, withBillingLaneV1OwnerMutation(other, cap, apply))
		assert.False(t, called)
		changed := cap
		changed.runtime = f.r
		require.Error(t, withBillingLaneV1OwnerMutation(tx, changed, apply))
		assert.False(t, called)
		require.NoError(t, withBillingLaneV1OwnerMutation(tx, cap, apply))
		assert.True(t, called)
		called = false
		require.Error(t, withBillingLaneV1OwnerMutation(tx, cap, apply))
		assert.False(t, called)
		require.NoError(t, tx.Commit().Error)
		require.Error(t, withBillingLaneV1OwnerMutation(tx, cap, apply))
		assert.False(t, called)
	})
	for _, panics := range []bool{false, true} {
		name := "caught_error_cannot_commit"
		if panics {
			name = "panic_propagates_after_outer_rollback"
		}
		t.Run(name, func(t *testing.T) {
			tx := r.main.WithContext(t.Context()).Begin()
			require.NoError(t, tx.Error)
			defer tx.Rollback()
			cap, err := r.store.ownerMutationCapability(tx)
			require.NoError(t, err)
			require.NoError(t, requireBillingLaneV1AuthorityTx(tx, cap))
			failure := errors.New("owner outer failure")
			apply := func(inner *gorm.DB) error {
				if err := inner.Exec("INSERT INTO public.options(key,value) VALUES(?,?)", "OwnerScopeProbe", name).Error; err != nil {
					return err
				}
				if panics {
					panic(failure)
				}
				return failure
			}
			if panics {
				require.PanicsWithValue(t, failure, func() { _ = withBillingLaneV1OwnerMutation(tx, cap, apply) })
			} else {
				require.ErrorIs(t, withBillingLaneV1OwnerMutation(tx, cap, apply), failure)
			}
			require.ErrorIs(t, tx.Commit().Error, sql.ErrTxDone)
			var count int64
			require.NoError(t, f.admin.Model(&Option{}).Where("key=?", "OwnerScopeProbe").Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}
