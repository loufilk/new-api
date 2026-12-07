package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
)

// SOURCE ONLY, UNRUN. No database, runtime, migration or closure fixture.
func usedPaidInventoryFixture(t *testing.T) billingLaneV1UsedPaidInventory {
	t.Helper()
	ref, q, usage, event := laneV1SettlementPureFixture(t)
	g, owner := laneV1PlanFixture()
	g.KeyBudget, g.Phase, g.Spent = 100, "stopped", 5
	g.PaidAvailable, g.KeyAvailable = 95, 95
	raw, _, err := paidlanequote.Canonical(q)
	require.NoError(t, err)
	owner.Quote, owner.State, owner.ActualQuota = raw, "lane_settled_v1", 5
	cancelOwner := owner
	cancelOwner.RequestID, cancelOwner.State, cancelOwner.ActualQuota = "request-b", "lane_refunded_v1", 0
	// The cancellation occurred before settlement. It has no spent sequence;
	// removing BOTH its claimed inventory and proof cannot be detected here.
	cancel := billingLaneV1CancellationEvent{RequestID: cancelOwner.RequestID, LaneID: ref.LaneID, FundingEpoch: ref.Epoch,
		HolderGeneration: ref.Generation, UserID: ref.UserID, TokenID: ref.TokenID, ReservedQuota: 20, QuoteDigest: hex.EncodeToString(ref.QuoteDigest[:]),
		PaidAvailableBefore: 60, PaidAvailableAfter: 80, KeyAvailableBefore: 60, KeyAvailableAfter: 80,
		HeldBefore: 40, HeldAfter: 20, OpenBefore: 2, OpenAfter: 1}
	event.PaidAvailableBefore, event.PaidAvailableAfter = 80, 95
	event.KeyAvailableBefore, event.KeyAvailableAfter = 80, 95
	event.HeldBefore, event.HeldAfter, event.OpenBefore, event.OpenAfter = 20, 0, 1, 0
	f := billingLaneV1Transfer{TransferID: "fixture-fund", Binding: g.Binding, Amount: 100, InitialLeaseExpiresAt: 1000,
		PaidBefore: 500, PaidAfter: 400, KeyRemainingBefore: 200, KeyRemainingAfter: 100, KeyUsed: 3, LedgerOperationID: 7}
	f.Signature, err = billingLaneV1FundingSignature(f.Binding, f.TransferID, f.Amount, f.InitialLeaseExpiresAt)
	require.NoError(t, err)
	entry := billingLaneV1FundingEntry(g.Binding, f.TransferID, f.Amount)
	op := BalanceLedgerOperation{Id: 7, IdempotencyKey: entry.IdempotencyKey, UserId: ref.UserID, Operation: string(ledgerOpDebit),
		OperationSignature: ledgerOperationSignature(entry, ledgerOpDebit), TotalBefore: 500, TotalAfter: 400}
	row := BalanceLedger{Id: 8, OperationId: 7, IdempotencyKey: entry.IdempotencyKey, UserId: ref.UserID,
		Account: string(AccountPaid), Delta: -100, BalanceBefore: 500, BalanceAfter: 400, TotalBefore: 500, TotalAfter: 400,
		Reason: entry.Reason, ReferenceType: entry.ReferenceType, ReferenceId: entry.ReferenceId}
	return billingLaneV1UsedPaidInventory{Grant: g, Control: billingLaneV1Control{LaneID: ref.LaneID, UserID: ref.UserID,
		TokenID: ref.TokenID, TokenFingerprint: ref.TokenFingerprint, LastEpoch: ref.Epoch, LastGeneration: ref.Generation},
		LinkedFundingID: f.TransferID, Funding: f, FundingOperation: op, FundingRows: []BalanceLedger{row},
		ClaimedRequestIDs: []string{ref.RequestID, cancelOwner.RequestID}, Owners: []billingLaneV1Owner{owner, cancelOwner},
		Usage: []billingLaneV1UsageEvidence{usage}, Settlements: []billingLaneV1SettlementEvent{event}, Cancellations: []billingLaneV1CancellationEvent{cancel}}
}

