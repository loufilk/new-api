package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func reserveMeasuredRefundBatchSibling(t *testing.T, f measuredRefundFixture, suffix string, tokenID int) BillingFinalization {
	t.Helper()
	var token Token
	require.NoError(t, DB.Unscoped().First(&token, tokenID).Error)
	requestID := f.owner.RequestID + suffix
	identity := BillingFinalization{RequestID: requestID, UserID: f.owner.UserID, Source: "wallet", TokenID: token.Id,
		TokenFingerprint: BillingTokenFingerprint(token.Key)}
	owner, attempt, err := ReserveBillingFinalization(t.Context(), identity, nil, 100, func(tx *gorm.DB, receipt *BillingFinalization) error {
		_, err := DebitQuotaTx(tx, LedgerEntry{UserId: receipt.UserID, Delta: 100, Reason: LedgerReasonBillingPreConsume,
			ReferenceType: "relay", ReferenceId: requestID, RequestId: requestID, IdempotencyKey: "billing:preconsume:" + requestID}, AccountPaid)
		if err != nil {
			return err
		}
		receipt.Paid, receipt.SourceHeld, receipt.TokenHeld = 100, 100, 100
		return ReserveBillingTokenTx(tx, receipt, 100, false)
	})
	require.NoError(t, err)
	require.True(t, attempt.Applied)
	return owner
}

func measuredRefundBatchPostgresFixture(t *testing.T, actuals ...int) (measuredRefundFixture, []BillingWalletRefundBatchItem) {
	t.Helper()
	require.NotEmpty(t, actuals)
	f := measuredRefundPostgresFixture(t, false)
	items := make([]BillingWalletRefundBatchItem, 0, len(actuals))
	for i, actual := range actuals {
		owner := f.owner
		if i > 0 {
			owner = reserveMeasuredRefundBatchSibling(t, f, fmt.Sprintf("-%d", i), f.owner.TokenID)
		}
		item := BillingWalletRefundBatchItem{Receipt: owner, Actual: actual, Recovery: f.recovery}
		require.NoError(t, RequestRecoverableBillingSettlement(t.Context(), owner, actual, item.Recovery))
		items = append(items, item)
	}
	return f, items
}

