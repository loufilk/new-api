package model

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestBillingLaneV1AllocationIsTransferNotConsumption(t *testing.T) {
	grant, _ := laneV1PlanFixture()
	snapshot := billingLaneV1FundingSnapshot{Binding: grant.Binding, UserEnabled: true, KeyEnabled: true,
		KeyExpiresAt: -1, PaidAvailable: 100, KeyRemaining: 120, KeyUsed: 7}
	plan, err := planBillingLaneV1Allocation(snapshot, "transfer-a", 30, 100)
	require.NoError(t, err)
	assert.Equal(t, 70, plan.PaidAfter)
	assert.Equal(t, 90, plan.KeyRemainingAfter)
	assert.Equal(t, 7, plan.KeyUsedAfter, "preallocation must not be displayed as actual Key consumption")
	changedBalance := snapshot
	changedBalance.PaidAvailable++
	later, err := planBillingLaneV1Allocation(changedBalance, "transfer-a", 30, 100)
	require.NoError(t, err)
	assert.Equal(t, plan.Signature, later.Signature, "replay identity must not depend on a fresh mutable balance")
	other, err := planBillingLaneV1Allocation(snapshot, "transfer-a", 31, 100)
	require.NoError(t, err)
	assert.NotEqual(t, plan.Signature, other.Signature)
	changedKey := snapshot
	changedKey.Binding.TokenID++
	other, err = planBillingLaneV1Allocation(changedKey, "transfer-a", 30, 100)
	require.NoError(t, err)
	assert.NotEqual(t, plan.Signature, other.Signature)
	for _, tc := range []struct {
		name string
		edit func(*billingLaneV1FundingSnapshot)
	}{
		{"expired", func(s *billingLaneV1FundingSnapshot) { s.KeyExpiresAt = 100 }},
		{"revoked", func(s *billingLaneV1FundingSnapshot) { s.KeyEnabled = false }},
		{"disabled_user", func(s *billingLaneV1FundingSnapshot) { s.UserEnabled = false }},
		{"unlimited_key", func(s *billingLaneV1FundingSnapshot) { s.KeyUnlimited = true }},
		{"insufficient_paid", func(s *billingLaneV1FundingSnapshot) { s.PaidAvailable = 29 }},
		{"insufficient_key", func(s *billingLaneV1FundingSnapshot) { s.KeyRemaining = 29 }},
		{"unknown_key_generation", func(s *billingLaneV1FundingSnapshot) { s.Binding.TokenRevision = 0 }},
		{"invalid_wallet_counter", func(s *billingLaneV1FundingSnapshot) { s.PaidAvailable = common.MaxWalletQuota + 1 }},
		{"invalid_key_counter", func(s *billingLaneV1FundingSnapshot) { s.KeyUsed = -1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := snapshot
			tc.edit(&s)
			got, err := planBillingLaneV1Allocation(s, "transfer-a", 30, 100)
			require.Error(t, err)
			assert.Empty(t, got.Signature)
		})
	}
}
