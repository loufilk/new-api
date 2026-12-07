package service

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/moneyport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func billingBatchServiceFixture(t *testing.T, requestID string) (*BillingSession, model.BillingWalletRefundBatchItem) {
	t.Helper()
	if os.Getenv("TEST_SERVICE_POSTGRES_DSN") == "" || !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("requires disposable PostgreSQL 18.6/18.7 service fixture")
	}
	require.NoError(t, model.DB.AutoMigrate(&model.BillingFinalization{}, &model.Ability{}, &model.Model{}, &model.Vendor{}, &model.ModelBonusEligibleAudit{}, &model.SubscriptionPlan{}))
	require.NoError(t, model.MigrateBillingProjection(t.Context(), model.DB))
	t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "true")
	s := measuredRefundLiveSession(t, requestID)
	return s, model.BillingWalletRefundBatchItem{Receipt: *s.terminalReceipt, Actual: 70, Recovery: *s.settlementRecovery}
}

func startBillingBatchServiceFixture(t *testing.T, config BillingSettlementBatchConfig) func(context.Context) error {
	t.Helper()
	stop, err := StartBillingSettlementBatcher(t.Context(), config)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		require.NoError(t, stop(ctx))
	})
	return stop
}

func awaitBillingBatchResponse(t *testing.T, responses <-chan billingSettlementBatchResponse) billingSettlementBatchResponse {
	t.Helper()
	select {
	case response := <-responses:
		return response
	case <-time.After(3 * time.Second):
		t.Fatal("accepted billing batch item did not finish")
		return billingSettlementBatchResponse{}
	}
}

func TestBillingSettlementBatchServicePostgres(t *testing.T) {
	t.Run("ordinary_native_session_flushes_low_volume_and_hydrates", func(t *testing.T) {
		s, item := billingBatchServiceFixture(t, "batch-service-low-volume")
		startBillingBatchServiceFixture(t, BillingSettlementBatchConfig{Window: 5 * time.Millisecond, Trace: true})
		var updates atomic.Int32
		const hook = "batch-service-wallet-updates"
		require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
			if tx.Statement.Table == "users" {
				updates.Add(1)
			}
		}))
		t.Cleanup(func() { require.NoError(t, model.DB.Callback().Update().Remove(hook)) })
		require.NoError(t, s.Settle(item.Actual))
		assert.EqualValues(t, 1, updates.Load(), "ordinary session reached the combined batch wallet/usage update")
		assertSettlementBalances(t, 930, 930)
		assert.Equal(t, []moneyport.AccountShare{{Account: "paid", Amount: 70}}, s.funding.(moneyport.FundingReceipt).Receipt())
		assert.Equal(t, model.BillingSettled, lifecycleOwner(t, item.Receipt.RequestID).State)
	})
	t.Run("duplicate_waiters_receive_one_fresh_result", func(t *testing.T) {
		_, item := billingBatchServiceFixture(t, "batch-service-duplicate")
		require.NoError(t, model.RequestRecoverableBillingSettlement(t.Context(), item.Receipt, item.Actual, item.Recovery))
		startBillingBatchServiceFixture(t, BillingSettlementBatchConfig{MaxBatch: 2, Window: 20 * time.Millisecond, Trace: true})
		responses := make(chan billingSettlementBatchResponse, 2)
		for range 2 {
			go func() {
				refund, accepted, err := submitBillingSettlementBatch(t.Context(), item)
				if !accepted && err == nil {
					err = errors.New("test collector refused an available slot")
				}
				responses <- billingSettlementBatchResponse{refund: refund, err: err}
			}()
		}
		fresh := 0
		for range 2 {
			response := awaitBillingBatchResponse(t, responses)
			require.NoError(t, response.err)
			if response.refund.Applied {
				fresh++
			}
		}
		assert.Equal(t, 1, fresh)
		assertSettlementBalances(t, 930, 930)
		var user model.User
		require.NoError(t, model.DB.First(&user, item.Receipt.UserID).Error)
		assert.Equal(t, 1, user.RequestCount)
		assert.Equal(t, 70, user.UsedQuota)
	})
}