func TestMeasuredWalletRefundBatchPostgres(t *testing.T) {
	t.Run("continuous_receipts_one_wallet_key_and_channel_update", func(t *testing.T) {
		f, items := measuredRefundBatchPostgresFixture(t, 70, 0, 50)
		updates := map[string]int{}
		const hook = "measured-wallet-batch-update-count"
		require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
			updates[tx.Statement.Table]++
		}))
		t.Cleanup(func() { require.NoError(t, DB.Callback().Update().Remove(hook)) })
		slices.Reverse(items)
		items = append(items, items[0])
		ctx, rootLocks := WithBillingRequestLockObservation(t.Context())
		ctx, observed := WithBillingWalletRefundBatchObservation(ctx)
		results, err := SettleMeasuredWalletRefundBatch(ctx, items)
		require.NoError(t, err)
		require.Len(t, results, 3, "identical input identities must be counted once")
		measurement := observed.Snapshot()
		walletLocks, tokenLocks := rootLocks.Counts()
		assert.EqualValues(t, 1, measurement.SettlementCalls)
		assert.EqualValues(t, 1, measurement.WalletLockAcquisitions)
		assert.EqualValues(t, 1, measurement.TokenLockAcquisitions)
		assert.Equal(t, walletLocks, measurement.WalletLockAcquisitions)
		assert.Equal(t, tokenLocks, measurement.TokenLockAcquisitions)
		assert.Positive(t, measurement.SQLStatements)
		require.Len(t, measurement.Requests, 3)
		for _, request := range measurement.Requests {
			assert.InDelta(t, 1.0/3, request.WalletLockShare, 1e-12)
			assert.InDelta(t, 1.0/3, request.TokenLockShare, 1e-12)
			assert.InDelta(t, float64(measurement.SQLStatements)/3, request.SQLStatementShare, 1e-9)
		}
		assert.Equal(t, 1, updates["users"], "wallet and user usage share one final update")
		assert.Equal(t, 1, updates["tokens"])
		assert.Equal(t, 1, updates["channels"])
		state := f.money(t)
		assert.Equal(t, 880, state.User.Quota)
		assert.Equal(t, 880, state.User.QuotaPaid)
		assert.Equal(t, 120, state.User.UsedQuota)
		assert.Equal(t, 3, state.User.RequestCount)
		require.Len(t, state.Keys, 1)
		assert.Equal(t, 880, state.Keys[0].RemainQuota)
		assert.Equal(t, 120, state.Keys[0].UsedQuota)
		assert.EqualValues(t, 120, state.Channel.UsedQuota)
		require.Len(t, state.Projection, 3)
		require.Len(t, state.Operations, 6)
		require.Len(t, state.Ledger, 6)
		ids := make([]string, 0, len(results))
		for id := range results {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		before := 700
		for _, id := range ids {
			result := results[id]
			require.True(t, result.Applied)
			require.NotNil(t, result.Ledger)
			require.Len(t, result.Ledger.Rows, 1)
			row := result.Ledger.Rows[0]
			assert.Equal(t, id, row.RequestId)
			assert.Equal(t, before, row.BalanceBefore)
			assert.Equal(t, before, row.TotalBefore)
			assert.Equal(t, before+row.Delta, row.BalanceAfter)
			assert.Equal(t, before+row.Delta, row.TotalAfter)
			assert.Equal(t, result.Ledger.OperationID, row.OperationId)
			before = row.TotalAfter
		}
		assert.Equal(t, 880, before)
		replayed, err := SettleMeasuredWalletRefundBatch(ctx, items)
		require.NoError(t, err)
		for _, result := range replayed {
			assert.Equal(t, BillingWalletRefundSettlement{}, result)
		}
		replayMeasurement := observed.Snapshot()
		assert.EqualValues(t, 2, replayMeasurement.SettlementCalls)
		assert.Equal(t, measurement.WalletLockAcquisitions, replayMeasurement.WalletLockAcquisitions)
		assert.Equal(t, measurement.TokenLockAcquisitions, replayMeasurement.TokenLockAcquisitions)
		assert.Greater(t, replayMeasurement.SQLStatements, measurement.SQLStatements, "owner replay still executes its actual proof query")
		assert.Equal(t, state, f.money(t))
	})
	t.Run("already_settled_member_has_no_new_money_or_hydration", func(t *testing.T) {
		f, items := measuredRefundBatchPostgresFixture(t, 70, 60)
		first, err := SettleMeasuredWalletRefund(t.Context(), items[0].Receipt, items[0].Actual, items[0].Recovery)
		require.NoError(t, err)
		require.True(t, first.Applied)
		results, err := SettleMeasuredWalletRefundBatch(t.Context(), items)
		require.NoError(t, err)
		assert.Equal(t, BillingWalletRefundSettlement{}, results[items[0].Receipt.RequestID])
		assert.True(t, results[items[1].Receipt.RequestID].Applied)
		state := f.money(t)
		assert.Equal(t, 870, state.User.Quota)
		assert.Equal(t, 130, state.User.UsedQuota)
		assert.Equal(t, 2, state.User.RequestCount)
		require.Len(t, state.Projection, 2)
	})
	t.Run("requires_previously_committed_intent", func(t *testing.T) {
		f := measuredRefundPostgresFixture(t, false)
		before := f.money(t)
		results, err := SettleMeasuredWalletRefundBatch(t.Context(), []BillingWalletRefundBatchItem{{Receipt: f.owner, Actual: 70, Recovery: f.recovery}})
		require.Error(t, err)
		assert.Empty(t, results)
		assert.Equal(t, before, f.money(t))
		assert.Equal(t, BillingHeld, f.storedOwner(t).State)
	})
	t.Run("paid_refunds_preserve_current_bonus_expiry", func(t *testing.T) {
		f, items := measuredRefundBatchPostgresFixture(t, 70, 60)
		_, err := CreditQuota(LedgerEntry{UserId: f.owner.UserID, Account: AccountBonus, Delta: 50,
			Reason: "batch_fixture_bonus", IdempotencyKey: fmt.Sprintf("batch-fixture-bonus:%d", f.owner.UserID)})
		require.NoError(t, err)
		require.NoError(t, DB.Exec("UPDATE bonus_source_lots SET expires_at = ? WHERE user_id = ?", common.GetTimestamp()-1, f.owner.UserID).Error)
		_, err = SettleMeasuredWalletRefundBatch(t.Context(), items)
		require.NoError(t, err)
		state := f.money(t)
		assert.Equal(t, 870, state.User.Quota)
		assert.Zero(t, state.User.QuotaBonus)
		require.Len(t, state.Bonus, 1)
		assert.Zero(t, state.Bonus[0].Available)
		assert.Equal(t, 50, state.Bonus[0].Expired)
		assert.Len(t, state.Projection, 2)
	})
}

