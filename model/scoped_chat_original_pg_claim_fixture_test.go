//go:build scoped_chat_original_pg_qa

package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"testing"

	"github.com/QuantumNous/new-api/internal/scopedchatmockqa"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Only the owned native QA path can construct this model-private adapter.
// No product route imports either half. The terminal helper eventually drives
// one closed finite fixture, never an arbitrary upstream request.
type scopedOriginalPGClaimPlan struct {
	store         *ScopedChatClaimStore
	bound         *scopedchatmockqa.Plan
	authorization BillingFinalization
	input         ScopedChatClaimInput
	reserved      int
}

func originalPGFixtureOwnerHash(t *testing.T, owner BillingFinalization) [sha256.Size]byte {
	t.Helper()
	digest, err := scopedChatOwnerDigest(owner)
	require.NoError(t, err)
	decoded, err := hex.DecodeString(digest)
	require.NoError(t, err)
	require.Len(t, decoded, sha256.Size)
	return [sha256.Size]byte(decoded)
}

func newScopedOriginalPGClaimPlan(t *testing.T, ctx context.Context, store *ScopedChatClaimStore, auth BillingFinalization, reserved int, user User, key Token) *scopedOriginalPGClaimPlan {
	t.Helper()
	// Independently known paid-only fixture source/Key balances. Compare these
	// exact planned shares to an actual acknowledged original hold later.
	planned := auth
	planned.State = BillingHeld
	planned.SourceHeld, planned.TokenHeld, planned.PreConsumed, planned.Paid = reserved, reserved, reserved, reserved
	expected := originalPGFixtureOwnerHash(t, planned)
	bound, err := scopedchatmockqa.Pin(ctx, auth.RequestID, expected)
	require.NoError(t, err)
	t.Cleanup(bound.Close)
	quote, target, err := bound.Bind(reserved, auth.RequestID, expected, []byte(scopedchatmockqa.Wire))
	require.NoError(t, err)
	in := ScopedChatClaimInput{Owner: auth, ClientIP: "127.0.0.1", Quote: quote, TargetDigest: target, TokenRevision: key.CacheRevision,
		UserRevision: user.CacheRevision, UserAuthVersion: user.AuthVersion,
		Recovery: BillingSettlementRecovery{Version: 1, AccountOrder: []string{"paid"}, ChannelID: scopedchatmockqa.Channel}}
	return &scopedOriginalPGClaimPlan{store: store, bound: bound, authorization: auth, input: in, reserved: reserved}
}

func (p *scopedOriginalPGClaimPlan) receiver(t *testing.T, ingress context.Context) *scopedChatReservationReceiver {
	t.Helper()
	binding, err := scopedChatBinding(p.input)
	require.NoError(t, err)
	invocation := newScopedChatInvocation(ingress)
	require.NotNil(t, invocation)
	return &scopedChatReservationReceiver{invocation: invocation, store: p.store, authorization: p.authorization, target: p.reserved, binding: binding}
}

func (p *scopedOriginalPGClaimPlan) fromCommittedHold(t *testing.T, held BillingFinalization, attempt BillingReservationAttempt) ScopedChatClaimInput {
	t.Helper()
	quote, target, err := p.bound.Bind(held.SourceHeld, held.RequestID, originalPGFixtureOwnerHash(t, held), []byte(scopedchatmockqa.Wire))
	require.NoError(t, err)
	require.Equal(t, p.input.Quote, quote)
	require.Equal(t, p.input.TargetDigest, target)
	in := p.input
	in.Owner, in.ReservationAttempt = held, attempt
	return in
}