func TestOfflineUsedPaidInventoryConsistentButNoCloseAuthority(t *testing.T) {
	s := usedPaidInventoryFixture(t)
	beforeGrant, beforeFunding := s.Grant, s.Funding
	got, err := assessOfflineBillingLaneV1UsedPaidInventory(s)
	require.NoError(t, err)
	require.Equal(t, billingLaneV1UsedPaidAssessment{ObservedSpent: 5, ObservedPaidRemainder: 95, ObservedKeyRemainder: 95,
		SettledRequests: 1, NeverDispatchedCancellations: 1}, got)
	require.Equal(t, beforeGrant, s.Grant)
	require.Equal(t, beforeFunding, s.Funding)
	require.Equal(t, "stopped", s.Grant.Phase)
	require.Zero(t, s.Grant.PaidReturned)
	// Repetition is a pure repeat assessment, never another credit or receipt.
	again, err := assessOfflineBillingLaneV1UsedPaidInventory(s)
	require.NoError(t, err)
	require.Equal(t, got, again)
}

func TestOfflineUsedPaidInventoryRejectsInvalidProof(t *testing.T) {
	cases := []struct {
		name string
		edit func(*billingLaneV1UsedPaidInventory)
	}{
		{"open_grant", func(s *billingLaneV1UsedPaidInventory) { s.Grant.Phase = "open" }},
		{"drained_grant", func(s *billingLaneV1UsedPaidInventory) { s.Grant.Phase = "drained" }},
		{"conservation", func(s *billingLaneV1UsedPaidInventory) { s.Grant.PaidAvailable++ }},
		{"stale_generation", func(s *billingLaneV1UsedPaidInventory) { s.Control.LastGeneration++ }},
		{"wrong_epoch", func(s *billingLaneV1UsedPaidInventory) { s.Funding.Binding.Epoch++ }},
		{"wrong_funding", func(s *billingLaneV1UsedPaidInventory) { s.LinkedFundingID += "-wrong" }},
		{"funding_hash", func(s *billingLaneV1UsedPaidInventory) { s.Funding.Signature = "wrong" }},
		{"root_refund", func(s *billingLaneV1UsedPaidInventory) {
			s.RelatedRootRows = []BalanceLedger{{Delta: 1, Reason: LedgerReasonBillingRefund}}
		}},
		{"funding_duplicate", func(s *billingLaneV1UsedPaidInventory) { s.FundingRows = append(s.FundingRows, s.FundingRows[0]) }},
		{"funding_mixed_source", func(s *billingLaneV1UsedPaidInventory) { s.FundingRows[0].Account = string(AccountReward) }},
		{"funding_wrong_operation", func(s *billingLaneV1UsedPaidInventory) { s.FundingOperation.Id++ }},
		{"funding_wrong_delta", func(s *billingLaneV1UsedPaidInventory) { s.FundingRows[0].Delta++ }},
		{"funding_wrong_key_delta", func(s *billingLaneV1UsedPaidInventory) { s.Funding.KeyRemainingAfter++ }},
		{"empty_inventory", func(s *billingLaneV1UsedPaidInventory) { s.ClaimedRequestIDs = nil }},
		{"duplicate_inventory", func(s *billingLaneV1UsedPaidInventory) { s.ClaimedRequestIDs[1] = s.ClaimedRequestIDs[0] }},
		{"missing_owner", func(s *billingLaneV1UsedPaidInventory) { s.Owners = s.Owners[:1] }},
		{"duplicate_owner", func(s *billingLaneV1UsedPaidInventory) { s.Owners[1] = s.Owners[0] }},
		{"unknown_delivery", func(s *billingLaneV1UsedPaidInventory) { s.Owners[1].State = "lane_unknown_v1" }},
		{"ordinary_refund", func(s *billingLaneV1UsedPaidInventory) { s.Owners[1].State = "refunded" }},
		{"changed_key", func(s *billingLaneV1UsedPaidInventory) { s.Owners[0].TokenID++ }},
		{"changed_revision", func(s *billingLaneV1UsedPaidInventory) { s.Owners[0].TokenRevision++ }},
		{"bonus_source", func(s *billingLaneV1UsedPaidInventory) { s.Owners[0].Bonus++ }},
		{"missing_usage", func(s *billingLaneV1UsedPaidInventory) { s.Usage = nil }},
		{"orphan_usage", func(s *billingLaneV1UsedPaidInventory) { s.Usage[0].RequestID = "orphan" }},
		{"changed_price", func(s *billingLaneV1UsedPaidInventory) { s.Usage[0].RoundedQuotaDecimal = "6" }},
		{"review_evidence", func(s *billingLaneV1UsedPaidInventory) { s.Usage[0].ReviewReason = "reserved_quota_exceeded" }},
		{"missing_cancellation", func(s *billingLaneV1UsedPaidInventory) { s.Cancellations = nil }},
		{"cancel_wrong_quote", func(s *billingLaneV1UsedPaidInventory) { s.Cancellations[0].QuoteDigest = "wrong" }},
		{"cancel_wrong_generation", func(s *billingLaneV1UsedPaidInventory) { s.Cancellations[0].HolderGeneration++ }},
		{"cancel_nonconservation", func(s *billingLaneV1UsedPaidInventory) { s.Cancellations[0].PaidAvailableBefore++ }},
		{"settlement_wrong_actual", func(s *billingLaneV1UsedPaidInventory) { s.Settlements[0].ActualQuota++ }},
		{"settlement_gap", func(s *billingLaneV1UsedPaidInventory) {
			s.Settlements[0].SpentBefore++
			s.Settlements[0].SpentAfter++
			s.Settlements[0].PaidAvailableBefore--
			s.Settlements[0].PaidAvailableAfter--
			s.Settlements[0].KeyAvailableBefore--
			s.Settlements[0].KeyAvailableAfter--
		}},
		{"missing_final_snapshot", func(s *billingLaneV1UsedPaidInventory) {
			s.Settlements[0].PaidAvailableBefore--
			s.Settlements[0].PaidAvailableAfter--
			s.Settlements[0].KeyAvailableBefore--
			s.Settlements[0].KeyAvailableAfter--
			s.Settlements[0].HeldBefore++
			s.Settlements[0].HeldAfter++
			s.Settlements[0].OpenBefore++
			s.Settlements[0].OpenAfter++
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := usedPaidInventoryFixture(t)
			tc.edit(&s)
			got, err := assessOfflineBillingLaneV1UsedPaidInventory(s)
			require.ErrorIs(t, err, errBillingLaneV1UsedInventory)
			require.Equal(t, billingLaneV1UsedPaidAssessment{}, got)
		})
	}
}

