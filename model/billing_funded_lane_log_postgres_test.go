package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func fundedLaneLogFixture(t *testing.T, f *fundedLaneRuntimePGFixture, grant PaidLaneV1GrantRef, id string) (PaidLaneV1OwnerRef, Log) {
	t.Helper()
	ref, quote, body := f.owner(t, grant, id)
	_, err := f.r.Reserve(t.Context(), ref, quote, "127.0.0.1")
	require.NoError(t, err)
	_, attempt, err := f.r.PrepareFencedDispatch(t.Context(), ref, sha256.Sum256(body), "127.0.0.1")
	require.NoError(t, err)
	require.NoError(t, attempt.Send(t.Context(), body, func(context.Context, []byte) error { return nil }))
	_, _, err = f.r.Observe(t.Context(), ref, PaidLaneV1TerminalUsageProof{OutboundDigest: sha256.Sum256(body),
		TerminalResponseDigest: sha256.Sum256([]byte("owned native evidence " + id)), PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15})
	require.NoError(t, err)
	_, err = f.r.Settle(t.Context(), ref)
	require.NoError(t, err)
	other, err := common.Marshal(map[string]any{"billing_source": billingLaneV1Source, "billing_status": "settlement_unconfirmed",
		"content_parts": []any{}, "admin_info": map[string]any{"billing_calculated_quota": 15}})
	require.NoError(t, err)
	log := Log{RequestId: ref.RequestID, UserId: ref.UserID, TokenId: ref.TokenID, ChannelId: 1, ModelName: "native-test", Group: "default",
		CreatedAt: time.Now().Unix(), Type: LogTypeError, PromptTokens: 10, CompletionTokens: 5, Other: string(other), Content: "unconfirmed"}
	return ref, log
}

func dueFundedLaneLog(t *testing.T, f *fundedLaneRuntimePGFixture, id string) {
	t.Helper()
	result := f.admin.Table(fundedLaneLogTable).Where("request_id=?", id).Update("next_retry_at", time.Now().Unix()-1)
	require.NoError(t, result.Error)
	require.EqualValues(t, 1, result.RowsAffected)
}

func storedFundedLaneLogJob(t *testing.T, f *fundedLaneRuntimePGFixture, id string) fundedLaneLogPending {
	t.Helper()
	var job fundedLaneLogPending
	require.NoError(t, f.admin.Table(fundedLaneLogTable).Where("request_id=?", id).Take(&job).Error)
	return job
}

type fundedLaneLogMoneyState struct {
	User   User
	Token  Token
	Grant  FundedLaneV1GrantSnapshot
	Owners []BillingFinalization
	Events []billingLaneV1SettlementEvent
	Outbox []BillingProjectionEvent
}

func fundedLaneLogMoneySnapshot(t *testing.T, f *fundedLaneRuntimePGFixture, grant PaidLaneV1GrantRef) fundedLaneLogMoneyState {
	t.Helper()
	var result fundedLaneLogMoneyState
	require.NoError(t, f.admin.First(&result.User, f.user.Id).Error)
	require.NoError(t, f.admin.First(&result.Token, f.token.Id).Error)
	var err error
	result.Grant, err = f.r.SnapshotGrant(t.Context(), grant)
	require.NoError(t, err)
	require.NoError(t, f.admin.Where("user_id=?", f.user.Id).Order("request_id").Find(&result.Owners).Error)
	require.NoError(t, f.admin.Table("public.billing_lane_settlement_events_v1").Order("request_id").Find(&result.Events).Error)
	require.NoError(t, f.admin.Order("request_id").Find(&result.Outbox).Error)
	return result
}

func TestFundedLaneUsageLogPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t)
	require.NoError(t, f.admin.AutoMigrate(&Log{}))
	originalLogs := LOG_DB
	LOG_DB = f.admin
	t.Cleanup(func() { LOG_DB = originalLogs })
	grant := f.grant("usage-log-lane")
	_, err := f.r.FundGrant(t.Context(), grant, "usage-log-funding", 1000, time.Now().Add(time.Hour).Unix(), FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
	require.NoError(t, err)
	money := func(t *testing.T) fundedLaneLogMoneyState {
		t.Helper()
		return fundedLaneLogMoneySnapshot(t, f, grant)
	}
	t.Run("original_quote_corrects_display_and_ack_replay_does_not_requeue", func(t *testing.T) {
		ref, log := fundedLaneLogFixture(t, f, grant, "funded-log-correct")
		log.Other = strings.Replace(log.Other, `"billing_calculated_quota":15`, `"billing_calculated_quota":16`, 1)
		require.NoError(t, LOG_DB.Create(&log).Error)
		dueFundedLaneLog(t, f, ref.RequestID)
		before := money(t)
		root := f.admin.Begin()
		require.NoError(t, root.Error)
		t.Cleanup(func() { _ = root.Rollback().Error })
		require.NoError(t, root.Exec("SELECT id FROM public.users WHERE id=? FOR UPDATE", f.user.Id).Error)
		require.NoError(t, root.Exec("SELECT id FROM public.tokens WHERE id=? FOR UPDATE", f.token.Id).Error)
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		processed, err := f.r.ReconcileUsageLogs(ctx, 1)
		require.NoError(t, err)
		assert.Equal(t, 1, processed)
		require.NoError(t, root.Rollback().Error)
		var stored Log
		require.NoError(t, LOG_DB.First(&stored, log.Id).Error)
		assert.Equal(t, LogTypeConsume, stored.Type)
		assert.Equal(t, 15, stored.Quota)
		assert.Empty(t, stored.Content)
		var other map[string]any
		require.NoError(t, common.UnmarshalJsonStr(stored.Other, &other))
		assert.Equal(t, "settled", other["billing_status"])
		assert.NotContains(t, other, "content_parts")
		admin := other[logOtherAdminInfoKey].(map[string]any)
		assert.EqualValues(t, 16, admin["billing_calculated_quota"])
		assert.Equal(t, true, admin["billing_original_quote_correction"])
		assert.Equal(t, "required", admin["billing_quota_data_reconciliation"])
		assert.Equal(t, before, money(t))
		var pending int64
		require.NoError(t, f.admin.Table(fundedLaneLogTable).Where("request_id=?", ref.RequestID).Count(&pending).Error)
		assert.Zero(t, pending)
		_, err = f.r.RecoverSettlement(t.Context(), ref)
		require.NoError(t, err)
		require.NoError(t, f.admin.Table(fundedLaneLogTable).Where("request_id=?", ref.RequestID).Count(&pending).Error)
		assert.Zero(t, pending, "settlement replay cannot recreate an acknowledged log job")
	})
	t.Run("missing_log_retries_until_original_arrives", func(t *testing.T) {
		ref, log := fundedLaneLogFixture(t, f, grant, "funded-log-late")
		dueFundedLaneLog(t, f, ref.RequestID)
		before := money(t)
		processed, err := f.r.ReconcileUsageLogs(t.Context(), 1)
		require.Error(t, err)
		assert.Equal(t, 1, processed)
		job := storedFundedLaneLogJob(t, f, ref.RequestID)
		assert.Equal(t, "log_missing", job.LastErrorCode)
		assert.Equal(t, 1, job.Attempts)
		assert.Greater(t, job.NextRetryAt, time.Now().Unix())
		var logs int64
		require.NoError(t, LOG_DB.Model(&Log{}).Where("request_id=?", ref.RequestID).Count(&logs).Error)
		assert.Zero(t, logs, "the reconciler cannot synthesize a missing display log")
		require.NoError(t, LOG_DB.Create(&log).Error)
		dueFundedLaneLog(t, f, ref.RequestID)
		_, err = f.r.ReconcileUsageLogs(t.Context(), 1)
		require.NoError(t, err)
		assert.Equal(t, before, money(t))
	})
	t.Run("display_commit_before_queue_ack_is_idempotent", func(t *testing.T) {
		ref, log := fundedLaneLogFixture(t, f, grant, "funded-log-ack")
		require.NoError(t, LOG_DB.Create(&log).Error)
		dueFundedLaneLog(t, f, ref.RequestID)
		var first atomic.Bool
		const hook = "funded-log-ack-failure"
		callbacks := f.r.maintenance.main.Callback().Delete()
		require.NoError(t, callbacks.Before("gorm:delete").Register(hook, func(tx *gorm.DB) {
			if strings.HasSuffix(tx.Statement.Table, "billing_lane_log_pending_v1") && first.CompareAndSwap(false, true) {
				tx.AddError(errors.New("owned queue acknowledgement failure"))
			}
		}))
		t.Cleanup(func() { require.NoError(t, callbacks.Remove(hook)) })
		_, err := f.r.ReconcileUsageLogs(t.Context(), 1)
		require.Error(t, err)
		require.True(t, first.Load())
		var written Log
		require.NoError(t, LOG_DB.First(&written, log.Id).Error)
		assert.Equal(t, LogTypeConsume, written.Type)
		assert.Equal(t, 15, written.Quota)
		assert.Equal(t, 1, storedFundedLaneLogJob(t, f, ref.RequestID).Attempts)
		dueFundedLaneLog(t, f, ref.RequestID)
		_, err = f.r.ReconcileUsageLogs(t.Context(), 1)
		require.NoError(t, err)
		var replayed Log
		require.NoError(t, LOG_DB.First(&replayed, log.Id).Error)
		assert.Equal(t, written, replayed)
	})
	for _, poison := range []string{"user", "token", "channel", "model", "group", "prompt", "completion", "stream", "source", "duplicate"} {
		t.Run("reject_log_"+poison, func(t *testing.T) {
			ref, log := fundedLaneLogFixture(t, f, grant, "funded-log-poison-"+poison)
			switch poison {
			case "user":
				log.UserId++
			case "token":
				log.TokenId++
			case "channel":
				log.ChannelId++
			case "model":
				log.ModelName += "-other"
			case "group":
				log.Group += "-other"
			case "prompt":
				log.PromptTokens++
			case "completion":
				log.CompletionTokens++
			case "stream":
				log.IsStream = true
			case "source":
				log.Other = strings.Replace(log.Other, billingLaneV1Source, "wallet", 1)
			}
			require.NoError(t, LOG_DB.Create(&log).Error)
			if poison == "duplicate" {
				duplicate := log
				duplicate.Id = 0
				require.NoError(t, LOG_DB.Create(&duplicate).Error)
			}
			dueFundedLaneLog(t, f, ref.RequestID)
			before := money(t)
			_, err := f.r.ReconcileUsageLogs(t.Context(), 1)
			require.Error(t, err)
			job := storedFundedLaneLogJob(t, f, ref.RequestID)
			assert.Zero(t, job.NextRetryAt, "conflicting records remain parked, outside the due scan")
			assert.NotEmpty(t, job.LastErrorCode)
			var stored Log
			require.NoError(t, LOG_DB.First(&stored, log.Id).Error)
			assert.Equal(t, log, stored)
			assert.Equal(t, before, money(t))
		})
	}
	t.Run("queue_is_not_financial_authority", func(t *testing.T) {
		ref, quote, _ := f.owner(t, grant, "funded-log-forged-queue")
		_, err := f.r.Reserve(t.Context(), ref, quote, "127.0.0.1")
		require.NoError(t, err)
		now := time.Now().Unix()
		require.NoError(t, f.admin.Table(fundedLaneLogTable).Create(&fundedLaneLogPending{RequestID: ref.RequestID, NextRetryAt: now - 1, CreatedAt: now, UpdatedAt: now}).Error)
		before := money(t)
		_, err = f.r.ReconcileUsageLogs(t.Context(), 1)
		require.Error(t, err)
		assert.Equal(t, before, money(t))
		job := storedFundedLaneLogJob(t, f, ref.RequestID)
		assert.Equal(t, "financial_evidence", job.LastErrorCode)
		assert.Zero(t, job.NextRetryAt)
	})
	t.Run("bounded_claims_can_run_concurrently", func(t *testing.T) {
		for i := range 2 {
			ref, log := fundedLaneLogFixture(t, f, grant, fmt.Sprintf("funded-log-parallel-%d", i))
			require.NoError(t, LOG_DB.Create(&log).Error)
			dueFundedLaneLog(t, f, ref.RequestID)
		}
		before := money(t)
		var workers sync.WaitGroup
		results := make(chan struct {
			count int
			err   error
		}, 2)
		for range 2 {
			workers.Go(func() {
				count, err := f.r.ReconcileUsageLogs(t.Context(), 1)
				results <- struct {
					count int
					err   error
				}{count, err}
			})
		}
		workers.Wait()
		close(results)
		total := 0
		for result := range results {
			require.NoError(t, result.err)
			total += result.count
		}
		assert.Equal(t, 2, total)
		assert.Equal(t, before, money(t))
	})
	t.Run("round_with_insufficient_budget_does_not_claim", func(t *testing.T) {
		ref, log := fundedLaneLogFixture(t, f, grant, "funded-log-short-round")
		require.NoError(t, LOG_DB.Create(&log).Error)
		dueFundedLaneLog(t, f, ref.RequestID)
		before, original := money(t), storedFundedLaneLogJob(t, f, ref.RequestID)
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		count, err := f.r.ReconcileUsageLogs(ctx, 1)
		require.NoError(t, err, "ending a round before its budget expires is not a display failure")
		assert.Zero(t, count)
		assert.Equal(t, original, storedFundedLaneLogJob(t, f, ref.RequestID))
		assert.Equal(t, before, money(t))
		count, err = f.r.ReconcileUsageLogs(t.Context(), 1)
		require.NoError(t, err)
		assert.Equal(t, 1, count, "the unchanged original due job remains claimable")
	})
	t.Run("expired_round_records_retry_for_its_acknowledged_claim", func(t *testing.T) {
		ref, log := fundedLaneLogFixture(t, f, grant, "funded-log-round-deadline")
		require.NoError(t, LOG_DB.Create(&log).Error)
		dueFundedLaneLog(t, f, ref.RequestID)
		before := money(t)
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		var held atomic.Bool
		const hook = "funded-log-expire-after-claim"
		callbacks := LOG_DB.Callback().Query()
		require.NoError(t, callbacks.Before("gorm:query").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "logs" && held.CompareAndSwap(false, true) {
				// Claim and its immutable evidence have actually committed.
				// Expire the real round before its original display lookup.
				<-ctx.Done()
			}
		}))
		t.Cleanup(func() { require.NoError(t, callbacks.Remove(hook)) })
		count, err := f.r.ReconcileUsageLogs(ctx, 1)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.True(t, held.Load())
		assert.Equal(t, 1, count)
		assert.Contains(t, err.Error(), "stage=reconcile code=context_deadline")
		job := storedFundedLaneLogJob(t, f, ref.RequestID)
		assert.Equal(t, 1, job.Attempts)
		assert.Equal(t, "context_deadline", job.LastErrorCode)
		assert.Equal(t, int64(2), job.NextRetryAt-job.UpdatedAt,
			"the independent finish commits the normal first retry, not a stranded 30-second claim lease")
		var unchanged Log
		require.NoError(t, LOG_DB.First(&unchanged, log.Id).Error)
		assert.Equal(t, log, unchanged)
		assert.Equal(t, before, money(t))
		dueFundedLaneLog(t, f, ref.RequestID)
		count, err = f.r.ReconcileUsageLogs(t.Context(), 1)
		require.NoError(t, err)
		assert.Equal(t, 1, count)
		assert.Equal(t, before, money(t))
	})
	t.Run("display_commit_can_ack_after_the_round_is_cancelled", func(t *testing.T) {
		ref, log := fundedLaneLogFixture(t, f, grant, "funded-log-committed-cancel")
		require.NoError(t, LOG_DB.Create(&log).Error)
		dueFundedLaneLog(t, f, ref.RequestID)
		before := money(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var committed atomic.Bool
		const hook = "funded-log-cancel-after-display-commit"
		callbacks := LOG_DB.Callback().Update()
		require.NoError(t, callbacks.After("gorm:commit_or_rollback_transaction").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "logs" && tx.Error == nil && tx.RowsAffected == 1 && committed.CompareAndSwap(false, true) {
				cancel() // The actual PostgreSQL display COMMIT has returned.
			}
		}))
		t.Cleanup(func() { require.NoError(t, callbacks.Remove(hook)) })
		count, err := f.r.ReconcileUsageLogs(ctx, 1)
		require.NoError(t, err)
		require.ErrorIs(t, ctx.Err(), context.Canceled)
		require.True(t, committed.Load())
		assert.Equal(t, 1, count)
		var written Log
		require.NoError(t, LOG_DB.First(&written, log.Id).Error)
		assert.Equal(t, LogTypeConsume, written.Type)
		assert.Equal(t, 15, written.Quota)
		var pending int64
		require.NoError(t, f.admin.Table(fundedLaneLogTable).Where("request_id=?", ref.RequestID).Count(&pending).Error)
		assert.Zero(t, pending, "known committed display is acknowledged with the exact original claim")
		assert.Equal(t, before, money(t))
	})
	t.Run("unknown_display_commit_rereads_original_log_before_ack", func(t *testing.T) {
		ref, log := fundedLaneLogFixture(t, f, grant, "funded-log-display-unknown")
		require.NoError(t, LOG_DB.Create(&log).Error)
		dueFundedLaneLog(t, f, ref.RequestID)
		before := money(t)
		var updates atomic.Int32
		const hook = "funded-log-lose-display-commit-ack"
		callbacks := LOG_DB.Callback().Update()
		require.NoError(t, callbacks.After("gorm:commit_or_rollback_transaction").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "logs" && tx.Error == nil && tx.RowsAffected == 1 && updates.Add(1) == 1 {
				// SQL and COMMIT remain real; only their acknowledgement is lost.
				tx.AddError(errLaneFixtureCommitACK)
			}
		}))
		t.Cleanup(func() { require.NoError(t, callbacks.Remove(hook)) })
		count, err := f.r.ReconcileUsageLogs(t.Context(), 1)
		require.ErrorIs(t, err, errLaneFixtureCommitACK)
		assert.Equal(t, 1, count)
		assert.Contains(t, err.Error(), "stage=reconcile code=storage_unavailable")
		assert.NotContains(t, err.Error(), errLaneFixtureCommitACK.Error(), "operational summary must not expose underlying database text")
		job := storedFundedLaneLogJob(t, f, ref.RequestID)
		assert.Equal(t, 1, job.Attempts)
		assert.Equal(t, "storage_unavailable", job.LastErrorCode)
		var committed Log
		require.NoError(t, LOG_DB.First(&committed, log.Id).Error)
		require.Equal(t, LogTypeConsume, committed.Type)
		require.Equal(t, 15, committed.Quota)
		dueFundedLaneLog(t, f, ref.RequestID)
		count, err = f.r.ReconcileUsageLogs(t.Context(), 1)
		require.NoError(t, err)
		assert.Equal(t, 1, count)
		assert.EqualValues(t, 1, updates.Load(), "original-ID readback acknowledges an already committed display without a second UPDATE")
		var replayed Log
		require.NoError(t, LOG_DB.First(&replayed, log.Id).Error)
		assert.Equal(t, committed, replayed)
		assert.Equal(t, before, money(t))
	})
	t.Run("unknown_claim_commit_preserves_original_natural_lease", func(t *testing.T) {
		ref, log := fundedLaneLogFixture(t, f, grant, "funded-log-claim-unknown")
		require.NoError(t, LOG_DB.Create(&log).Error)
		dueFundedLaneLog(t, f, ref.RequestID)
		before := money(t)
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
		r, err := NewFundedLaneRuntimeV1(t.Context(), f.r.main, f.cfg)
		require.NoError(t, err)
		require.NoError(t, r.ConfigureMaintenancePool(t.Context(), db))
		fault.mode.Store(2)
		count, err := r.ReconcileUsageLogs(t.Context(), 1)
		require.ErrorIs(t, err, errLaneFixtureCommitACK)
		require.True(t, fault.applied.Load(), "the original claim transaction actually committed")
		assert.Zero(t, count, "an unacknowledged claim never authorizes a log correction")
		assert.Contains(t, err.Error(), "stage=claim code=storage_unavailable")
		job := storedFundedLaneLogJob(t, f, ref.RequestID)
		assert.Equal(t, 1, job.Attempts)
		assert.Equal(t, int64(30), job.NextRetryAt-job.UpdatedAt)
		assert.Empty(t, job.LastErrorCode)
		count, err = r.ReconcileUsageLogs(t.Context(), 1)
		require.NoError(t, err)
		assert.Zero(t, count, "the second worker cannot claim the original lease early")
		assert.Equal(t, job, storedFundedLaneLogJob(t, f, ref.RequestID))
		var unchanged Log
		require.NoError(t, LOG_DB.First(&unchanged, log.Id).Error)
		assert.Equal(t, log, unchanged)
		assert.Equal(t, before, money(t))
	})
}

func TestFundedLaneUsageLogBatchPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t)
	require.NoError(t, f.admin.AutoMigrate(&Log{}))
	originalLogs := LOG_DB
	LOG_DB = f.admin
	t.Cleanup(func() { LOG_DB = originalLogs })
	grant := f.grant("usage-log-batch-lane")
	_, err := f.r.FundGrant(t.Context(), grant, "usage-log-batch-funding", 1000, time.Now().Add(time.Hour).Unix(), FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
	require.NoError(t, err)
	makeLogs := func(t *testing.T, prefix string, count int, settled bool) []Log {
		t.Helper()
		logs := make([]Log, 0, count)
		for i := range count {
			ref, log := fundedLaneLogFixture(t, f, grant, fmt.Sprintf("%s-%02d", prefix, i))
			if settled {
				log.Type, log.Quota, log.Content = LogTypeConsume, 15, ""
				log.Other = strings.Replace(log.Other, "settlement_unconfirmed", "settled", 1)
			}
			require.NoError(t, LOG_DB.Create(&log).Error)
			dueFundedLaneLog(t, f, ref.RequestID)
			logs = append(logs, log)
		}
		return logs
	}
	assertNoJob := func(t *testing.T, id string) {
		t.Helper()
		var count int64
		require.NoError(t, f.admin.Table(fundedLaneLogTable).Where("request_id=?", id).Count(&count).Error)
		assert.Zero(t, count)
	}
	t.Run("eight_job_bound_shares_two_transactions_and_keeps_each_original_log", func(t *testing.T) {
		logs := makeLogs(t, "funded-batch-bound", 9, true)
		before := fundedLaneLogMoneySnapshot(t, f, grant)
		var leaseRows, ackRows []int64
		transactions := map[*sql.Tx]bool{}
		recordTransaction := func(tx *gorm.DB) {
			if native, ok := tx.Statement.ConnPool.(*sql.Tx); ok {
				transactions[native] = true
			}
		}
		const hook = "funded-log-batch-bound"
		callbacks := f.r.maintenance.main.Callback()
		require.NoError(t, callbacks.Query().After("gorm:query").Register(hook, recordTransaction))
		require.NoError(t, callbacks.Update().After("gorm:update").Register(hook, func(tx *gorm.DB) {
			recordTransaction(tx)
			if strings.HasSuffix(tx.Statement.Table, "billing_lane_log_pending_v1") && tx.Error == nil {
				leaseRows = append(leaseRows, tx.RowsAffected)
			}
		}))
		require.NoError(t, callbacks.Delete().After("gorm:delete").Register(hook, func(tx *gorm.DB) {
			recordTransaction(tx)
			if strings.HasSuffix(tx.Statement.Table, "billing_lane_log_pending_v1") && tx.Error == nil {
				ackRows = append(ackRows, tx.RowsAffected)
			}
		}))
		t.Cleanup(func() {
			require.NoError(t, callbacks.Query().Remove(hook))
			require.NoError(t, callbacks.Update().Remove(hook))
			require.NoError(t, callbacks.Delete().Remove(hook))
		})
		count, err := f.r.ReconcileUsageLogs(t.Context(), 9)
		require.NoError(t, err)
		assert.Equal(t, 9, count)
		assert.Equal(t, []int64{8, 1}, leaseRows, "one bounded lease write per actual batch")
		assert.Equal(t, []int64{8, 1}, ackRows, "one original-tuple ACK per actual batch")
		assert.Len(t, transactions, 4, "two real PG transactions for each of the two batches")
		for _, log := range logs {
			var stored Log
			require.NoError(t, LOG_DB.First(&stored, log.Id).Error)
			assert.Equal(t, log, stored)
			assertNoJob(t, log.RequestId)
		}
		assert.Equal(t, before, fundedLaneLogMoneySnapshot(t, f, grant))
	})
	t.Run("bad_financial_or_display_evidence_does_not_poison_neighbours", func(t *testing.T) {
		logs := makeLogs(t, "funded-batch-poison", 3, false)
		poison := &logs[1]
		poison.TokenId++
		require.NoError(t, LOG_DB.Model(&Log{}).Where("id=?", poison.Id).Update("token_id", poison.TokenId).Error)
		ref, quote, _ := f.owner(t, grant, "funded-batch-forged-queue")
		_, err := f.r.Reserve(t.Context(), ref, quote, "127.0.0.1")
		require.NoError(t, err)
		now := time.Now().Unix()
		require.NoError(t, f.admin.Table(fundedLaneLogTable).Create(&fundedLaneLogPending{RequestID: ref.RequestID, NextRetryAt: now - 1, CreatedAt: now, UpdatedAt: now}).Error)
		before := fundedLaneLogMoneySnapshot(t, f, grant)
		count, err := f.r.ReconcileUsageLogs(t.Context(), 4)
		require.Error(t, err)
		assert.Equal(t, 4, count)
		financial := storedFundedLaneLogJob(t, f, ref.RequestID)
		assert.Zero(t, financial.NextRetryAt)
		assert.Equal(t, "financial_evidence", financial.LastErrorCode)
		display := storedFundedLaneLogJob(t, f, poison.RequestId)
		assert.Zero(t, display.NextRetryAt)
		assert.Equal(t, "log_identity", display.LastErrorCode)
		for i, log := range logs {
			var stored Log
			require.NoError(t, LOG_DB.First(&stored, log.Id).Error)
			if i == 1 {
				assert.Equal(t, log, stored)
			} else {
				assert.Equal(t, LogTypeConsume, stored.Type)
				assert.Equal(t, 15, stored.Quota)
				assertNoJob(t, log.RequestId)
			}
		}
		assert.Equal(t, before, fundedLaneLogMoneySnapshot(t, f, grant))
	})
	t.Run("cancellation_acks_committed_item_and_retries_every_unstarted_tail", func(t *testing.T) {
		logs := makeLogs(t, "funded-batch-cancel", 8, false)
		before := fundedLaneLogMoneySnapshot(t, f, grant)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var committed atomic.Bool
		const hook = "funded-log-batch-cancel"
		callbacks := LOG_DB.Callback().Update()
		require.NoError(t, callbacks.After("gorm:commit_or_rollback_transaction").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "logs" && tx.Error == nil && tx.RowsAffected == 1 && committed.CompareAndSwap(false, true) {
				cancel()
			}
		}))
		t.Cleanup(func() { require.NoError(t, callbacks.Remove(hook)) })
		count, err := f.r.ReconcileUsageLogs(ctx, 8)
		require.ErrorIs(t, err, context.Canceled)
		require.True(t, committed.Load())
		assert.Equal(t, 8, count)
		for i, log := range logs {
			var stored Log
			require.NoError(t, LOG_DB.First(&stored, log.Id).Error)
			if i == 0 {
				assert.Equal(t, LogTypeConsume, stored.Type)
				assert.Equal(t, 15, stored.Quota)
				assertNoJob(t, log.RequestId)
				continue
			}
			assert.Equal(t, log, stored, "the cancelled tail did not start a display write")
			job := storedFundedLaneLogJob(t, f, log.RequestId)
			assert.Equal(t, 1, job.Attempts)
			assert.Equal(t, "context_cancelled", job.LastErrorCode)
			assert.Equal(t, int64(2), job.NextRetryAt-job.UpdatedAt, "every original tail claim receives its normal retry")
			dueFundedLaneLog(t, f, log.RequestId)
		}
		count, err = f.r.ReconcileUsageLogs(t.Context(), 8)
		require.NoError(t, err)
		assert.Equal(t, 7, count)
		assert.Equal(t, before, fundedLaneLogMoneySnapshot(t, f, grant))
	})
	t.Run("one_unknown_display_commit_replays_only_that_original_id", func(t *testing.T) {
		logs := makeLogs(t, "funded-batch-display-unknown", 3, false)
		before := fundedLaneLogMoneySnapshot(t, f, grant)
		var updates atomic.Int32
		const hook = "funded-log-batch-display-unknown"
		callbacks := LOG_DB.Callback().Update()
		require.NoError(t, callbacks.After("gorm:commit_or_rollback_transaction").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "logs" && tx.Error == nil && tx.RowsAffected == 1 && updates.Add(1) == 1 {
				tx.AddError(errLaneFixtureCommitACK)
			}
		}))
		t.Cleanup(func() { require.NoError(t, callbacks.Remove(hook)) })
		count, err := f.r.ReconcileUsageLogs(t.Context(), 3)
		require.ErrorIs(t, err, errLaneFixtureCommitACK)
		assert.Equal(t, 3, count)
		for i, log := range logs {
			var stored Log
			require.NoError(t, LOG_DB.First(&stored, log.Id).Error)
			assert.Equal(t, LogTypeConsume, stored.Type)
			assert.Equal(t, 15, stored.Quota)
			if i == 0 {
				job := storedFundedLaneLogJob(t, f, log.RequestId)
				assert.Equal(t, "storage_unavailable", job.LastErrorCode)
				assert.Equal(t, 1, job.Attempts)
			} else {
				assertNoJob(t, log.RequestId)
			}
		}
		dueFundedLaneLog(t, f, logs[0].RequestId)
		count, err = f.r.ReconcileUsageLogs(t.Context(), 3)
		require.NoError(t, err)
		assert.Equal(t, 1, count)
		assert.EqualValues(t, 3, updates.Load(), "all three real COMMITs are retained; recovery only rereads the original log")
		assertNoJob(t, logs[0].RequestId)
		assert.Equal(t, before, fundedLaneLogMoneySnapshot(t, f, grant))
	})
	t.Run("competing_batches_and_stale_tuple_cannot_ack_a_new_claim", func(t *testing.T) {
		logs := makeLogs(t, "funded-batch-concurrent", 16, false)
		before := fundedLaneLogMoneySnapshot(t, f, grant)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		arrived, release := make(chan struct{}, 2), make(chan struct{})
		var releaseOnce sync.Once
		releaseWorkers := func() { releaseOnce.Do(func() { close(release) }) }
		defer releaseWorkers()
		var firstQueries atomic.Int32
		const hook = "funded-log-two-live-batches"
		callbacks := LOG_DB.Callback().Query()
		require.NoError(t, callbacks.Before("gorm:query").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "logs" && firstQueries.Add(1) <= 2 {
				arrived <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
		}))
		t.Cleanup(func() { require.NoError(t, callbacks.Remove(hook)) })
		results := make(chan struct {
			count int
			err   error
		}, 2)
		var workers sync.WaitGroup
		for range 2 {
			workers.Go(func() {
				count, err := f.r.ReconcileUsageLogs(ctx, 8)
				results <- struct {
					count int
					err   error
				}{count, err}
			})
		}
		defer func() {
			releaseWorkers()
			cancel()
			workers.Wait()
		}()
		for range 2 {
			select {
			case <-arrived:
			case <-ctx.Done():
				require.FailNow(t, "both independent eight-job claims must commit before display processing")
			}
		}
		oldA := storedFundedLaneLogJob(t, f, logs[0].RequestId)
		for _, log := range logs {
			assert.Equal(t, 1, storedFundedLaneLogJob(t, f, log.RequestId).Attempts)
		}
		// Advance only these test queue deadlines to exercise actual takeover.
		// Financial owner identities, amounts and the new claims remain original.
		for _, log := range logs[:2] {
			dueFundedLaneLog(t, f, log.RequestId)
		}
		taken, err := f.r.maintenance.claimFundedLaneLogBatch(ctx, 2)
		require.NoError(t, err)
		require.Len(t, taken, 2)
		require.Equal(t, logs[0].RequestId, taken[0].job.RequestID)
		require.Equal(t, logs[1].RequestId, taken[1].job.RequestID)
		require.Equal(t, 2, taken[0].job.Attempts)
		require.Equal(t, 2, taken[1].job.Attempts)
		releaseWorkers()
		workers.Wait()
		for range 2 {
			result := <-results
			require.NoError(t, result.err)
			assert.Equal(t, 8, result.count)
		}
		for _, claim := range taken {
			assert.Equal(t, claim.job, storedFundedLaneLogJob(t, f, claim.job.RequestID), "old workers cannot delete the new attempt")
			require.NoError(t, f.r.maintenance.reconcileFundedLaneLog(t.Context(), claim.job.RequestID, claim.evidence))
		}
		// The current B tuple shares the new attempt/lease values with A. An
		// incorrect pair of independent IN sets would wrongly delete current A.
		require.NoError(t, f.r.maintenance.finishFundedLaneLogBatch(t.Context(), []fundedLaneLogClaim{{job: oldA}, taken[1]}))
		assert.Equal(t, taken[0].job, storedFundedLaneLogJob(t, f, logs[0].RequestId))
		assertNoJob(t, logs[1].RequestId)
		require.NoError(t, f.r.maintenance.finishFundedLaneLogBatch(t.Context(), taken[:1]))
		for _, log := range logs {
			assertNoJob(t, log.RequestId)
			var stored Log
			require.NoError(t, LOG_DB.First(&stored, log.Id).Error)
			assert.Equal(t, LogTypeConsume, stored.Type)
			assert.Equal(t, 15, stored.Quota)
		}
		assert.Equal(t, before, fundedLaneLogMoneySnapshot(t, f, grant))
	})
	t.Run("unknown_batch_claim_commit_preserves_all_original_leases", func(t *testing.T) {
		logs := makeLogs(t, "funded-batch-claim-unknown", 8, false)
		before := fundedLaneLogMoneySnapshot(t, f, grant)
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
		r, err := NewFundedLaneRuntimeV1(t.Context(), f.r.main, f.cfg)
		require.NoError(t, err)
		require.NoError(t, r.ConfigureMaintenancePool(t.Context(), db))
		fault.mode.Store(2)
		count, err := r.ReconcileUsageLogs(t.Context(), 8)
		require.ErrorIs(t, err, errLaneFixtureCommitACK)
		require.True(t, fault.applied.Load())
		assert.Zero(t, count, "unknown claim COMMIT cannot authorize any display work")
		originals := make([]fundedLaneLogPending, len(logs))
		for i, log := range logs {
			originals[i] = storedFundedLaneLogJob(t, f, log.RequestId)
			assert.Equal(t, 1, originals[i].Attempts)
			assert.Equal(t, int64(30), originals[i].NextRetryAt-originals[i].UpdatedAt)
			assert.Empty(t, originals[i].LastErrorCode)
		}
		count, err = f.r.ReconcileUsageLogs(t.Context(), 8)
		require.NoError(t, err)
		assert.Zero(t, count, "a different worker must respect every original natural lease")
		for i, log := range logs {
			assert.Equal(t, originals[i], storedFundedLaneLogJob(t, f, log.RequestId))
			var stored Log
			require.NoError(t, LOG_DB.First(&stored, log.Id).Error)
			assert.Equal(t, log, stored)
		}
		assert.Equal(t, before, fundedLaneLogMoneySnapshot(t, f, grant))
	})
}