func boundScopedOriginalPGClaimCheck(t *testing.T, ctx context.Context, observer *sql.Conn, p *scopedOriginalPGClaimPlan, held BillingFinalization,
	attempt, replay BillingReservationAttempt, user User, key Token, beginning int, walletAndKey func(*gorm.DB, *BillingFinalization) error) {
	t.Helper()
	in := p.fromCommittedHold(t, held, attempt)
	replayIn := in
	replayIn.ReservationAttempt = replay
	failed, err := p.store.Claim(ctx, replayIn)
	require.ErrorIs(t, err, ErrScopedChatClaimConflict)
	require.Nil(t, failed, "durable replay never becomes a fresh hold ACK")

	claim, err := p.store.Claim(ctx, in)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.NotNil(t, claim.state)
	require.False(t, claim.state.consumed.Load())
	require.Nil(t, claim.state.terminalActor.Load(), "claim ACK is not proof of a send or a receive")
	duplicate, err := p.store.Claim(ctx, in)
	require.ErrorIs(t, err, ErrScopedChatClaimConflict)
	require.Nil(t, duplicate)

	refund, err := RequestBillingRefund(ctx, held)
	require.ErrorIs(t, err, ErrBillingFinalized)
	require.Nil(t, refund)
	settled, err := SettleBillingFinalization(ctx, held, 0, func(*gorm.DB) error {
		t.Error("ordinary settlement must not execute for delivery unknown")
		return errScopedOriginalPGFixture
	})
	require.ErrorIs(t, err, ErrBillingFinalized)
	require.False(t, settled)

	cancelAuth := p.authorization
	cancelAuth.RequestID = "synthetic-scoped-canceled-claim"
	q := newScopedOriginalPGClaimPlan(t, ctx, p.store, cancelAuth, p.reserved, user, key)
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cancelHeld, cancelAttempt, err := reserveBillingFinalization(cancelCtx, cancelAuth, nil, p.reserved, walletAndKey, q.receiver(t, cancelCtx))
	require.NoError(t, err)
	require.NotNil(t, cancelAttempt.scopedChatFreshAck)
	cancelIn := q.fromCommittedHold(t, cancelHeld, cancelAttempt)
	cancel()
	canceled, err := p.store.Claim(cancelCtx, cancelIn)
	require.ErrorIs(t, err, ErrScopedChatClaimConflict)
	require.Nil(t, canceled)

	read, err := observer.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	require.NoError(t, err)
	defer read.Rollback()
	var ownerState, journalState, attemptID, ownerDigest, quoteDigest, targetDigest, recovery string
	var matches, actual, paid, remain, usage int
	err = read.QueryRowContext(ctx, `SELECT f.state, j.state, j.attempt_id, j.owner_digest, j.quote_digest, j.target_digest, f.settlement_recovery,
 f.actual_quota, u.quota_paid, k.remain_quota, k.used_quota, (SELECT count(*) FROM public.scoped_chat_dispatches_v1)
 FROM public.billing_finalizations f JOIN public.scoped_chat_dispatches_v1 j ON j.request_id=f.request_id
 JOIN public.users u ON u.id=f.user_id JOIN public.tokens k ON k.id=f.token_id AND k.user_id=f.user_id
 WHERE f.request_id=$1 AND f.user_id=$2 AND f.token_id=$3 AND f.source_held=$4 AND f.token_held=$4`, held.RequestID, user.Id, key.Id, p.reserved).
		Scan(&ownerState, &journalState, &attemptID, &ownerDigest, &quoteDigest, &targetDigest, &recovery, &actual, &paid, &remain, &usage, &matches)
	require.NoError(t, err)
	var canceledState string
	var canceledMarks int
	err = read.QueryRowContext(ctx, `SELECT f.state,(SELECT count(*) FROM public.scoped_chat_dispatches_v1 j WHERE j.request_id=f.request_id)
 FROM public.billing_finalizations f WHERE f.request_id=$1 AND f.user_id=$2 AND f.token_id=$3`, cancelAuth.RequestID, user.Id, key.Id).Scan(&canceledState, &canceledMarks)
	require.NoError(t, err)
	require.NoError(t, read.Commit())
	require.Equal(t, BillingDeliveryUnknown, ownerState)
	require.Equal(t, "claimed", journalState)
	require.Len(t, attemptID, 64)
	require.Equal(t, claim.state.row.AttemptID, attemptID)
	owner := originalPGFixtureOwnerHash(t, held)
	require.Equal(t, hex.EncodeToString(owner[:]), ownerDigest)
	require.Equal(t, claim.state.row.QuoteDigest, quoteDigest)
	require.Equal(t, hex.EncodeToString(p.input.TargetDigest[:]), targetDigest)
	require.Zero(t, actual)
	require.Empty(t, recovery)
	require.Equal(t, 1, matches)
	require.Equal(t, BillingHeld, canceledState)
	require.Zero(t, canceledMarks)
	require.Equal(t, beginning-2*p.reserved, paid)
	require.Equal(t, beginning-2*p.reserved, remain)
	require.Equal(t, 2*p.reserved, usage)
	finishScopedOriginalPGClaimCheck(t, ctx, observer, p, claim, held, beginning)
}