func TestBillingSettlementBatchCancellationPostgres(t *testing.T) {
	for _, mode := range []string{"waiter_cancel_then_drain", "forced_stop_then_recover"} {
		t.Run(mode, func(t *testing.T) {
			_, item := billingBatchServiceFixture(t, "batch-service-"+mode)
			require.NoError(t, model.RequestRecoverableBillingSettlement(t.Context(), item.Receipt, item.Actual, item.Recovery))
			stop := startBillingBatchServiceFixture(t, BillingSettlementBatchConfig{MaxBatch: 1, MaxPending: 1, Workers: 1})
			entered, release := make(chan struct{}), make(chan struct{})
			var once atomic.Bool
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			const hook = "batch-service-controlled-owner-read"
			require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(hook, func(tx *gorm.DB) {
				if tx.Statement.Table != "billing_finalizations" || !once.CompareAndSwap(false, true) {
					return
				}
				close(entered)
				select {
				case <-release:
				case <-tx.Statement.Context.Done():
					tx.AddError(tx.Statement.Context.Err())
				}
			}))
			t.Cleanup(func() { unblock(); require.NoError(t, model.DB.Callback().Query().Remove(hook)) })
			waiter, cancel := context.WithCancel(t.Context())
			defer cancel()
			responses := make(chan billingSettlementBatchResponse, 1)
			go func() {
				refund, accepted, err := submitBillingSettlementBatch(waiter, item)
				if !accepted && err == nil {
					err = errors.New("test collector did not accept the first item")
				}
				responses <- billingSettlementBatchResponse{refund: refund, err: err}
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("collector did not start accepted money transaction")
			}
			_, accepted, err := submitBillingSettlementBatch(t.Context(), item)
			require.NoError(t, err)
			assert.False(t, accepted, "a full collector refuses before ownership")
			cancel()
			response := awaitBillingBatchResponse(t, responses)
			require.ErrorIs(t, response.err, context.Canceled)
			assert.False(t, response.refund.Applied)
			if mode == "forced_stop_then_recover" {
				stopCtx, cancelStop := context.WithCancel(context.Background())
				cancelStop()
				require.ErrorIs(t, stop(stopCtx), context.Canceled)
			} else {
				unblock()
			}
			stopCtx, cancelStop := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancelStop()
			require.NoError(t, stop(stopCtx))
			assert.Nil(t, activeBillingSettlementBatcher.Load())
			owner := lifecycleOwner(t, item.Receipt.RequestID)
			if mode == "forced_stop_then_recover" {
				assert.Equal(t, model.BillingSettlementReview, owner.State)
				assert.Equal(t, item.Actual, owner.ActualQuota)
				assert.NotEmpty(t, owner.SettlementRecovery)
				assertSettlementBalances(t, 900, 900)
				refund, err := model.SettleMeasuredWalletRefund(t.Context(), item.Receipt, item.Actual, item.Recovery)
				require.NoError(t, err)
				assert.True(t, refund.Applied, "the unchanged single-owner path recovers the durable intent")
			} else {
				assert.Equal(t, model.BillingSettled, owner.State)
			}
			assertSettlementBalances(t, 930, 930)
		})
	}
}

func TestBillingSettlementBatchPoisonIsolationPostgres(t *testing.T) {
	_, first := billingBatchServiceFixture(t, "batch-service-valid")
	requestID := "batch-service-invalid-tail"
	identity := model.BillingFinalization{RequestID: requestID, UserID: first.Receipt.UserID, Source: "wallet", TokenID: first.Receipt.TokenID,
		TokenFingerprint: first.Receipt.TokenFingerprint}
	owner, attempt, err := model.ReserveBillingFinalization(t.Context(), identity, nil, 100, func(tx *gorm.DB, receipt *model.BillingFinalization) error {
		_, err := model.DebitQuotaTx(tx, model.LedgerEntry{UserId: receipt.UserID, Delta: 100, Reason: model.LedgerReasonBillingPreConsume,
			ReferenceType: "relay", ReferenceId: requestID, RequestId: requestID, IdempotencyKey: "billing:preconsume:" + requestID}, model.AccountPaid)
		if err != nil {
			return err
		}
		receipt.Paid, receipt.SourceHeld, receipt.TokenHeld = 100, 100, 100
		return model.ReserveBillingTokenTx(tx, receipt, 100, false)
	})
	require.NoError(t, err)
	require.True(t, attempt.Applied)
	second := model.BillingWalletRefundBatchItem{Receipt: owner, Actual: 60, Recovery: first.Recovery}
	for _, item := range []model.BillingWalletRefundBatchItem{first, second} {
		require.NoError(t, model.RequestRecoverableBillingSettlement(t.Context(), item.Receipt, item.Actual, item.Recovery))
	}
	require.NoError(t, model.DB.Exec("UPDATE balance_ledger SET metadata = '{}' WHERE request_id = ?", requestID).Error)
	startBillingBatchServiceFixture(t, BillingSettlementBatchConfig{MaxBatch: 2, Window: 20 * time.Millisecond})
	type identifiedResponse struct {
		id string
		billingSettlementBatchResponse
	}
	responses := make(chan identifiedResponse, 2)
	for _, item := range []model.BillingWalletRefundBatchItem{first, second} {
		go func() {
			refund, accepted, err := submitBillingSettlementBatch(t.Context(), item)
			if !accepted && err == nil {
				err = errors.New("test collector refused an available slot")
			}
			responses <- identifiedResponse{item.Receipt.RequestID, billingSettlementBatchResponse{refund, err}}
		}()
	}
	for range 2 {
		select {
		case response := <-responses:
			if response.id == first.Receipt.RequestID {
				require.NoError(t, response.err)
				assert.True(t, response.refund.Applied)
			} else {
				require.Error(t, response.err)
				assert.False(t, response.refund.Applied)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("a bad owner blocked valid measured work")
		}
	}
	assertSettlementBalances(t, 830, 830)
	assert.Equal(t, model.BillingSettled, lifecycleOwner(t, first.Receipt.RequestID).State)
	assert.Equal(t, model.BillingSettlementReview, lifecycleOwner(t, second.Receipt.RequestID).State)
}

func TestBillingSettlementBatchConfiguration(t *testing.T) {
	for _, config := range []BillingSettlementBatchConfig{
		{MaxBatch: 9}, {MaxBatch: -1}, {Window: 100*time.Millisecond + time.Nanosecond}, {Window: -time.Millisecond},
		{MaxPending: 1}, {MaxPending: 8193}, {Workers: 17}, {TransactionTimeout: 6 * time.Second},
	} {
		stop, err := StartBillingSettlementBatcher(t.Context(), config)
		require.Error(t, err)
		assert.Nil(t, stop)
	}
	stop := startBillingBatchServiceFixture(t, BillingSettlementBatchConfig{})
	duplicate, err := StartBillingSettlementBatcher(t.Context(), BillingSettlementBatchConfig{})
	require.Error(t, err)
	assert.Nil(t, duplicate)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, stop(ctx))
}