func TestMeasuredWalletRefundBatchOriginalIdentityPostgres(t *testing.T) {
	for _, mode := range []string{"distinct_keys_and_channels", "revoked", "soft_deleted", "hard_deleted", "replacement"} {
		t.Run(mode, func(t *testing.T) {
			f := measuredRefundPostgresFixture(t, false)
			key := Token{UserId: f.owner.UserID, Key: fmt.Sprintf("synthetic-batch-second-key-%d", f.owner.UserID),
				RemainQuota: 1000, Status: common.TokenStatusEnabled, ExpiredTime: -1}
			require.NoError(t, DB.Create(&key).Error)
			channel := Channel{Name: fmt.Sprintf("batch-second-channel-%d", f.owner.UserID)}
			require.NoError(t, DB.Create(&channel).Error)
			t.Cleanup(func() { require.NoError(t, DB.Delete(&channel).Error) })
			second := reserveMeasuredRefundBatchSibling(t, f, "-second", key.Id)
			recovery := f.recovery
			recovery.ChannelID = channel.Id
			items := []BillingWalletRefundBatchItem{{Receipt: f.owner, Actual: 70, Recovery: f.recovery}, {Receipt: second, Actual: 20, Recovery: recovery}}
			for _, item := range items {
				require.NoError(t, RequestRecoverableBillingSettlement(t.Context(), item.Receipt, item.Actual, item.Recovery))
			}
			switch mode {
			case "revoked":
				require.NoError(t, DB.Model(&key).Update("status", common.TokenStatusDisabled).Error)
			case "soft_deleted":
				require.NoError(t, DB.Delete(&key).Error)
			case "hard_deleted":
				require.NoError(t, DB.Unscoped().Delete(&key).Error)
			case "replacement":
				require.NoError(t, DB.Model(&key).Update("key", "synthetic-batch-replaced-credential").Error)
			}
			before := f.money(t)
			results, err := SettleMeasuredWalletRefundBatch(t.Context(), items)
			if mode == "replacement" {
				require.Error(t, err)
				assert.Empty(t, results)
				assert.Equal(t, before, f.money(t))
				return
			}
			require.NoError(t, err)
			assert.True(t, results[f.owner.RequestID].Applied)
			assert.True(t, results[second.RequestID].Applied)
			state := f.money(t)
			assert.Equal(t, 910, state.User.Quota)
			assert.Equal(t, 90, state.User.UsedQuota)
			assert.EqualValues(t, 70, state.Channel.UsedQuota)
			require.NoError(t, DB.First(&channel, channel.Id).Error)
			assert.EqualValues(t, 20, channel.UsedQuota)
			for _, token := range state.Keys {
				if token.Id == f.owner.TokenID {
					assert.Equal(t, 930, token.RemainQuota)
					assert.Equal(t, 70, token.UsedQuota)
				} else {
					assert.Equal(t, key.Id, token.Id)
					assert.Equal(t, 980, token.RemainQuota)
					assert.Equal(t, 20, token.UsedQuota)
				}
			}
			if mode == "hard_deleted" {
				assert.Len(t, state.Keys, 1)
			}
		})
	}
}

