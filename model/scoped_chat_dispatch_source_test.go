package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// SOURCE-ONLY / UNRUN. These fixtures check private handle mechanics and pure
// planning. They never claim a real COMMIT, authenticated ingress or PG locks.
// Model TestMain can open databases, so do not run before the global QA gate.
//
//go:embed scoped_chat_dispatch_schema.sql
var scopedChatSchemaFixture string

func scopedChatSourceInput() ScopedChatClaimInput {
	return ScopedChatClaimInput{
		Owner: BillingFinalization{RequestID: "synthetic-scoped-claim", UserID: 7, Source: "wallet", TokenID: 11,
			TokenFingerprint: strings.Repeat("a", 64), SourceHeld: 100, TokenHeld: 100, PreConsumed: 100, Paid: 100, State: BillingHeld},
		TokenRevision: 2, UserRevision: 3, UserAuthVersion: 4, ClientIP: "127.0.0.1",
		Quote: paidlanequote.Quote{Version: 1, Model: "synthetic-model", Group: "synthetic-group", GroupConfigVersion: 5,
			ChannelID: 9, ModelRatio: 1, CompletionRatio: 2, GroupRatio: 1, OutputLimit: 20, OutboundDigest: sha256.Sum256([]byte("synthetic-body"))},
		TargetDigest: sha256.Sum256([]byte("POST\nhttp://127.0.0.1/synthetic")),
		Recovery:     BillingSettlementRecovery{Version: 1, AccountOrder: []string{"paid"}, ChannelID: 9, LogExpected: true},
	}
}

func scopedChatSourceACK(t *testing.T) (context.Context, *ScopedChatClaimStore, ScopedChatClaimInput, *scopedChatFreshReservationAck) {
	t.Helper()
	previousType := common.MainDatabaseType()
	common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
	t.Cleanup(func() { common.SetMainDatabaseType(previousType) })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	pool := &sql.DB{} // identity only, never opened or queried
	db := &gorm.DB{Config: &gorm.Config{Dialector: postgres.New(postgres.Config{})}, Statement: &gorm.Statement{ConnPool: pool}}
	store := &ScopedChatClaimStore{db: db, checkTx: func(*gorm.DB) error { return nil }, writerAlive: func() bool { return true }}
	in := scopedChatSourceInput()
	binding, err := scopedChatBinding(in)
	require.NoError(t, err)
	invocation := newScopedChatInvocation(ctx)
	require.NotNil(t, invocation)
	receiver := &scopedChatReservationReceiver{invocation: invocation, store: store, authorization: in.Owner, target: in.Owner.PreConsumed, binding: binding}
	// Test-private construction, not a public issuer and not COMMIT evidence.
	receiver.reserveStarted.Store(true)
	phase, stopPhase, ok := invocation.startReservation(ctx)
	require.True(t, ok)
	ack := newScopedChatFreshReservationAck(ctx, phase, db, in.Owner, receiver)
	stopPhase()
	require.NotNil(t, ack)
	return ctx, store, in, ack
}

func TestScopedChatFreshACKRequiresPrivateReceiver(t *testing.T) {
	ctx, store, in, ack := scopedChatSourceACK(t)
	require.Nil(t, newScopedChatFreshReservationAck(ctx, nil, store.db, in.Owner, nil))
	ack.receiver.reserveStarted.Store(false)
	require.Nil(t, scopedChatRemintSourceACK(t, ctx, store, in, ack.receiver))
	attempt := BillingReservationAttempt{Applied: true, FreshInitialPrepared: true}
	require.Nil(t, attempt.scopedChatFreshAck, "public booleans cannot mint a receiver")
}

func TestScopedChatFreshACKOneUseAndExactInvocation(t *testing.T) {
	ctx, store, in, ack := scopedChatSourceACK(t)
	require.True(t, ack.consume(ctx, store, in))
	copyHandle := ack
	require.False(t, copyHandle.consume(ctx, store, in))

	ctx2, store2, in2, ack2 := scopedChatSourceACK(t)
	other, cancel := context.WithCancel(ctx2)
	defer cancel()
	require.False(t, ack2.consume(other, store2, in2), "derived context is not the exact receiver invocation")
	require.True(t, ack2.consume(ctx2, store2, in2), "foreign context must not burn the original receiver")
}

