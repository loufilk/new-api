package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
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

func TestFundedLaneUsageLogPostgres(t *testing.T) {
	f := newFundedLaneRuntimePGFixture(t)
	require.NoError(t, f.admin.AutoMigrate(&Log{}))
	originalLogs := LOG_DB
	LOG_DB = f.admin
	t.Cleanup(func() { LOG_DB = originalLogs })
	grant := f.grant("usage-log-lane")
	_, err := f.r.FundGrant(t.Context(), grant, "usage-log-funding", 1000, time.Now().Add(time.Hour).Unix(), FundedLaneV1GrantLimits{MaxPending: 4, MaxReservedQuota: 200})
	require.NoError(t, err)
	type moneyState struct {
		User   User
		Token  Token
		Grant  FundedLaneV1GrantSnapshot
		Owners []BillingFinalization
		Events []billingLaneV1SettlementEvent
		Outbox []BillingProjectionEvent
	}
	money := func(t *testing.T) moneyState {
		t.Helper()
		var result moneyState
		require.NoError(t, f.admin.First(&result.User, f.user.Id).Error)
		require.NoError(t, f.admin.First(&result.Token, f.token.Id).Error)
		result.Grant, err = f.r.SnapshotGrant(t.Context(), grant)
		require.NoError(t, err)
		require.NoError(t, f.admin.Where("user_id=?", f.user.Id).Order("request_id").Find(&result.Owners).Error)
		require.NoError(t, f.admin.Table("public.billing_lane_settlement_events_v1").Order("request_id").Find(&result.Events).Error)
		require.NoError(t, f.admin.Order("request_id").Find(&result.Outbox).Error)
		return result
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
}