func TestMeasuredWalletRefundBatchEvidenceAndBoundsPostgres(t *testing.T) {
	for _, mode := range []string{"invalid_tail", "foreign_detail", "existing_header", "existing_projection", "wallet_bound", "user_usage_bound", "request_count_bound", "key_bound", "channel_bound", "conflicting_duplicate"} {
		t.Run(mode, func(t *testing.T) {
			f, items := measuredRefundBatchPostgresFixture(t, 70, 60)
			last := items[1]
			switch mode {
			case "invalid_tail":
				require.NoError(t, DB.Exec("UPDATE balance_ledger SET metadata = '{}' WHERE request_id = ?", last.Receipt.RequestID).Error)
			case "foreign_detail":
				var original BalanceLedger
				require.NoError(t, DB.First(&original, "request_id = ?", last.Receipt.RequestID).Error)
				original.Id = 0
				original.ReferenceId += "-foreign"
				require.NoError(t, DB.Create(&original).Error)
			case "existing_header":
				require.NoError(t, DB.Create(&BalanceLedgerOperation{IdempotencyKey: fmt.Sprintf("billing:settle_refund:%s:40", last.Receipt.RequestID),
					UserId: f.owner.UserID, Operation: "credit", OperationSignature: "orphan", TotalBefore: 800, TotalAfter: 840}).Error)
			case "existing_projection":
				e := BillingProjectionEvent{RequestID: last.Receipt.RequestID, UserID: last.Receipt.UserID, TokenID: last.Receipt.TokenID,
					Source: "wallet", ActualQuota: 60, SettledAt: common.GetTimestamp(), Version: 1, CreatedAt: common.GetTimestamp()}
				e.PayloadHash = billingProjectionHash(e)
				require.NoError(t, DB.Create(&e).Error)
			case "wallet_bound":
				require.NoError(t, DB.Model(&User{}).Where("id = ?", f.owner.UserID).Updates(map[string]any{"quota": common.MaxWalletQuota - 40, "quota_paid": common.MaxWalletQuota - 40}).Error)
			case "user_usage_bound":
				require.NoError(t, DB.Model(&User{}).Where("id = ?", f.owner.UserID).Update("used_quota", math.MaxInt-100).Error)
			case "request_count_bound":
				require.NoError(t, DB.Model(&User{}).Where("id = ?", f.owner.UserID).Update("request_count", math.MaxInt32-1).Error)
			case "key_bound":
				require.NoError(t, DB.Model(&Token{}).Where("id = ?", f.owner.TokenID).Update("remain_quota", math.MaxInt-50).Error)
			case "channel_bound":
				require.NoError(t, DB.Model(&Channel{}).Where("id = ?", f.recovery.ChannelID).Update("used_quota", math.MaxInt64-100).Error)
			case "conflicting_duplicate":
				duplicate := last
				duplicate.Actual++
				items = append(items, duplicate)
			}
			before := f.money(t)
			results, err := SettleMeasuredWalletRefundBatch(t.Context(), items)
			require.Error(t, err)
			assert.Empty(t, results)
			assert.True(t, BillingWalletRefundBatchCanSplit(err))
			assert.Equal(t, before, f.money(t), "every mutation including earlier valid items rolls back")
			for _, item := range items[:2] {
				var owner BillingFinalization
				require.NoError(t, DB.First(&owner, "request_id = ?", item.Receipt.RequestID).Error)
				assert.Equal(t, BillingSettlementReview, owner.State)
				assert.Equal(t, item.Actual, owner.ActualQuota)
			}
			if mode == "invalid_tail" {
				valid, splitErr := SettleMeasuredWalletRefundBatch(t.Context(), items[:1])
				require.NoError(t, splitErr)
				assert.True(t, valid[f.owner.RequestID].Applied, "bounded isolation lets a valid owner progress")
			}
		})
	}
	t.Run("signed_negative_counters_keep_existing_contract", func(t *testing.T) {
		f, items := measuredRefundBatchPostgresFixture(t, 70, 60)
		require.NoError(t, DB.Model(&User{}).Where("id = ?", f.owner.UserID).Updates(map[string]any{"used_quota": -5, "request_count": -2}).Error)
		require.NoError(t, DB.Model(&Channel{}).Where("id = ?", f.recovery.ChannelID).Update("used_quota", -7).Error)
		_, err := SettleMeasuredWalletRefundBatch(t.Context(), items)
		require.NoError(t, err)
		state := f.money(t)
		assert.Equal(t, 125, state.User.UsedQuota)
		assert.Equal(t, 0, state.User.RequestCount)
		assert.EqualValues(t, 123, state.Channel.UsedQuota)
	})
}

