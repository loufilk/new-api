package model

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func selectedWalletGatePGFixture(t *testing.T) (*gorm.DB, *gorm.DB, string) {
	t.Helper()
	// Reuse the existing owned, random PG18.6 database and restricted LOGIN.
	// Replace only its two minimal fixture tables with the actual model schema;
	// the policy stays owned elsewhere and SELECT-only for the runtime role.
	admin, runtime, role := billingAdmissionQualifiedPGFixture(t)
	require.True(t, common.UsingMainDatabase(common.DatabaseTypePostgreSQL))
	require.Nil(t, billingAdmissionRuntimeState.Load())
	require.NoError(t, admin.Exec("DROP TABLE public.billing_finalizations,public.users").Error)
	require.NoError(t, admin.AutoMigrate(&User{}, &Token{}, &Channel{}, &BillingFinalization{}, &BalanceLedgerOperation{}, &BalanceLedger{}))
	require.NoError(t, admin.AutoMigrate(BonusSourceModels()...))
	require.NoError(t, MigrateBillingProjection(t.Context(), admin))
	tables, err := admin.Migrator().GetTables()
	require.NoError(t, err)
	for _, table := range tables {
		if table != "billing_account_admission_policies" {
			require.NoError(t, admin.Exec(fmt.Sprintf("GRANT SELECT,INSERT,UPDATE,DELETE ON TABLE public.%q TO %s", table, role)).Error)
		}
	}
	require.NoError(t, admin.Exec("GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO "+role).Error)
	original := DB
	DB = runtime
	t.Cleanup(func() { DB = original })
	t.Setenv("BILLING_SHADOW_PROJECTION_ENABLED", "true")
	pool, err := runtime.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(8)
	pool.SetMaxIdleConns(8)
	return admin, runtime, role
}

func selectedWalletGateReserve(ctx context.Context, authorization BillingFinalization, policy BillingAccountAdmissionPolicy, amount int, called *atomic.Int32) (BillingFinalization, BillingReservationAttempt, error) {
	return ReserveBillingFinalizationWithAccountAdmission(ctx, authorization, nil, amount, policy, func(tx *gorm.DB, owner *BillingFinalization) error {
		if called != nil {
			called.Add(1)
		}
		ledger, err := DebitQuotaTx(tx, LedgerEntry{UserId: owner.UserID, Delta: amount,
			Reason: LedgerReasonBillingPreConsume, ReferenceType: "relay", ReferenceId: owner.RequestID,
			RequestId: owner.RequestID, IdempotencyKey: "billing:preconsume:" + owner.RequestID}, AccountPaid)
		if err != nil {
			return err
		}
		for _, row := range ledger.Rows {
			owner.Paid -= row.Delta
		}
		if err := ReserveBillingTokenTx(tx, owner, amount, false); err != nil {
			return err
		}
		owner.SourceHeld, owner.TokenHeld = amount, amount
		return nil
	})
}