func TestOfflineUsedPaidInventoryCannotProveClaimedExhaustiveness(t *testing.T) {
	s := usedPaidInventoryFixture(t)
	// This is deliberate negative epistemic coverage, NOT a workaround. The
	// cancellation preceded the settled hold, has zero cost and no sequence ID.
	// Coherently deleting it from both the claim and supplied records is locally
	// indistinguishable from a grant with no such historical cancellation.
	s.ClaimedRequestIDs = s.ClaimedRequestIDs[:1]
	s.Owners = s.Owners[:1]
	s.Cancellations = nil
	got, err := assessOfflineBillingLaneV1UsedPaidInventory(s)
	require.NoError(t, err)
	require.Equal(t, 0, got.NeverDispatchedCancellations)
	// Therefore no assessment result is accepted by any persisted close path.
	require.Equal(t, "stopped", s.Grant.Phase)
	require.Zero(t, s.Grant.PaidReturned)
}

func TestOfflineUsedPaidInventoryFullySpentStillNeedsSeparateCloseReceipt(t *testing.T) {
	s := usedPaidInventoryFixture(t)
	s.ClaimedRequestIDs, s.Owners, s.Cancellations = s.ClaimedRequestIDs[:1], s.Owners[:1], nil
	owner := &s.Owners[0]
	q, err := paidlanequote.Decode(owner.Quote)
	require.NoError(t, err)
	q.ModelRatio = 25
	raw, digest, err := paidlanequote.Canonical(q)
	require.NoError(t, err)
	owner.Quote, owner.SourceHeld, owner.TokenHeld, owner.PreConsumed, owner.Paid, owner.ActualQuota = raw, 100, 100, 100, 100, 100
	b := s.Grant.Binding
	ref := PaidLaneV1OwnerRef{RequestID: owner.RequestID, LaneID: b.LaneID, Epoch: b.Epoch, Generation: b.Generation, UserID: b.UserID,
		TokenID: b.TokenID, TokenFingerprint: b.TokenFingerprint, TokenRevision: b.TokenRevision, UserAuthVersion: b.UserAuthVersion,
		UserRevision: b.UserRevision, Reserved: 100, QuoteDigest: digest}
	u, actual, err := planBillingLaneV1UsageEvidence(ref, q, billingLaneV1TerminalUsageProof{OutboundDigest: q.OutboundDigest,
		TerminalResponseDigest: sha256.Sum256([]byte("synthetic-exhausted")), PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3})
	require.NoError(t, err)
	require.Equal(t, 100, actual)
	s.Usage = []billingLaneV1UsageEvidence{u}
	e := s.Settlements[0]
	e.QuoteDigest, e.ReservedQuota, e.ActualQuota = hex.EncodeToString(digest[:]), 100, 100
	e.PaidAvailableBefore, e.PaidAvailableAfter, e.KeyAvailableBefore, e.KeyAvailableAfter = 0, 0, 0, 0
	e.HeldBefore, e.HeldAfter, e.SpentBefore, e.SpentAfter, e.OpenBefore, e.OpenAfter = 100, 0, 0, 100, 1, 0
	s.Settlements = []billingLaneV1SettlementEvent{e}
	s.Grant.PaidAvailable, s.Grant.KeyAvailable, s.Grant.Spent = 0, 0, 100
	got, err := assessOfflineBillingLaneV1UsedPaidInventory(s)
	require.NoError(t, err)
	require.Zero(t, got.ObservedPaidRemainder)
	require.Equal(t, 100, got.ObservedSpent)
	require.Equal(t, "stopped", s.Grant.Phase)
}

