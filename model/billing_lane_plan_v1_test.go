package model

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// These are source-only specifications pending the owner's unified validation.
// They do not grant a runtime caller, migration, or funding path to the model.
func laneV1PlanFixture() (billingLaneV1Grant, billingLaneV1Owner) {
	b := billingLaneV1Binding{LaneID: "lane-a", Epoch: 1, Generation: 7, UserID: 3, TokenID: 5, TokenFingerprint: strings.Repeat("a", 64), TokenRevision: 6, UserAuthVersion: 7, UserRevision: 8}
	g := billingLaneV1Grant{Binding: b, PaidBudget: 100, KeyBudget: 120, PaidAvailable: 100,
		KeyAvailable: 120, Phase: "open", LeaseExpiresAt: 1000}
	r := billingLaneV1Owner{
		BillingFinalization: BillingFinalization{RequestID: "request-a", UserID: b.UserID, TokenID: b.TokenID,
			TokenFingerprint: b.TokenFingerprint, Source: billingLaneV1Source, SourceHeld: 20,
			TokenHeld: 20, PreConsumed: 20, Paid: 20, State: "lane_held_v1"},
		LaneID: b.LaneID, Epoch: b.Epoch, Generation: b.Generation, TokenRevision: b.TokenRevision, UserAuthVersion: b.UserAuthVersion, UserRevision: b.UserRevision, Quote: []byte(`{"version":1}`),
	}
	return g, r
}

func laneV1PlanEvent(r billingLaneV1Owner, action billingLaneV1Action, actual int) billingLaneV1Event {
	return billingLaneV1Event{Action: action, RequestID: r.RequestID,
		Binding: billingLaneV1Binding{LaneID: r.LaneID, Epoch: r.Epoch, Generation: r.Generation,
			UserID: r.UserID, TokenID: r.TokenID, TokenFingerprint: r.TokenFingerprint, TokenRevision: r.TokenRevision, UserAuthVersion: r.UserAuthVersion, UserRevision: r.UserRevision},
		QuoteDigest: sha256.Sum256(r.Quote), Actual: actual, DatabaseNow: 100}
}

func TestBillingLaneV1PureObservedSettlementAndDrain(t *testing.T) {
	g, r := laneV1PlanFixture()
	reserved, err := planBillingLaneV1Reserve(g, r, 100)
	require.NoError(t, err)
	require.Equal(t, 100, g.PaidAvailable, "inputs are values, never mutated")
	require.Equal(t, 80, reserved.PaidAvailable)
	require.Equal(t, 20, reserved.Held)
	dispatched, err := planBillingLaneV1Event(reserved, r, laneV1PlanEvent(r, laneV1Dispatch, 0))
	require.NoError(t, err)
	require.True(t, dispatched.DispatchRecorded)
	replay, err := planBillingLaneV1Event(dispatched.Grant, dispatched.Owner, laneV1PlanEvent(r, laneV1Dispatch, 0))
	require.NoError(t, err)
	require.False(t, replay.Changed)
	require.False(t, replay.DispatchRecorded, "even a committed dispatch ACK loss never produces a second send")
	observed, err := planBillingLaneV1Event(dispatched.Grant, dispatched.Owner, laneV1PlanEvent(r, laneV1Observe, 14))
	require.NoError(t, err)
	require.Equal(t, 20, observed.Grant.Held)
	stopped, err := planBillingLaneV1Stop(observed.Grant)
	require.NoError(t, err)
	settled, err := planBillingLaneV1Event(stopped, observed.Owner, laneV1PlanEvent(r, laneV1Settle, 0))
	require.NoError(t, err)
	require.Equal(t, "lane_settled_v1", settled.Owner.State)
	require.Equal(t, 14, settled.Grant.Spent)
	require.Equal(t, 86, settled.Grant.PaidAvailable)
	require.Equal(t, 106, settled.Grant.KeyAvailable)
	require.Zero(t, settled.Grant.Held)
	again, err := planBillingLaneV1Event(settled.Grant, settled.Owner, laneV1PlanEvent(r, laneV1Settle, 0))
	require.NoError(t, err)
	require.False(t, again.Changed)
	require.Equal(t, settled.Grant, again.Grant)
	drained, err := planBillingLaneV1Drain(settled.Grant)
	require.NoError(t, err)
	require.Equal(t, 86, drained.PaidReturned)
	require.Equal(t, 106, drained.KeyReturned)
	require.Equal(t, 14, drained.Spent)
	require.Equal(t, "drained", drained.Phase)
	repeat, err := planBillingLaneV1Drain(drained)
	require.NoError(t, err)
	require.Equal(t, drained, repeat)
}

