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
 'log',(SELECT to_jsonb(p) FROM public.billing_lane_log_pending_v1 p WHERE request_id=?),
 'statistics_applied',(SELECT to_jsonb(a) FROM public.billing_lane_projection_applied_v1 a WHERE request_id=?),
 'wallet',(SELECT jsonb_build_array(quota,quota_paid,quota_bonus,quota_reward,used_quota,request_count,cache_revision,auth_version) FROM public.users WHERE id=?),
 'token',(SELECT jsonb_build_array(remain_quota,used_quota,status,cache_revision) FROM public.tokens WHERE id=?),
 'root_ledger',(SELECT jsonb_agg(jsonb_build_array(id,operation_id,account,delta,balance_before,balance_after,total_before,total_after,request_id,idempotency_key) ORDER BY id)
  FROM public.balance_ledger WHERE user_id=?))::text`,
		p.ref.LaneID, p.ref.Epoch, p.ref.RequestID, p.ref.RequestID, p.ref.RequestID, p.ref.RequestID, p.ref.RequestID, p.ref.RequestID,
		p.ref.RequestID, p.ref.UserID, p.ref.TokenID, p.ref.UserID).Scan(&snapshot).Error)
	require.NotEmpty(t, snapshot)
	return snapshot
}

func TestFundedLaneOwnerOuterTransactionPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t, 0)
	r, observer := newFundedOwnerObservedRuntime(t, f)
	grant := f.grant("owner-outer")
	_, err := f.r.FundGrant(t.Context(), grant, "owner-outer-fund", 200, time.Now().Unix()+600, FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
	require.NoError(t, err)

	t.Run("normal_owner_uses_45_sql_and_five_acknowledged_commits", func(t *testing.T) {
		p := prepareFundedOwnerStage(t, f, r, grant, "owner-outer-normal", "reserve")
		startedAt := time.Now().Unix()
		firstSQL, firstBegin, firstCommit := observer.snapshot()
		var attempt *FundedLaneV1DispatchAttempt
		for _, stage := range []struct {
			name string
			sql  int
		}{{"reserve", 10}, {"prepare", 9}, {"send", 10}, {"observe", 6}, {"settle", 10}} {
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
		assert.Equal(t, 45, lastSQL-firstSQL)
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
		var owner BillingFinalization
		require.NoError(t, f.admin.Where("request_id=?", p.ref.RequestID).Take(&owner).Error)
		assert.GreaterOrEqual(t, owner.UpdatedAt, startedAt)
		assert.LessOrEqual(t, owner.UpdatedAt, time.Now().Unix())
		var event BillingProjectionEvent
		require.NoError(t, f.admin.Where("request_id=?", p.ref.RequestID).Take(&event).Error)
		assert.Equal(t, owner.RequestID, event.RequestID)
		assert.Equal(t, owner.UserID, event.UserID)
		assert.Equal(t, owner.TokenID, event.TokenID)
		assert.Equal(t, owner.Source, event.Source)
		assert.EqualValues(t, owner.ActualQuota, event.ActualQuota)
		assert.Equal(t, 1, event.Version)
		assert.Zero(t, event.DeliveredAt)
		assert.Equal(t, event.SettledAt, event.CreatedAt)
		assert.GreaterOrEqual(t, event.CreatedAt, startedAt)
		assert.LessOrEqual(t, event.CreatedAt, time.Now().Unix())
		assert.True(t, event.valid(), "the committed outbox hash must bind its actual RETURNING owner identity and amount")
		var job fundedLaneLogPending
		require.NoError(t, f.admin.Table(fundedLaneLogTable).Where("request_id=?", p.ref.RequestID).Take(&job).Error)
		assert.Equal(t, p.ref.RequestID, job.RequestID)
		assert.Zero(t, job.Attempts)
		assert.Empty(t, job.LastErrorCode)
		assert.Equal(t, job.CreatedAt, job.UpdatedAt)
		assert.Equal(t, job.CreatedAt+2, job.NextRetryAt)
		assert.GreaterOrEqual(t, job.CreatedAt, startedAt)
		assert.LessOrEqual(t, job.CreatedAt, time.Now().Unix())
	})

	for _, stage := range []string{"reserve", "prepare", "observe", "settle"} {
		t.Run(stage+"_partial_write_aborts_complete_outer_transaction", func(t *testing.T) {
			p := prepareFundedOwnerStage(t, f, r, grant, "owner-outer-fail-"+stage, stage)
			before := fundedOwnerFinancialSnapshot(t, f, p)
			injected := errors.New("original owner partial-write failure")
			var receipt PaidLaneV1Receipt
			var callErr error
			if stage == "observe" || stage == "settle" {
				table := "billing_lane_usage_evidence_v1"
				if stage == "settle" {
					table = "billing_projection_events"
				}
				remove := installFundedOwnerSQLFault(t, f, p.ref.RequestID, fundedOwnerSQLFault{
					table: table, timing: "AFTER", event: "INSERT", match: "NEW.request_id=TG_ARGV[0]",
					action: "RAISE EXCEPTION 'original owner partial-write failure' USING ERRCODE='P0001';"})
				receipt, callErr = runFundedOwnerStage(t.Context(), r, stage, p)
				remove()
				require.ErrorContains(t, callErr, injected.Error())
			} else {
				var fired atomic.Bool
				hook := func(tx *gorm.DB) {
					if tx.Error == nil && strings.TrimPrefix(tx.Statement.Table, "public.") == "billing_finalizations" && fired.CompareAndSwap(false, true) {
						tx.AddError(injected) // The matching INSERT/UPDATE has already executed.
					}
				}
				const name = "funded-owner-outer:partial-write"
				if stage == "prepare" {
					require.NoError(t, r.main.Callback().Update().After("gorm:update").Register(name, hook))
				} else {
					require.NoError(t, r.main.Callback().Create().After("gorm:create").Register(name, hook))
				}
				receipt, callErr = runFundedOwnerStage(t.Context(), r, stage, p)
				if stage == "prepare" {
					require.NoError(t, r.main.Callback().Update().Remove(name))
				} else {
					require.NoError(t, r.main.Callback().Create().Remove(name))
				}
				require.True(t, fired.Load())
				require.ErrorIs(t, callErr, injected)
			}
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
		_, _, commits := observer.snapshot()
		receipt, callErr := r.Settle(t.Context(), p.ref)
		require.ErrorContains(t, callErr, "original owner deferred commit rejection")
		_, _, afterCommits := observer.snapshot()
		assert.Equal(t, 1, afterCommits-commits, "the failure occurs at the actual PostgreSQL COMMIT")
		assert.Equal(t, PaidLaneV1Receipt{}, receipt)
		assert.Equal(t, before, fundedOwnerFinancialSnapshot(t, f, p))
	})

	t.Run("cancellation_after_usage_insert_preserves_original_dispatched_hold", func(t *testing.T) {
		p := prepareFundedOwnerStage(t, f, r, grant, "owner-outer-cancel", "observe")
		before := fundedOwnerFinancialSnapshot(t, f, p)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		blocker := f.admin.Begin()
		require.NoError(t, blocker.Error)
		defer blocker.Rollback()
		require.NoError(t, blocker.Exec("SELECT pg_advisory_xact_lock(730003,19)").Error)
		remove := installFundedOwnerSQLFault(t, f, p.ref.RequestID, fundedOwnerSQLFault{
			table: "billing_finalizations", timing: "BEFORE", event: "UPDATE", match: "NEW.request_id=TG_ARGV[0] AND NEW.state='lane_observed_v1'",
			action: "PERFORM pg_advisory_xact_lock(730003,19);"})
		type outcome struct {
			receipt PaidLaneV1Receipt
			echo    PaidLaneV1TerminalUsageProof
			err     error
		}
		done := make(chan outcome, 1)
		go func() {
			receipt, echo, err := r.Observe(ctx, p.ref, p.proof)
			done <- outcome{receipt: receipt, echo: echo, err: err}
		}()
		require.Eventually(t, func() bool {
			var waiting bool
			query := f.admin.Raw(`SELECT EXISTS(SELECT 1 FROM pg_locks
 WHERE locktype='advisory' AND classid=730003 AND objid=19 AND objsubid=2 AND NOT granted
 AND database=(SELECT oid FROM pg_database WHERE datname=current_database()))`).Scan(&waiting)
			return query.Error == nil && waiting
		}, 2*time.Second, 5*time.Millisecond, "wait for the owner UPDATE after the real evidence INSERT")
		cancel()
		select {
		case result := <-done:
			require.ErrorIs(t, result.err, context.Canceled)
			assert.Equal(t, PaidLaneV1Receipt{}, result.receipt)
			assert.Equal(t, PaidLaneV1TerminalUsageProof{}, result.echo)
		case <-time.After(3 * time.Second):
			require.FailNow(t, "cancelled PostgreSQL statement did not finish")
		}
		require.NoError(t, blocker.Rollback().Error)
		remove()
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