func TestOfflineUsedPaidInventoryRejectsDuplicateEvidenceAndBounds(t *testing.T) {
	s := usedPaidInventoryFixture(t)
	s.ClaimedRequestIDs = append(slices.Clone(s.ClaimedRequestIDs), "request-c")
	extra := s.Owners[1]
	extra.RequestID = "request-c"
	s.Owners = append(s.Owners, extra)
	s.Cancellations = append(s.Cancellations, s.Cancellations[0])
	_, err := assessOfflineBillingLaneV1UsedPaidInventory(s)
	require.ErrorIs(t, err, errBillingLaneV1UsedInventory)
	s = usedPaidInventoryFixture(t)
	s.ClaimedRequestIDs = make([]string, billingLaneV1UsedInventoryMax+1)
	_, err = assessOfflineBillingLaneV1UsedPaidInventory(s)
	require.ErrorIs(t, err, errBillingLaneV1UsedInventory)
}

func TestOfflineUsedPaidInventoryAcceptsJSONBSemanticReadback(t *testing.T) {
	s := usedPaidInventoryFixture(t)
	original := s.Owners[0].Quote
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(original, &fields))
	// Marshaling a map sorts keys (not the v1 struct order); indentation adds
	// whitespace. This is a representation fixture, not an actual PG run.
	fields["model_ratio"] = json.RawMessage("1.2500")
	readback, err := json.MarshalIndent(fields, "", "  ")
	require.NoError(t, err)
	require.NotEqual(t, string(original), string(readback))
	s.Owners[0].Quote = readback
	s.Owners[1].Quote = readback
	got, err := assessOfflineBillingLaneV1UsedPaidInventory(s)
	require.NoError(t, err)
	require.Equal(t, 5, got.ObservedSpent)
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"missing", []byte(strings.Replace(string(original), `"model_ratio":1.25,`, "", 1))},
		{"duplicate", []byte(strings.Replace(string(original), `"model_ratio":1.25,`, `"model_ratio":1.25,"model_ratio":1.25,`, 1))},
		{"unknown", []byte(strings.Replace(string(original), `"version":1,`, `"version":1,"extra":0,`, 1))},
		{"changed_but_valid", []byte(strings.Replace(string(original), `"model_ratio":1.25,`, `"model_ratio":1.26,`, 1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NotEqual(t, string(original), string(tc.raw))
			s.Owners[0].Quote = tc.raw
			got, err := assessOfflineBillingLaneV1UsedPaidInventory(s)
			require.ErrorIs(t, err, errBillingLaneV1UsedInventory)
			require.Equal(t, billingLaneV1UsedPaidAssessment{}, got)
		})
	}
}

