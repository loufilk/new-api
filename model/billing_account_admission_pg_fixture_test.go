//go:build scoped_chat_original_pg_qa

package model

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/scopedchatmockqa"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Authored, not executed. This extends the real original-wallet fixture before
// its Claim step. It never sends/claims any of the additional holds. Runtime
// cannot install or modify the admission policies. The two goroutines exercise
// cross-Key competition; separate lock-wait timing is still required before a
// performance or contention claim.
func checkBillingAccountAdmissionPGFixture(t *testing.T, ctx context.Context, store *ScopedChatClaimStore, observer *sql.Conn, original User, originalKey Token) {
	t.Helper()
	if os.Getenv(billingAccountAdmissionQAEnv) == "" {
		return
	}
	require.Equal(t, billingAccountAdmissionQAValue, os.Getenv(billingAccountAdmissionQAEnv))
	require.Equal(t, 1, original.Id, "independent fixture must prepare empty user identity sequence")
	const amount, beginning = 100, 1000
	paid := func(tx *gorm.DB, r *BillingFinalization) error {
		debit, err := DebitQuotaTx(tx, LedgerEntry{UserId: r.UserID, Delta: amount, Reason: LedgerReasonBillingPreConsume,
			ReferenceType: "relay", ReferenceId: r.RequestID, RequestId: r.RequestID, IdempotencyKey: "billing:preconsume:" + r.RequestID}, AccountPaid)
		if err != nil || debit == nil || debit.Replayed || debit.OperationID <= 0 {
			return errScopedOriginalPGFixture
		}
		shares, err := WalletRequestReceiptTx(tx, r.UserID, r.RequestID)
		if err != nil || len(shares) != 1 || shares[0] != (LedgerShare{Account: AccountPaid, Amount: amount}) {
			return errScopedOriginalPGFixture
		}
		if err := ReserveBillingTokenTx(tx, r, amount, false); err != nil {
			return err
		}
		r.SourceHeld, r.TokenHeld, r.Paid = amount, amount, amount
		return nil
	}
	makePlan := func(id string, user User, key Token) (*scopedOriginalPGClaimPlan, *scopedChatReservationReceiver) {
		auth := BillingFinalization{RequestID: id, Source: "wallet", UserID: user.Id, TokenID: key.Id, TokenFingerprint: BillingTokenFingerprint(key.Key)}
		p := newScopedOriginalPGClaimPlan(t, ctx, store, auth, amount, user, key)
		r := p.receiver(t, ctx)
		r.requireAccountAdmission = true
		return p, r
	}

	// User 1 already has its original hold. A refused new hold must roll back
	// the staged wallet, finite Key, owner and original idempotency header.
	full, fullReceiver := makePlan("synthetic-admission-full", original, originalKey)
	_, denied, err := reserveBillingFinalization(ctx, full.authorization, nil, amount, paid, fullReceiver)
	require.ErrorIs(t, err, ErrBillingAccountAdmissionLimit)
	require.False(t, denied.Applied)
	require.Nil(t, denied.scopedChatFreshAck)

	user := User{Id: 2, Username: "synthetic-admission-other", AffCode: "admission-other", Status: common.UserStatusEnabled,
		Role: common.RoleCommonUser, Quota: beginning, QuotaPaid: beginning, CacheRevision: 1, AuthVersion: 1}
	keys := make([]Token, 2)
	for i := range keys {
		var bytes [32]byte
		_, err := rand.Read(bytes[:])
		require.NoError(t, err)
		keys[i] = Token{UserId: user.Id, Name: "synthetic-admission-key", Key: hex.EncodeToString(bytes[:]), Status: common.TokenStatusEnabled,
			RemainQuota: beginning, ExpiredTime: -1, CacheRevision: 1, Group: scopedchatmockqa.Group}
	}
	require.NoError(t, DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := store.checkTx(tx); err != nil {
			return err
		}
		if err := tx.Create(&user).Error; err != nil {
			return err
		}
		return tx.Create(&keys).Error
	}))
	plans := make([]*scopedOriginalPGClaimPlan, 2)
	receivers := make([]*scopedChatReservationReceiver, 2)
	for i, id := range []string{"synthetic-admission-race-a", "synthetic-admission-race-b"} {
		plans[i], receivers[i] = makePlan(id, user, keys[i])
	}
	type outcome struct {
		index   int
		held    BillingFinalization
		attempt BillingReservationAttempt
		err     error
	}
	pool, err := DB.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(4) // existing observer + two contenders, unchanged product configuration
	defer pool.SetMaxOpenConns(2)
	start, results := make(chan struct{}), make(chan outcome, 2)
	for i := range plans {
		go func() {
			<-start
			held, attempt, err := reserveBillingFinalization(ctx, plans[i].authorization, nil, amount, paid, receivers[i])
			results <- outcome{i, held, attempt, err}
		}()
	}
	close(start)
	accepted, rejected := -1, -1
	var successful outcome
	for range plans {
		result := <-results
		if result.err == nil {
			require.Equal(t, -1, accepted)
			accepted, successful = result.index, result
			require.True(t, result.attempt.Applied)
			require.NotNil(t, result.attempt.scopedChatFreshAck)
		} else {
			require.ErrorIs(t, result.err, ErrBillingAccountAdmissionLimit)
			require.False(t, result.attempt.Applied)
			require.Nil(t, result.attempt.scopedChatFreshAck)
			rejected = result.index
		}
	}
	require.NotEqual(t, -1, accepted)
	require.NotEqual(t, -1, rejected)

	// Same owner replay must not rerun callbacks or issue another fresh ACK,
	// even though the selected account has reached its outstanding limit.
	replayReceiver := plans[accepted].receiver(t, ctx)
	replayReceiver.requireAccountAdmission = true
	_, replay, err := reserveBillingFinalization(ctx, plans[accepted].authorization, nil, amount, func(*gorm.DB, *BillingFinalization) error {
		t.Error("existing owner replay invoked financial callback")
		return errScopedOriginalPGFixture
	}, replayReceiver)
	require.NoError(t, err)
	require.False(t, replay.Applied)
	require.Nil(t, replay.scopedChatFreshAck)

	// Unknown is retained as exposure. This models an original terminal state
	// transition only; it is not evidence that an upstream request was sent.
	require.NoError(t, MarkBillingDeliveryUnknown(ctx, successful.held))
	unknown, unknownReceiver := makePlan("synthetic-admission-after-unknown", user, keys[rejected])
	_, unknownAttempt, err := reserveBillingFinalization(ctx, unknown.authorization, nil, amount, paid, unknownReceiver)
	require.ErrorIs(t, err, ErrBillingAccountAdmissionLimit)
	require.Nil(t, unknownAttempt.scopedChatFreshAck)

	// Current receiver rejects zero/increase before any SQL; these are not
	// newly supported admission modes and ordinary callers remain unchanged.
	for _, target := range []int{0, amount + 1} {
		_, attempt, err := reserveBillingFinalization(ctx, plans[accepted].authorization, &successful.held, target, paid, plans[accepted].receiver(t, ctx))
		require.ErrorIs(t, err, ErrScopedChatClaimConflict)
		require.False(t, attempt.Applied)
	}

	read, err := observer.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	require.NoError(t, err)
	defer read.Rollback()
	for i, id := range []string{full.authorization.RequestID, plans[rejected].authorization.RequestID, unknown.authorization.RequestID} {
		var owners, ledger, headers int
		err := read.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM public.billing_finalizations WHERE request_id=$1),
 (SELECT count(*) FROM public.balance_ledger WHERE request_id=$1),
 (SELECT count(*) FROM public.balance_ledger_operations WHERE idempotency_key='billing:preconsume:'||$1)`, id).Scan(&owners, &ledger, &headers)
		require.NoError(t, err)
		require.Equal(t, []int{0, 0, 0}, []int{owners, ledger, headers}, "refused index %d", i)
	}
	var originalPaid, originalRemain, otherPaid, acceptedRemain, rejectedRemain, owned, journaled int
	err = read.QueryRowContext(ctx, `SELECT (SELECT quota_paid FROM public.users WHERE id=$1),
 (SELECT remain_quota FROM public.tokens WHERE id=$2), (SELECT quota_paid FROM public.users WHERE id=$3),
 (SELECT remain_quota FROM public.tokens WHERE id=$4), (SELECT remain_quota FROM public.tokens WHERE id=$5),
 (SELECT count(*) FROM public.billing_finalizations WHERE user_id=$3 AND request_id=$6 AND state=$7 AND source_held=100 AND token_held=100),
 (SELECT count(*) FROM public.scoped_chat_dispatches_v1 WHERE request_id IN ($6,$8,$9))`, original.Id, originalKey.Id, user.Id,
		keys[accepted].Id, keys[rejected].Id, successful.held.RequestID, BillingDeliveryUnknown, full.authorization.RequestID, unknown.authorization.RequestID).
		Scan(&originalPaid, &originalRemain, &otherPaid, &acceptedRemain, &rejectedRemain, &owned, &journaled)
	require.NoError(t, err)
	require.NoError(t, read.Commit())
	require.Equal(t, []int{900, 900, 900, 900, 1000, 1, 0}, []int{originalPaid, originalRemain, otherPaid, acceptedRemain, rejectedRemain, owned, journaled})
}