func TestScopedChatFreshACKBindsFrozenInputs(t *testing.T) {
	mutations := map[string]func(*ScopedChatClaimInput){
		"body":          func(in *ScopedChatClaimInput) { in.Quote.OutboundDigest[0] ^= 1 },
		"target":        func(in *ScopedChatClaimInput) { in.TargetDigest[0] ^= 1 },
		"price":         func(in *ScopedChatClaimInput) { in.Quote.ModelRatio++ },
		"group_price":   func(in *ScopedChatClaimInput) { in.Quote.GroupRatio++ },
		"group_version": func(in *ScopedChatClaimInput) { in.Quote.GroupConfigVersion++ },
		"route":         func(in *ScopedChatClaimInput) { in.Quote.ChannelID++ },
		"key_revision":  func(in *ScopedChatClaimInput) { in.TokenRevision++ },
		"user_revision": func(in *ScopedChatClaimInput) { in.UserRevision++ },
		"auth_version":  func(in *ScopedChatClaimInput) { in.UserAuthVersion++ },
		"client_ip":     func(in *ScopedChatClaimInput) { in.ClientIP = "127.0.0.2" },
		"recovery":      func(in *ScopedChatClaimInput) { in.Recovery.LogExpected = false },
		"output_cap":    func(in *ScopedChatClaimInput) { in.Quote.OutputLimit++ },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			ctx, store, in, ack := scopedChatSourceACK(t)
			mutate(&in)
			require.False(t, ack.consume(ctx, store, in))
		})
	}
}

func TestScopedChatManualObservationsRemainUnknown(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		mutate       func(*ScopedChatClaimInput, *scopedChatTerminalUsage)
	}{
		{"overspend", "reserved_quota_exceeded", func(in *ScopedChatClaimInput, u *scopedChatTerminalUsage) { u.PromptTokens = 101; u.TotalTokens = 101 }},
		{"output_limit", "output_limit_exceeded", func(in *ScopedChatClaimInput, u *scopedChatTerminalUsage) {
			u.CompletionTokens = 21
			u.TotalTokens = 31
		}},
		{"overflow", "quota_domain_overflow", func(in *ScopedChatClaimInput, u *scopedChatTerminalUsage) {
			in.Quote.ModelRatio = float64(common.MaxQuota) * 2
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := scopedChatSourceInput()
			u := scopedChatTerminalUsage{ResponseDigest: sha256.Sum256([]byte("synthetic-terminal")), PromptTokens: 10, TotalTokens: 10}
			tc.mutate(&in, &u)
			row, err := prepareScopedChatClaim(in)
			require.NoError(t, err)
			observed, err := planScopedChatObservation(row, in.Owner, u)
			require.NoError(t, err)
			require.Equal(t, tc.reason, observed.ReviewReason)
			state, actual, recovery := scopedChatObservationOwnerState(observed)
			require.Equal(t, BillingDeliveryUnknown, state)
			require.Zero(t, actual)
			require.Empty(t, recovery, "no executable recovery or Settle(0) admission")
		})
	}
}

func TestScopedChatBoundedObservationKeepsOriginalRecovery(t *testing.T) {
	in := scopedChatSourceInput()
	row, err := prepareScopedChatClaim(in)
	require.NoError(t, err)
	u := scopedChatTerminalUsage{ResponseDigest: sha256.Sum256([]byte("synthetic-terminal")), PromptTokens: 10, CompletionTokens: 2, TotalTokens: 12}
	observed, err := planScopedChatObservation(row, in.Owner, u)
	require.NoError(t, err)
	state, actual, recovery := scopedChatObservationOwnerState(observed)
	require.Equal(t, BillingSettlementReview, state)
	require.Equal(t, 14, actual)
	require.Equal(t, row.RecoveryJSON, recovery)
	changed := u
	changed.TotalTokens++
	_, err = planScopedChatObservation(row, in.Owner, changed)
	require.ErrorIs(t, err, ErrScopedChatClaimConflict)
}

func TestScopedChatSchemaHasNoActivationOrSecondWallet(t *testing.T) {
	require.Contains(t, scopedChatSchemaFixture, "REFERENCES public.billing_finalizations(request_id) ON DELETE RESTRICT")
	require.Contains(t, scopedChatSchemaFixture, "NOT NULL UNIQUE")
	require.NotContains(t, scopedChatSchemaFixture, "CREATE ROLE")
	require.NotContains(t, scopedChatSchemaFixture, "GRANT ")
	require.NotContains(t, scopedChatSchemaFixture, "CREATE TABLE IF NOT EXISTS")
}

func TestScopedChatFreshACKRefusesWriterLossOrCrossPool(t *testing.T) {
	ctx, store, in, ack := scopedChatSourceACK(t)
	store.writerAlive = func() bool { return false }
	require.Nil(t, scopedChatRemintSourceACK(t, ctx, store, in, ack.receiver))

	ctx2, store2, in2, ack2 := scopedChatSourceACK(t)
	store2.db.Statement.ConnPool = &sql.DB{}
	require.False(t, ack2.consume(ctx2, store2, in2))
}