func TestSelectedWalletTransactionGatePostgres(t *testing.T) {
	admin, runtime, role := selectedWalletGatePGFixture(t)
	seed := func(name string) (BillingFinalization, BillingAccountAdmissionPolicy) {
		user := User{Username: name, AffCode: name, Quota: 1000, QuotaPaid: 1000, Status: common.UserStatusEnabled}
		require.NoError(t, admin.Create(&user).Error)
		key := Token{UserId: user.Id, Key: "synthetic-" + name, RemainQuota: 1000, Status: common.TokenStatusEnabled, ExpiredTime: -1}
		require.NoError(t, admin.Create(&key).Error)
		policy := BillingAccountAdmissionPolicy{UserID: user.Id, Enabled: true, MaxPending: 32, MaxReservedQuota: 1000, Revision: 1}
		require.NoError(t, admin.Exec("INSERT INTO public.billing_account_admission_policies VALUES(?,true,32,1000,1)", user.Id).Error)
		return BillingFinalization{RequestID: name, UserID: user.Id, Source: "wallet", TokenID: key.Id, TokenFingerprint: BillingTokenFingerprint(key.Key)}, policy
	}
	hot, policy := seed("wallet-gate-hot")
	ordinary, ordinaryPolicy := seed("wallet-gate-control")
	held, attempt, err := selectedWalletGateReserve(t.Context(), hot, policy, 100, nil)
	require.NoError(t, err)
	require.True(t, attempt.Applied)
	peer := hot
	peer.RequestID = "wallet-gate-independent-intent"
	peerHeld, attempt, err := selectedWalletGateReserve(t.Context(), peer, policy, 100, nil)
	require.NoError(t, err)
	require.True(t, attempt.Applied)
	recovery := BillingSettlementRecovery{Version: 1, AccountOrder: []string{string(AccountPaid)}}
	pool, err := runtime.DB()
	require.NoError(t, err)
	beforePoolWaits := pool.Stats().WaitCount

	blocker := admin.WithContext(t.Context()).Begin()
	require.NoError(t, blocker.Error)
	reserveCtx, cancelReserves := context.WithCancel(t.Context())
	settleCtx, cancelSettlement := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	var manualSlots []func()
	t.Cleanup(func() {
		// Cancel blocked native statements and queued callers before restoring
		// global DB or letting the owned fixture close/drop its connections.
		cancelReserves()
		cancelSettlement()
		_ = blocker.Rollback().Error
		workers.Wait()
		for _, release := range manualSlots {
			release()
		}
	})
	require.NoError(t, blocker.Exec("SELECT id FROM public.users WHERE id = ? FOR UPDATE", hot.UserID).Error)
	var callbackCalls atomic.Int32
	type reservationResult struct {
		owner   BillingFinalization
		attempt BillingReservationAttempt
		err     error
	}
	reserved := make(chan reservationResult, 7)
	requests := make([]string, 0, 7)
	for i := range 7 {
		authorization := hot
		authorization.RequestID = fmt.Sprintf("wallet-gate-blocked-%d", i)
		requests = append(requests, authorization.RequestID)
		workers.Add(1)
		go func() {
			defer workers.Done()
			owner, attempt, err := selectedWalletGateReserve(reserveCtx, authorization, policy, 1, &callbackCalls)
			reserved <- reservationResult{owner: owner, attempt: attempt, err: err}
		}()
	}
	require.Eventually(t, func() bool {
		_, refs, active := selectedWalletGateCounts(&selectedWalletTransactions, hot.UserID)
		return refs == 7 && active == 4
	}, 5*time.Second, 5*time.Millisecond)
	type blockedBackend struct {
		PID       int `gorm:"column:pid"`
		Query     string
		WaitEvent string
	}
	var blocked []blockedBackend
	observeBlocked := func() bool {
		blocked = nil
		return admin.Raw(`SELECT pid,query,wait_event FROM pg_catalog.pg_stat_activity
 WHERE usename = ? AND datname = current_database() AND wait_event_type = 'Lock'
 AND query LIKE '%users%' AND query LIKE '%FOR UPDATE%' ORDER BY pid`, role).Scan(&blocked).Error == nil && len(blocked) == 4
	}
	require.Eventually(t, observeBlocked, 5*time.Second, 5*time.Millisecond)
	require.Equal(t, 4, pool.Stats().InUse, "only four of seven selected reservations may borrow app connections")
	seenPIDs := make(map[int]bool, len(blocked))
	for _, backend := range blocked {
		require.Positive(t, backend.PID)
		require.False(t, seenPIDs[backend.PID], "every observed waiter must be a different real backend")
		seenPIDs[backend.PID] = true
	}
	t.Logf("blocked_native_backends=%+v pool_in_use=%d", blocked, pool.Stats().InUse)

	// The same app pool can still serve another user and persist an intent for
	// this hot user while all four money-transaction slots are occupied.
	controlCtx, cancelControl := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancelControl()
	control, controlAttempt, err := selectedWalletGateReserve(controlCtx, ordinary, ordinaryPolicy, 1, nil)
	require.NoError(t, err)
	require.True(t, controlAttempt.Applied)
	require.Equal(t, BillingHeld, control.State)
	require.NoError(t, RequestRecoverableBillingSettlement(controlCtx, peerHeld, 70, recovery))
	var peerIntent BillingFinalization
	require.NoError(t, admin.First(&peerIntent, "request_id = ?", peerHeld.RequestID).Error)
	require.Equal(t, BillingSettlementReview, peerIntent.State)
	require.Equal(t, 70, peerIntent.ActualQuota)

	type settlementResult struct {
		result BillingWalletRefundSettlement
		err    error
	}
	settled := make(chan settlementResult, 1)
	workers.Add(1)
	go func() {
		defer workers.Done()
		result, err := SettleMeasuredWalletRefund(settleCtx, held, 70, recovery)
		settled <- settlementResult{result: result, err: err}
	}()
	var intent BillingFinalization
	require.Eventually(t, func() bool {
		_, refs, active := selectedWalletGateCounts(&selectedWalletTransactions, hot.UserID)
		return admin.First(&intent, "request_id = ?", held.RequestID).Error == nil &&
			intent.State == BillingSettlementReview && refs == 8 && active == 4
	}, 5*time.Second, 5*time.Millisecond)
	require.Equal(t, 70, intent.ActualQuota)
	decoded, err := DecodeBillingSettlementRecovery(intent)
	require.NoError(t, err)
	require.Equal(t, recovery, decoded)
	require.True(t, observeBlocked())
	require.Equal(t, 4, pool.Stats().InUse, "fixed refund must queue after intent COMMIT but before financial checkout")
	require.Equal(t, beforePoolWaits, pool.Stats().WaitCount, "local waiters never joined database/sql's connection queue")
	t.Logf("pool_wait_count_before=%d after_intents=%d in_use=%d", beforePoolWaits, pool.Stats().WaitCount, pool.Stats().InUse)
	cancelSettlement()
	gotSettlement := <-settled
	require.ErrorIs(t, gotSettlement.err, context.Canceled)
	require.Equal(t, BillingWalletRefundSettlement{}, gotSettlement.result)
	require.NoError(t, admin.First(&intent, "request_id = ?", held.RequestID).Error)
	require.Equal(t, BillingSettlementReview, intent.State)
	require.Equal(t, 70, intent.ActualQuota)
	require.NotEmpty(t, intent.SettlementRecovery)
	require.Positive(t, intent.NextRetryAt)

	cancelReserves()
	workers.Wait()
	for range 7 {
		got := <-reserved
		require.Error(t, got.err)
		require.False(t, got.attempt.Applied)
		require.False(t, got.attempt.FreshInitialPrepared)
		require.Equal(t, BillingFinalization{}, got.owner)
	}
	require.Zero(t, callbackCalls.Load())
	require.NoError(t, blocker.Rollback().Error)
	var remaining int64
	require.NoError(t, admin.Model(&BillingFinalization{}).Where("request_id IN ?", requests).Count(&remaining).Error)
	require.Zero(t, remaining, "canceled waiters and canceled native transactions leave no new owners")
	var user User
	var key Token
	require.NoError(t, admin.First(&user, hot.UserID).Error)
	require.NoError(t, admin.First(&key, hot.TokenID).Error)
	require.Equal(t, 800, user.Quota)
	require.Equal(t, 800, key.RemainQuota)
	users, _, _ := selectedWalletGateCounts(&selectedWalletTransactions, hot.UserID)
	require.Zero(t, users)
	require.Zero(t, pool.Stats().InUse)

	// A worker's generic recovery uses the durable measured intent even while
	// the selected inline queue is full. It retains the original generic money
	// callback, Key mutation, usage and terminal-owner transaction contract.
	for range selectedWalletTransactionLimit {
		release, err := selectedWalletTransactions.acquire(t.Context(), hot.UserID)
		require.NoError(t, err)
		manualSlots = append(manualSlots, release)
	}
	recoverCtx, cancelRecovery := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancelRecovery()
	applied, err := RecoverBillingFinalization(recoverCtx, held, 70, recovery, func(tx *gorm.DB) error {
		ledger, _, err := CreditWalletRefundTx(tx, LedgerEntry{UserId: held.UserID, Account: AccountPaid,
			Reason: LedgerReasonBillingSettle, ReferenceType: "relay", ReferenceId: held.RequestID,
			RequestId: held.RequestID, IdempotencyKey: "billing:settle_refund:" + held.RequestID + ":30"}, 30)
		if err != nil {
			return err
		}
		if ledger == nil || ledger.Replayed {
			return errors.New("unexpected recovered wallet replay")
		}
		if err := ApplyBillingTokenDeltaTx(tx, &held, 30); err != nil {
			return err
		}
		return ApplyTaskUsageDeltaTx(tx, held.UserID, recovery.ChannelID, 70, 1)
	})
	require.NoError(t, err)
	require.True(t, applied)
	for _, release := range manualSlots {
		release()
	}
	require.NoError(t, admin.First(&intent, "request_id = ?", held.RequestID).Error)
	require.Equal(t, BillingSettled, intent.State)
	require.NoError(t, admin.First(&user, hot.UserID).Error)
	require.NoError(t, admin.First(&key, hot.TokenID).Error)
	require.Equal(t, 830, user.Quota)
	require.Equal(t, 830, key.RemainQuota)
	require.Equal(t, 70, user.UsedQuota)
	require.Equal(t, 1, user.RequestCount)
	require.NoError(t, admin.Model(&BillingProjectionEvent{}).Where("request_id = ?", held.RequestID).Count(&remaining).Error)
	require.EqualValues(t, 1, remaining)
	users, _, _ = selectedWalletGateCounts(&selectedWalletTransactions, hot.UserID)
	require.Zero(t, users)
	t.Log("7 reservations: 4 native row-lock waits + 3 local waits; control hold and two hot intents committed; canceled fixed refund recovered once")

	for _, mode := range []string{"callback_error", "callback_panic"} {
		t.Run(mode, func(t *testing.T) {
			authorization := hot
			authorization.RequestID = "wallet-gate-" + mode
			injected := errors.New("synthetic wallet gate callback failure")
			invoke := func() error {
				_, _, err := ReserveBillingFinalizationWithAccountAdmission(t.Context(), authorization, nil, 1, policy,
					func(*gorm.DB, *BillingFinalization) error {
						if mode == "callback_panic" {
							panic(injected)
						}
						return injected
					})
				return err
			}
			if mode == "callback_panic" {
				require.PanicsWithValue(t, injected, func() { _ = invoke() })
			} else {
				require.ErrorIs(t, invoke(), injected)
			}
			users, _, _ := selectedWalletGateCounts(&selectedWalletTransactions, hot.UserID)
			assert.Zero(t, users, "all transaction exits release the local slot")
			require.NoError(t, admin.Model(&BillingFinalization{}).Where("request_id = ?", authorization.RequestID).Count(&remaining).Error)
			require.Zero(t, remaining)
			require.Zero(t, pool.Stats().InUse)
		})
	}
}