func TestMeasuredWalletRefundBatchRollbackPostgres(t *testing.T) {
	for _, table := range []string{"balance_ledger_operations", "balance_ledger", "users", "tokens", "channels", "billing_finalizations", "billing_projection_events"} {
		t.Run(table, func(t *testing.T) {
			f, items := measuredRefundBatchPostgresFixture(t, 70, 60)
			before := f.money(t)
			injected := errors.New("synthetic wallet batch write failure")
			const hook = "wallet-batch-financial-rollback"
			create := table == "balance_ledger_operations" || table == "balance_ledger" || table == "billing_projection_events"
			callback := func(tx *gorm.DB) {
				if tx.Statement.Table == table {
					tx.AddError(injected)
				}
			}
			if create {
				require.NoError(t, DB.Callback().Create().Before("gorm:create").Register(hook, callback))
			} else {
				require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(hook, callback))
			}
			remove := func() {
				if create {
					require.NoError(t, DB.Callback().Create().Remove(hook))
				} else {
					require.NoError(t, DB.Callback().Update().Remove(hook))
				}
			}
			results, err := SettleMeasuredWalletRefundBatch(t.Context(), items)
			remove()
			require.ErrorIs(t, err, injected)
			assert.Empty(t, results)
			assert.Equal(t, before, f.money(t))
			results, err = SettleMeasuredWalletRefundBatch(t.Context(), items)
			require.NoError(t, err)
			assert.True(t, results[f.owner.RequestID].Applied)
			assert.Equal(t, 870, f.money(t).User.Quota)
		})
	}
}

func TestMeasuredWalletRefundBatchOverlapPostgres(t *testing.T) {
	f, items := measuredRefundBatchPostgresFixture(t, 70, 60, 50)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type outcome struct {
		results map[string]BillingWalletRefundSettlement
		err     error
	}
	start := make(chan struct{})
	done := make(chan outcome, 3)
	for _, batch := range [][]BillingWalletRefundBatchItem{items[:2], items[1:]} {
		go func() {
			<-start
			results, err := SettleMeasuredWalletRefundBatch(ctx, batch)
			done <- outcome{results, err}
		}()
	}
	go func() {
		<-start
		item := items[1]
		result, err := SettleMeasuredWalletRefund(ctx, item.Receipt, item.Actual, item.Recovery)
		done <- outcome{map[string]BillingWalletRefundSettlement{item.Receipt.RequestID: result}, err}
	}()
	close(start)
	fresh := map[string]int{}
	for range 3 {
		select {
		case out := <-done:
			require.NoError(t, out.err)
			for id, result := range out.results {
				if result.Applied {
					fresh[id]++
				}
			}
		case <-ctx.Done():
			t.Fatal("overlapping batches and single-owner recovery did not finish")
		}
	}
	for _, item := range items {
		assert.Equal(t, 1, fresh[item.Receipt.RequestID])
	}
	state := f.money(t)
	assert.Equal(t, 820, state.User.Quota)
	assert.Equal(t, 180, state.User.UsedQuota)
	assert.Equal(t, 3, state.User.RequestCount)
	assert.Len(t, state.Projection, 3)
}

func TestMeasuredWalletRefundBatchCommitAcknowledgementPostgres(t *testing.T) {
	f, items := measuredRefundBatchPostgresFixture(t, 70, 60)
	config, err := pgx.ParseConfig(os.Getenv("TEST_MODEL_POSTGRES_DSN"))
	require.NoError(t, err)
	require.True(t, net.ParseIP(config.Host).IsLoopback())
	require.Nil(t, config.TLSConfig)
	require.Empty(t, config.Fallbacks)
	config.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	connector := &measuredRefundCommitConnector{Connector: stdlib.GetConnector(*config)}
	connector.begins.Store(1) // The batch consumes an intent committed above.
	pool := sql.OpenDB(connector)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	faultDB, err := gorm.Open(postgres.New(postgres.Config{Conn: pool, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	original := DB
	DB = faultDB
	t.Cleanup(func() { DB = original })
	results, err := SettleMeasuredWalletRefundBatch(t.Context(), items)
	require.NoError(t, err, "a fresh exact owner read confirms the committed result")
	require.True(t, connector.lost.Load())
	for _, item := range items {
		assert.Equal(t, BillingWalletRefundSettlement{}, results[item.Receipt.RequestID], "lost acknowledgement never returns fresh hydration")
	}
	DB = original
	state := f.money(t)
	assert.Equal(t, 870, state.User.Quota)
	assert.Equal(t, 130, state.User.UsedQuota)
	assert.Equal(t, 2, state.User.RequestCount)
	assert.Len(t, state.Projection, 2)
	_, err = SettleMeasuredWalletRefundBatch(t.Context(), items)
	require.NoError(t, err)
	assert.Equal(t, state, f.money(t))
}