func TestScopedChatConsumeBindsOriginalInvocationEvenForIdenticalWire(t *testing.T) {
	ctx, store, in, ack := scopedChatSourceACK(t)
	row, err := prepareScopedChatClaim(in)
	require.NoError(t, err)
	claim := &ScopedChatCommittedClaim{state: &scopedChatCommittedState{store: store, row: row, owner: in.Owner, receiver: ack.receiver}}
	foreign, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.ErrorIs(t, claim.Consume(foreign, in.Quote.OutboundDigest, in.TargetDigest), ErrScopedChatClaimConflict)
	require.Nil(t, claim.state.terminalActor.Load())
	require.NoError(t, claim.Consume(ctx, in.Quote.OutboundDigest, in.TargetDigest), "foreign context must not consume the original claim")

	ctx2, store2, in2, ack2 := scopedChatSourceACK(t)
	row2, err := prepareScopedChatClaim(in2)
	require.NoError(t, err)
	own := &ScopedChatCommittedClaim{state: &scopedChatCommittedState{store: store2, row: row2, owner: in2.Owner, receiver: ack2.receiver}}
	require.NoError(t, own.Consume(ctx2, in2.Quote.OutboundDigest, in2.TargetDigest))
	require.NotNil(t, own.state.terminalActor.Load())
	copyHandle := *own
	require.ErrorIs(t, copyHandle.Consume(ctx2, in2.Quote.OutboundDigest, in2.TargetDigest), ErrScopedChatClaimUnavailable)
}

func TestScopedChatRejectedBoundClaimCannotRetryCorrectedInput(t *testing.T) {
	ctx, store, in, ack := scopedChatSourceACK(t)
	in.ReservationAttempt.scopedChatFreshAck = ack
	wrong := in
	wrong.Owner.State = BillingSettled // same immutable owner digest, invalid claim state
	claim, err := store.Claim(ctx, wrong)
	require.Nil(t, claim)
	require.ErrorIs(t, err, ErrScopedChatClaimConflict)
	require.True(t, ack.claimed.Load(), "own receiver burns before state validation")
	claim, err = store.Claim(ctx, in)
	require.Nil(t, claim)
	require.ErrorIs(t, err, ErrScopedChatClaimConflict, "corrected second call cannot reach the database")
}

func TestScopedChatBoundWireMismatchBurnsClaim(t *testing.T) {
	ctx, store, in, ack := scopedChatSourceACK(t)
	row, err := prepareScopedChatClaim(in)
	require.NoError(t, err)
	claim := &ScopedChatCommittedClaim{state: &scopedChatCommittedState{store: store, row: row, owner: in.Owner, receiver: ack.receiver}}
	changed := in.Quote.OutboundDigest
	changed[0] ^= 1
	require.ErrorIs(t, claim.Consume(ctx, changed, in.TargetDigest), ErrScopedChatClaimConflict)
	require.Nil(t, claim.state.terminalActor.Load())
	require.ErrorIs(t, claim.Consume(ctx, in.Quote.OutboundDigest, in.TargetDigest), ErrScopedChatClaimUnavailable)
}

func TestScopedChatReceiverRejectsIncompatibleLegacyDatabaseMode(t *testing.T) {
	ctx, store, in, ack := scopedChatSourceACK(t)
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	require.Nil(t, scopedChatRemintSourceACK(t, ctx, store, in, ack.receiver))
	require.False(t, ack.receiver.begin(ctx, in.Owner, nil, in.Owner.PreConsumed))
	require.ErrorIs(t, lockScopedChatOriginalUserTx(nil, in.Owner), ErrScopedChatClaimUnavailable)
}

func scopedChatRemintSourceACK(t *testing.T, ctx context.Context, store *ScopedChatClaimStore, in ScopedChatClaimInput, receiver *scopedChatReservationReceiver) *scopedChatFreshReservationAck {
	t.Helper()
	phase, stop, ok := receiver.invocation.startReservation(ctx)
	require.True(t, ok)
	defer stop()
	return newScopedChatFreshReservationAck(ctx, phase, store.db, in.Owner, receiver)
}

func TestScopedChatReservationChildDoesNotBecomeIngressIdentity(t *testing.T) {
	ctx, store, in, ack := scopedChatSourceACK(t) // synthetic child was stopped before returning
	require.True(t, ack.consume(ctx, store, in), "ending the bounded hold phase leaves the exact still-live ingress usable")

	ctx2, store2, in2, ack2 := scopedChatSourceACK(t)
	phase, stop, ok := ack2.receiver.invocation.startReservation(ctx2)
	require.True(t, ok)
	defer stop()
	deadline, bounded := phase.ctx.Deadline()
	require.True(t, bounded)
	require.LessOrEqual(t, time.Until(deadline), scopedChatReservationTimeout)
	require.False(t, ack2.consume(phase.ctx, store2, in2), "PG child is not the ingress")
	require.False(t, ack2.claimed.Load(), "different context cannot burn the ingress ACK")
	stop()
	require.Nil(t, newScopedChatFreshReservationAck(ctx2, phase, store2.db, in2.Owner, ack2.receiver), "ended PG phase cannot mint an ACK")
	require.NoError(t, ctx2.Err())
}

func TestScopedChatReservationChildInheritsIngressCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	invocation := newScopedChatInvocation(ctx)
	require.NotNil(t, invocation)
	phase, stop, ok := invocation.startReservation(ctx)
	require.True(t, ok)
	defer stop()
	cancel()
	require.ErrorIs(t, phase.ctx.Err(), context.Canceled)
	require.False(t, phase.liveFor(invocation, ctx))
	require.Nil(t, newScopedChatInvocation(context.Background()), "shared context value is not an ingress identity")
}