func TestBillingLaneV1PureUnknownCannotExpireOrRefund(t *testing.T) {
	g, r := laneV1PlanFixture()
	g, err := planBillingLaneV1Reserve(g, r, 100)
	require.NoError(t, err)
	p, err := planBillingLaneV1Event(g, r, laneV1PlanEvent(r, laneV1Dispatch, 0))
	require.NoError(t, err)
	p, err = planBillingLaneV1Event(p.Grant, p.Owner, laneV1PlanEvent(r, laneV1Unknown, 0))
	require.NoError(t, err)
	p.Grant, err = planBillingLaneV1Stop(p.Grant)
	require.NoError(t, err)
	late := laneV1PlanEvent(r, laneV1Refund, 0)
	late.DatabaseNow = 999999
	_, err = planBillingLaneV1Event(p.Grant, p.Owner, late)
	require.Error(t, err)
	_, err = planBillingLaneV1Drain(p.Grant)
	require.Error(t, err)
	require.Equal(t, 20, p.Grant.Held)
	// A future adapter may resolve unknown only with certified original usage.
	p, err = planBillingLaneV1Event(p.Grant, p.Owner, laneV1PlanEvent(r, laneV1Observe, 0))
	require.NoError(t, err)
	p, err = planBillingLaneV1Event(p.Grant, p.Owner, laneV1PlanEvent(r, laneV1Settle, 0))
	require.NoError(t, err)
	require.Zero(t, p.Grant.Held)
	require.Zero(t, p.Grant.Spent)
}

func TestBillingLaneV1PureOvershootRemainsReview(t *testing.T) {
	g, r := laneV1PlanFixture()
	g, err := planBillingLaneV1Reserve(g, r, 100)
	require.NoError(t, err)
	p, err := planBillingLaneV1Event(g, r, laneV1PlanEvent(r, laneV1Dispatch, 0))
	require.NoError(t, err)
	p, err = planBillingLaneV1Event(p.Grant, p.Owner, laneV1PlanEvent(r, laneV1Observe, 21))
	require.NoError(t, err)
	require.Equal(t, "lane_review_v1", p.Owner.State)
	require.Equal(t, 20, p.Grant.Held)
	for _, action := range []billingLaneV1Action{laneV1Settle, laneV1Refund} {
		_, err := planBillingLaneV1Event(p.Grant, p.Owner, laneV1PlanEvent(r, action, 0))
		require.Error(t, err)
	}
	_, err = planBillingLaneV1Event(p.Grant, p.Owner, laneV1PlanEvent(r, laneV1Observe, 19))
	require.Error(t, err, "cannot quietly replace frozen observed amount")
}

func TestBillingLaneV1PureRefundOnlyBeforeDispatch(t *testing.T) {
	g, r := laneV1PlanFixture()
	g, err := planBillingLaneV1Reserve(g, r, 100)
	require.NoError(t, err)
	g, err = planBillingLaneV1Stop(g)
	require.NoError(t, err)
	p, err := planBillingLaneV1Event(g, r, laneV1PlanEvent(r, laneV1Refund, 0))
	require.NoError(t, err)
	require.Equal(t, 100, p.Grant.PaidAvailable)
	require.Equal(t, 120, p.Grant.KeyAvailable)
	repeat, err := planBillingLaneV1Event(p.Grant, p.Owner, laneV1PlanEvent(r, laneV1Refund, 0))
	require.NoError(t, err)
	require.False(t, repeat.Changed)
	_, err = planBillingLaneV1Event(p.Grant, p.Owner, laneV1PlanEvent(r, laneV1Dispatch, 0))
	require.Error(t, err)
}

func TestBillingLaneV1PureFenceAndIntegrityRejections(t *testing.T) {
	g, r := laneV1PlanFixture()
	g, err := planBillingLaneV1Reserve(g, r, 100)
	require.NoError(t, err)
	for _, tc := range []struct {
		name string
		edit func(*billingLaneV1Grant, *billingLaneV1Owner, *billingLaneV1Event)
	}{
		{"expired", func(_ *billingLaneV1Grant, _ *billingLaneV1Owner, e *billingLaneV1Event) { e.DatabaseNow = 1000 }},
		{"stopped", func(g *billingLaneV1Grant, _ *billingLaneV1Owner, _ *billingLaneV1Event) { g.Phase = "stopped" }},
		{"generation", func(_ *billingLaneV1Grant, _ *billingLaneV1Owner, e *billingLaneV1Event) { e.Binding.Generation++ }},
		{"epoch", func(_ *billingLaneV1Grant, _ *billingLaneV1Owner, e *billingLaneV1Event) { e.Binding.Epoch++ }},
		{"key", func(_ *billingLaneV1Grant, _ *billingLaneV1Owner, e *billingLaneV1Event) { e.Binding.TokenID++ }},
		{"quote", func(_ *billingLaneV1Grant, _ *billingLaneV1Owner, e *billingLaneV1Event) { e.QuoteDigest[0] ^= 1 }},
		{"different_request", func(_ *billingLaneV1Grant, _ *billingLaneV1Owner, e *billingLaneV1Event) { e.RequestID += "b" }},
		{"ordinary_owner", func(_ *billingLaneV1Grant, r *billingLaneV1Owner, _ *billingLaneV1Event) { r.Source = "wallet" }},
		{"grant_conservation", func(g *billingLaneV1Grant, _ *billingLaneV1Owner, _ *billingLaneV1Event) { g.Spent++ }},
		{"orphan_owner", func(g *billingLaneV1Grant, _ *billingLaneV1Owner, _ *billingLaneV1Event) {
			g.Held = 0
			g.OpenRequests = 0
			g.PaidAvailable = 100
			g.KeyAvailable = 120
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b, e := g, r, laneV1PlanEvent(r, laneV1Dispatch, 0)
			tc.edit(&a, &b, &e)
			p, err := planBillingLaneV1Event(a, b, e)
			require.Error(t, err)
			require.False(t, p.Changed)
			require.False(t, p.DispatchRecorded)
			require.Equal(t, a, p.Grant)
		})
	}
}
