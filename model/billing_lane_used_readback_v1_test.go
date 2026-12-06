package model

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// SOURCE ONLY. These cases run no SQL and do not fabricate a valid native
// connection or a permitted mutation from a synthetic inventory.
func TestObservedBillingLaneV1InventoryIgnoresCallerSubset(t *testing.T) {
	s := usedPaidInventoryFixture(t)
	s.ClaimedRequestIDs = s.ClaimedRequestIDs[:1]
	// The two rows have been independently selected for the epoch. Invert
	// DB sort order to check normalization does not lose an original owner.
	s.Owners[0], s.Owners[1] = s.Owners[1], s.Owners[0]
	observed, err := assessObservedBillingLaneV1Inventory(s)
	require.NoError(t, err)
	require.Equal(t, 1, observed.SettledRequests)
	require.Equal(t, 1, observed.NeverDispatchedCancellations)
	require.Equal(t, 5, observed.ObservedSpent)
	require.Equal(t, 95, observed.ObservedPaidRemainder)
	require.Equal(t, "stopped", s.Grant.Phase)

	// Dropping the zero-cost receipt is not permitted when the owner still
	// exists in the full DB-fetched cohort, despite matching spent counters.
	s.Cancellations = nil
	observed, err = assessObservedBillingLaneV1Inventory(s)
	require.ErrorIs(t, err, errBillingLaneV1UsedInventory)
	require.Equal(t, billingLaneV1UsedPaidAssessment{}, observed)
}

func TestObservedBillingLaneV1OwnerIDsRefusePartialOrStaleRows(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*billingLaneV1UsedPaidInventory)
	}{
		{"missing", func(s *billingLaneV1UsedPaidInventory) { s.Owners = nil }},
		{"exceeds_bound", func(s *billingLaneV1UsedPaidInventory) {
			s.Owners = make([]billingLaneV1Owner, billingLaneV1UsedInventoryMax+1)
		}},
		{"duplicate", func(s *billingLaneV1UsedPaidInventory) { s.Owners[1] = s.Owners[0] }},
		{"old_holder", func(s *billingLaneV1UsedPaidInventory) { s.Owners[1].Generation++ }},
		{"wrong_key", func(s *billingLaneV1UsedPaidInventory) { s.Owners[1].TokenRevision++ }},
		{"unknown", func(s *billingLaneV1UsedPaidInventory) { s.Owners[1].State = "lane_unknown_v1" }},
		{"ordinary", func(s *billingLaneV1UsedPaidInventory) { s.Owners[1].Source = "wallet" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := usedPaidInventoryFixture(t)
			tc.edit(&s)
			ids, err := observedBillingLaneV1OwnerIDs(s.Owners, s.Grant.Binding)
			require.ErrorIs(t, err, errBillingLaneV1UsedReadback)
			require.Nil(t, ids)
		})
	}
}

func TestObservedBillingLaneV1InventoryRefusesStaleGenerationOrRootDebit(t *testing.T) {
	for _, edit := range []func(*billingLaneV1UsedPaidInventory){
		func(s *billingLaneV1UsedPaidInventory) { s.Control.LastGeneration++ },
		func(s *billingLaneV1UsedPaidInventory) { s.RelatedRootRows = []BalanceLedger{{Id: 4}} },
	} {
		s := usedPaidInventoryFixture(t)
		edit(&s)
		observed, err := assessObservedBillingLaneV1Inventory(s)
		require.ErrorIs(t, err, errBillingLaneV1UsedInventory)
		require.Equal(t, billingLaneV1UsedPaidAssessment{}, observed)
	}
	s := usedPaidInventoryFixture(t)
	observed, err := readIsolatedBillingLaneV1Used(context.Background(), nil, "newapi_lane_fixture_inventory", "lane_reader", s.Grant.Binding)
	require.ErrorIs(t, err, errBillingLaneV1UsedReadback)
	require.Equal(t, billingLaneV1UsedReadback{}, observed)
}

func TestObservedBillingLaneV1ZeroSpendRetainsCancellationHistory(t *testing.T) {
	s := usedPaidInventoryFixture(t)
	s.Owners = s.Owners[1:]
	s.ClaimedRequestIDs = nil // observations come from the retained owner row
	s.Usage, s.Settlements = nil, nil
	s.Grant.Spent, s.Grant.PaidAvailable, s.Grant.KeyAvailable = 0, 100, 100
	c := &s.Cancellations[0]
	c.PaidAvailableBefore, c.PaidAvailableAfter = 80, 100
	c.KeyAvailableBefore, c.KeyAvailableAfter = 80, 100
	c.HeldBefore, c.HeldAfter, c.OpenBefore, c.OpenAfter = 20, 0, 1, 0

	got, err := assessObservedBillingLaneV1Inventory(s)
	require.NoError(t, err)
	require.Equal(t, billingLaneV1UsedPaidAssessment{
		ObservedPaidRemainder: 100, ObservedKeyRemainder: 100, NeverDispatchedCancellations: 1,
	}, got)
	require.Equal(t, "stopped", s.Grant.Phase)
	require.Zero(t, s.Grant.PaidReturned)
	require.Zero(t, s.Grant.KeyReturned)

	hasSettlement := usedPaidInventoryFixture(t)
	for _, tc := range []struct {
		name string
		edit func(*billingLaneV1UsedPaidInventory)
	}{
		{"missing_terminal", func(x *billingLaneV1UsedPaidInventory) { x.Cancellations = nil }},
		{"no_original_owners", func(x *billingLaneV1UsedPaidInventory) { x.Owners = nil }},
		{"unknown_not_expired", func(x *billingLaneV1UsedPaidInventory) {
			x.Owners = append([]billingLaneV1Owner(nil), x.Owners...)
			x.Owners[0].State = "lane_unknown_v1"
		}},
		{"invalid_zero_cost_proof", func(x *billingLaneV1UsedPaidInventory) {
			x.Cancellations = append([]billingLaneV1CancellationEvent(nil), x.Cancellations...)
			x.Cancellations[0].SpentAfter = 1
		}},
		{"unexpected_settlement_claim", func(x *billingLaneV1UsedPaidInventory) {
			x.Usage, x.Settlements = hasSettlement.Usage, hasSettlement.Settlements
			x.Cancellations = nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			malformed := s
			tc.edit(&malformed)
			got, err := assessObservedBillingLaneV1Inventory(malformed)
			require.Error(t, err)
			require.Equal(t, billingLaneV1UsedPaidAssessment{}, got)
		})
	}
}
