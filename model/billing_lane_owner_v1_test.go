package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBillingLaneV1OwnerIdentityAndStates(t *testing.T) {
	fp := strings.Repeat("a", 64)
	b := billingLaneV1Binding{LaneID: "test-lane", Epoch: 2, Generation: 3, UserID: 4, TokenID: 5, TokenFingerprint: fp, TokenRevision: 6, UserAuthVersion: 7, UserRevision: 8}
	r := billingLaneV1Owner{
		BillingFinalization: BillingFinalization{RequestID: "mock-1", UserID: 4, Source: billingLaneV1Source, TokenID: 5,
			TokenFingerprint: fp, SourceHeld: 14, TokenHeld: 14, Paid: 14, PreConsumed: 14, State: "lane_held_v1"},
		LaneID: "test-lane", Epoch: 2, Generation: 3, TokenRevision: 6, UserAuthVersion: 7, UserRevision: 8, Quote: []byte(`{"version":1}`),
	}
	assert.True(t, r.matches(b))
	for _, tc := range []struct {
		name string
		fail func(*billingLaneV1Owner, *billingLaneV1Binding)
	}{
		{"ordinary_owner", func(r *billingLaneV1Owner, _ *billingLaneV1Binding) { r.Source = "wallet" }},
		{"original_key_changed", func(_ *billingLaneV1Owner, b *billingLaneV1Binding) { b.TokenID++ }},
		{"key_digest_changed", func(_ *billingLaneV1Owner, b *billingLaneV1Binding) { b.TokenFingerprint = strings.Repeat("b", 64) }},
		{"key_revision_changed", func(_ *billingLaneV1Owner, b *billingLaneV1Binding) { b.TokenRevision++ }},
		{"user_auth_changed", func(_ *billingLaneV1Owner, b *billingLaneV1Binding) { b.UserAuthVersion++ }},
		{"user_scope_changed", func(_ *billingLaneV1Owner, b *billingLaneV1Binding) { b.UserRevision++ }},
		{"holder_replaced", func(_ *billingLaneV1Owner, b *billingLaneV1Binding) { b.Generation++ }},
		{"epoch_replaced", func(_ *billingLaneV1Owner, b *billingLaneV1Binding) { b.Epoch++ }},
		{"inconsistent_amount", func(r *billingLaneV1Owner, _ *billingLaneV1Binding) { r.Paid-- }},
		{"gift_balance", func(r *billingLaneV1Owner, _ *billingLaneV1Binding) { r.Bonus++ }},
		{"subscription", func(r *billingLaneV1Owner, _ *billingLaneV1Binding) { r.SubscriptionID++ }},
		{"ordinary_worker_state", func(r *billingLaneV1Owner, _ *billingLaneV1Binding) { r.State = BillingRefundReady }},
		{"ordinary_worker_schedule", func(r *billingLaneV1Owner, _ *billingLaneV1Binding) { r.NextRetryAt++ }},
		{"cannot_settle_above_reserve", func(r *billingLaneV1Owner, _ *billingLaneV1Binding) { r.State = "lane_settled_v1"; r.ActualQuota = 15 }},
		{"cannot_refund_charged_receipt", func(r *billingLaneV1Owner, _ *billingLaneV1Binding) { r.State = "lane_refunded_v1"; r.ActualQuota = 1 }},
		{"unrecognized_quote", func(r *billingLaneV1Owner, _ *billingLaneV1Binding) { r.Quote = []byte(`{"version":2}`) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, binding := r, b
			tc.fail(&a, &binding)
			assert.False(t, a.matches(binding))
		})
	}
	r.State, r.ActualQuota = "lane_review_v1", 15
	assert.True(t, r.matches(b), "valid review evidence does not authorize a charge")
	r.State, r.ActualQuota = "lane_unknown_v1", 0
	assert.True(t, r.matches(b), "valid unknown evidence does not authorize a refund")
}
