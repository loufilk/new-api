//go:build scoped_chat_original_pg_qa

package model

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/internal/scopedchatmockqa"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func finishScopedOriginalPGClaimCheck(t *testing.T, ctx context.Context, observer *sql.Conn, p *scopedOriginalPGClaimPlan, claim *ScopedChatCommittedClaim, held BillingFinalization, beginning int) {
	t.Helper()
	require.Zero(t, p.bound.RequestCount())
	response, err := p.bound.SendOwned(ctx, claim)
	require.NoError(t, err)
	require.NotNil(t, response)
	require.Equal(t, 1, p.bound.RequestCount())
	duplicate, err := p.bound.SendOwned(ctx, claim)
	require.Error(t, err)
	require.Nil(t, duplicate)
	require.Equal(t, 1, p.bound.RequestCount(), "attempt replay does not send a second HTTP request")

	// Copying an owner or using another context cannot claim the owned receive.
	foreign := &ScopedChatCommittedClaim{state: &scopedChatCommittedState{store: claim.state.store, receiver: claim.state.receiver, owner: claim.state.owner, row: claim.state.row}}
	require.Nil(t, scopedOriginalQAOwnedTerminal(ctx, p.bound, foreign, response))
	derived, stop := context.WithCancel(ctx)
	require.Nil(t, scopedOriginalQAOwnedTerminal(derived, p.bound, claim, response))
	stop()
	terminal := scopedOriginalQAOwnedTerminal(ctx, p.bound, claim, response)
	require.NotNil(t, terminal)
	require.Nil(t, scopedOriginalQAOwnedTerminal(ctx, p.bound, claim, response), "the received envelope is consumed once")
	observation, err := p.store.observeOwnedTerminal(ctx, claim, terminal)
	require.NoError(t, err)
	require.False(t, observation.ReviewRequired)
	require.False(t, observation.Replayed)
	// Exact finite ASCII fixture: input 47, output 12, frozen ratios .5 and 2.
	// The product observation implementation computes the amount, not this test.
	require.Equal(t, 36, observation.ActualQuota)
	_, err = p.store.observeOwnedTerminal(ctx, claim, terminal)
	require.ErrorIs(t, err, ErrScopedChatClaimConflict)

	var ready BillingFinalization
	require.NoError(t, DB.WithContext(ctx).Where("request_id=?", held.RequestID).Take(&ready).Error)
	require.Equal(t, BillingSettlementReview, ready.State)
	require.Equal(t, observation.ActualQuota, ready.ActualQuota)
	recovery, err := DecodeBillingSettlementRecovery(ready)
	require.NoError(t, err)
	require.Equal(t, []string{"paid"}, recovery.AccountOrder)
	require.Equal(t, scopedchatmockqa.Channel, recovery.ChannelID)

	// Exercise the existing original terminal-owner transaction and original
	// wallet refund allocator, Key delta, and usage counters. This is the lower
	// accounting contract, NOT service.RecoverBillingSettlements scheduling or
	// its funding-factory registration, which cannot be imported into model.
	callbacks := 0
	actual := ready.ActualQuota
	refund := ready.PreConsumed - actual
	require.Positive(t, refund)
	apply := func(tx *gorm.DB) error {
		callbacks++
		result, shares, err := CreditWalletRefundTx(tx, LedgerEntry{UserId: ready.UserID, Account: AccountPaid, Reason: LedgerReasonBillingSettle,
			ReferenceType: "relay", ReferenceId: ready.RequestID, RequestId: ready.RequestID,
			IdempotencyKey: fmt.Sprintf("billing:settle_refund:%s:%d", ready.RequestID, refund)}, refund)
		if err != nil {
			return err
		}
		if result == nil || result.Replayed || len(shares) != 1 || shares[0] != (LedgerShare{Account: AccountPaid, Amount: actual}) {
			return errScopedOriginalPGFixture
		}
		if err := ApplyBillingTokenDeltaTx(tx, &ready, refund); err != nil {
			return err
		}
		return ApplyTaskUsageDeltaTx(tx, ready.UserID, recovery.ChannelID, actual, 1)
	}
	applied, err := RecoverBillingFinalization(ctx, ready, actual, recovery, apply)
	require.NoError(t, err)
	require.True(t, applied)
	replayed, err := RecoverBillingFinalization(ctx, ready, actual, recovery, apply)
	require.NoError(t, err)
	require.False(t, replayed)
	require.Equal(t, 1, callbacks, "settled owner replay cannot move funds or usage a second time")
	require.Equal(t, 1, p.bound.RequestCount())

	read, err := observer.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	require.NoError(t, err)
	defer read.Rollback()
	var state, journal string
	var observed, paid, keyRemain, keyUsed, userUsed, requests, channelUsed, rows, headers, net int
	err = read.QueryRowContext(ctx, `SELECT f.state,j.state,f.actual_quota,u.quota_paid,k.remain_quota,k.used_quota,u.used_quota,u.request_count,c.used_quota,
 (SELECT count(*) FROM public.balance_ledger WHERE request_id=f.request_id),
 (SELECT count(DISTINCT o.id) FROM public.balance_ledger_operations o JOIN public.balance_ledger l ON l.operation_id=o.id AND l.user_id=o.user_id WHERE l.request_id=f.request_id),
 (SELECT coalesce(sum(delta),0) FROM public.balance_ledger WHERE request_id=f.request_id)
 FROM public.billing_finalizations f JOIN public.scoped_chat_dispatches_v1 j ON j.request_id=f.request_id
 JOIN public.users u ON u.id=f.user_id JOIN public.tokens k ON k.id=f.token_id AND k.user_id=f.user_id
 JOIN public.channels c ON c.id=$2 WHERE f.request_id=$1`, held.RequestID, recovery.ChannelID).
		Scan(&state, &journal, &observed, &paid, &keyRemain, &keyUsed, &userUsed, &requests, &channelUsed, &rows, &headers, &net)
	require.NoError(t, err)
	require.NoError(t, read.Commit())
	require.Equal(t, BillingSettled, state)
	require.Equal(t, "observed", journal)
	require.Equal(t, actual, observed)
	require.Equal(t, beginning-p.reserved-actual, paid, "separate canceled request still owns its 100-unit hold")
	require.Equal(t, paid, keyRemain)
	require.Equal(t, p.reserved+actual, keyUsed)
	require.Equal(t, actual, userUsed)
	require.Equal(t, actual, channelUsed)
	require.Equal(t, 1, requests)
	require.Equal(t, 2, rows)
	require.Equal(t, 2, headers)
	require.Equal(t, -actual, net)
}