func TestOfflineUsedPaidInventoryRejectsNonTilingPositiveHistory(t *testing.T) {
	s := usedPaidInventoryFixture(t)
	ref, q, _, last := laneV1SettlementPureFixture(t)
	ref.RequestID = "request-c"
	thirdOwner := s.Owners[0]
	thirdOwner.RequestID = ref.RequestID
	u, actual, err := planBillingLaneV1UsageEvidence(ref, q, billingLaneV1TerminalUsageProof{OutboundDigest: q.OutboundDigest,
		TerminalResponseDigest: sha256.Sum256([]byte("synthetic-third-terminal")), PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3})
	require.NoError(t, err)
	require.Equal(t, 5, actual)
	last.RequestID = ref.RequestID
	last.PaidAvailableBefore, last.PaidAvailableAfter = 75, 90
	last.KeyAvailableBefore, last.KeyAvailableAfter = 75, 90
	last.HeldBefore, last.HeldAfter, last.SpentBefore, last.SpentAfter, last.OpenBefore, last.OpenAfter = 20, 0, 5, 10, 1, 0
	s.ClaimedRequestIDs = append(s.ClaimedRequestIDs, ref.RequestID)
	s.Owners = append(s.Owners, thirdOwner)
	s.Usage = append(s.Usage, u)
	s.Settlements = append(s.Settlements, last)
	s.Grant.PaidAvailable, s.Grant.KeyAvailable, s.Grant.Spent = 90, 90, 10
	got, err := assessOfflineBillingLaneV1UsedPaidInventory(s)
	require.NoError(t, err)
	require.Equal(t, 10, got.ObservedSpent)

	// First interval [0,5] becomes [1,6], leaving a gap and crossing [5,10].
	// Both settlements retain exact amount, accounting identity, local grants'
	// conservation, and the second event still reaches the final snapshot.
	first := &s.Settlements[0]
	first.SpentBefore, first.SpentAfter = 1, 6
	first.PaidAvailableBefore, first.PaidAvailableAfter = 79, 94
	first.KeyAvailableBefore, first.KeyAvailableAfter = 79, 94
	firstRef, firstQ, firstUsage, _ := laneV1SettlementPureFixture(t)
	require.True(t, first.matches(firstRef, firstQ, firstUsage, 5))
	require.True(t, usedInventoryCounters(100, first.PaidAvailableBefore, first.KeyAvailableBefore, first.HeldBefore, first.SpentBefore, first.OpenBefore))
	require.True(t, usedInventoryCounters(100, first.PaidAvailableAfter, first.KeyAvailableAfter, first.HeldAfter, first.SpentAfter, first.OpenAfter))
	require.True(t, last.matches(ref, q, u, 5))
	require.Equal(t, s.Grant.Spent, first.ActualQuota+last.ActualQuota)
	require.Equal(t, s.Grant.Spent, last.SpentAfter)
	require.Equal(t, s.Grant.PaidAvailable, last.PaidAvailableAfter)
	require.Equal(t, s.Grant.KeyAvailable, last.KeyAvailableAfter)
	require.Zero(t, last.OpenAfter)
	require.Zero(t, last.HeldAfter)
	got, err = assessOfflineBillingLaneV1UsedPaidInventory(s)
	require.ErrorIs(t, err, errBillingLaneV1UsedInventory)
	require.Equal(t, billingLaneV1UsedPaidAssessment{}, got)
}
