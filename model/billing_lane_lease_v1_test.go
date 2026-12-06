package model

import (
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestBillingLaneV1RenewalIsSameGenerationCAS(t *testing.T) {
	g, _ := laneV1PlanFixture()
	next, err := planBillingLaneV1Renew(g, g.Binding, 1000, 1200, 999)
	require.NoError(t, err)
	assert.EqualValues(t, 1200, next.LeaseExpiresAt)
	expected := g
	expected.LeaseExpiresAt = 1200
	assert.Equal(t, expected, next, "renewal cannot change any financial counter or binding")
	replay, err := planBillingLaneV1Renew(next, g.Binding, 1000, 1200, 1001)
	require.NoError(t, err)
	assert.Equal(t, next, replay)
	for _, tc := range []struct {
		name                    string
		previous, deadline, now int64
		edit                    func(*billingLaneV1Grant, *billingLaneV1Binding)
	}{
		{"expired_exactly", 1000, 1200, 1000, nil},
		{"expired_before_waiter_acquires_lock", 1000, 1200, 1001, nil},
		{"stale_CAS", 999, 1200, 900, nil},
		{"shorten", 1000, 999, 900, nil},
		{"equal_deadline", 1000, 1000, 900, nil},
		{"missing_database_clock", 1000, 1200, 0, nil},
		{"revoked_stopped", 1000, 1200, 900, func(a *billingLaneV1Grant, _ *billingLaneV1Binding) { a.Phase = "stopped" }},
		{"new_holder", 1000, 1200, 900, func(_ *billingLaneV1Grant, b *billingLaneV1Binding) { b.Generation++ }},
		{"new_key_revision", 1000, 1200, 900, func(_ *billingLaneV1Grant, b *billingLaneV1Binding) { b.TokenRevision++ }},
		{"new_user_auth", 1000, 1200, 900, func(_ *billingLaneV1Grant, b *billingLaneV1Binding) { b.UserAuthVersion++ }},
		{"new_user_scope", 1000, 1200, 900, func(_ *billingLaneV1Grant, b *billingLaneV1Binding) { b.UserRevision++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := g, g.Binding
			if tc.edit != nil {
				tc.edit(&a, &b)
			}
			got, err := planBillingLaneV1Renew(a, b, tc.previous, tc.deadline, tc.now)
			require.Error(t, err)
			assert.Equal(t, a, got)
		})
	}
}

func TestBillingLaneV1RevocationDoesNotReleaseAmbiguousMoney(t *testing.T) {
	g, r := laneV1PlanFixture()
	g, err := planBillingLaneV1Reserve(g, r, 100)
	require.NoError(t, err)
	sent, err := planBillingLaneV1Event(g, r, laneV1PlanEvent(r, laneV1Dispatch, 0))
	require.NoError(t, err)
	unknown, err := planBillingLaneV1Event(sent.Grant, sent.Owner, laneV1PlanEvent(r, laneV1Unknown, 0))
	require.NoError(t, err)
	stopped, err := planBillingLaneV1Stop(unknown.Grant)
	require.NoError(t, err)
	expected := unknown.Grant
	expected.Phase = "stopped"
	assert.Equal(t, expected, stopped)
	_, err = planBillingLaneV1Renew(stopped, stopped.Binding, 1000, 1200, 900)
	require.Error(t, err)
	_, err = planBillingLaneV1Drain(stopped)
	require.Error(t, err)
	// Recovery retains the OLD authorization snapshots even if a Key has been
	// revoked. Updating them would misattribute the original request.
	changed := laneV1PlanEvent(r, laneV1Observe, 14)
	changed.Binding.TokenRevision++
	_, err = planBillingLaneV1Event(stopped, unknown.Owner, changed)
	require.Error(t, err)
	resolved, err := planBillingLaneV1Event(stopped, unknown.Owner, laneV1PlanEvent(r, laneV1Observe, 14))
	require.NoError(t, err)
	settled, err := planBillingLaneV1Event(resolved.Grant, resolved.Owner, laneV1PlanEvent(r, laneV1Settle, 0))
	require.NoError(t, err)
	assert.Equal(t, 14, settled.Grant.Spent)
	assert.Zero(t, settled.Grant.Held)
}
