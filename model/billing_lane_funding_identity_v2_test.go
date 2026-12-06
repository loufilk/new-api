package model

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/moneyidentity"
	"github.com/stretchr/testify/require"
)

// SOURCE ONLY, UNRUN. These are synthetic value fixtures, not persisted proof.
func paidFundingIdentityV2Fixture(t *testing.T) billingLaneFundingIdentityV2Evidence {
	t.Helper()
	b := billingLaneV1Binding{LaneID: "original-lane", Epoch: 2, Generation: 2, UserID: 3, TokenID: 5,
		TokenFingerprint: strings.Repeat("a", 64), TokenRevision: 6, UserAuthVersion: 7, UserRevision: 8}
	g := billingLaneV1Grant{Binding: b, PaidBudget: 100, KeyBudget: 100, PaidAvailable: 100, KeyAvailable: 100,
		Phase: "open", LeaseExpiresAt: 1000}
	f := billingLaneV1Transfer{TransferID: "original-funding", Binding: b, Amount: 100, InitialLeaseExpiresAt: 1000,
		PaidBefore: 500, PaidAfter: 400, KeyRemainingBefore: 200, KeyRemainingAfter: 100, KeyUsed: 3, LedgerOperationID: 7}
	var err error
	f.Signature, err = billingLaneV1FundingSignature(b, f.TransferID, f.Amount, f.InitialLeaseExpiresAt)
	require.NoError(t, err)
	entry := billingLaneV1FundingEntry(b, f.TransferID, f.Amount)
	op := BalanceLedgerOperation{Id: 7, IdempotencyKey: entry.IdempotencyKey, UserId: b.UserID, Operation: string(ledgerOpDebit),
		OperationSignature: ledgerOperationSignature(entry, ledgerOpDebit), TotalBefore: 500, TotalAfter: 400}
	row := BalanceLedger{Id: 8, OperationId: 7, IdempotencyKey: entry.IdempotencyKey, UserId: b.UserID,
		Account: string(AccountPaid), Delta: -100, BalanceBefore: 500, BalanceAfter: 400, TotalBefore: 500, TotalAfter: 400,
		Reason: entry.Reason, ReferenceType: entry.ReferenceType, ReferenceId: entry.ReferenceId}
	return billingLaneFundingIdentityV2Evidence{Grant: g, LinkedFundingID: f.TransferID, Funding: f,
		FundingOperation: op, FundingRows: []BalanceLedger{row}}
}

func TestOfflinePaidFundingWalletIdentityV2OriginalScopeOnly(t *testing.T) {
	s := paidFundingIdentityV2Fixture(t)
	before := s
	before.FundingRows = append([]BalanceLedger(nil), s.FundingRows...)
	got, err := deriveOfflinePaidFundingWalletIdentityV2(s)
	require.NoError(t, err)
	b := s.Grant.Binding
	fingerprint, err := hex.DecodeString(b.TokenFingerprint)
	require.NoError(t, err)
	key, err := moneyidentity.BindOriginalKey(3, 5, 6, [sha256.Size]byte(fingerprint))
	require.NoError(t, err)
	lane := moneyidentity.Lane{User: 3, Grant: "original-lane", Epoch: 2, HolderGeneration: 2,
		Funding: "original-funding", Key: key, Purpose: moneyidentity.FundLane}
	scope, err := moneyidentity.ForPaidLane(lane)
	require.NoError(t, err)
	want, err := moneyidentity.AssociateWallet(7, 3, scope)
	require.NoError(t, err)
	require.Equal(t, want, got)
	require.Equal(t, before, s)
	again, err := deriveOfflinePaidFundingWalletIdentityV2(s)
	require.NoError(t, err)
	require.Equal(t, got, again)

	// Identical numeric operation IDs do not make a recharge or close a fund.
	business, err := moneyidentity.ForBusiness(moneyidentity.Business{User: 3, Source: moneyidentity.PaymentRecharge, Event: "original-funding"})
	require.NoError(t, err)
	recharge, err := moneyidentity.AssociateWallet(7, 3, business)
	require.NoError(t, err)
	require.NotEqual(t, got, recharge)
	lane.Purpose = moneyidentity.CloseLane
	closeScope, err := moneyidentity.ForPaidLane(lane)
	require.NoError(t, err)
	closeAssociation, err := moneyidentity.AssociateWallet(7, 3, closeScope)
	require.NoError(t, err)
	require.NotEqual(t, got, closeAssociation)
}

func TestOfflinePaidFundingWalletIdentityV2HistoricalAttribution(t *testing.T) {
	original := paidFundingIdentityV2Fixture(t)
	want, err := deriveOfflinePaidFundingWalletIdentityV2(original)
	require.NoError(t, err)
	cases := []struct {
		name string
		edit func(*billingLaneV1Grant)
	}{
		{"renewed_lease", func(g *billingLaneV1Grant) { g.LeaseExpiresAt = 2000 }},
		{"active_held", func(g *billingLaneV1Grant) {
			g.PaidAvailable, g.KeyAvailable, g.Held, g.OpenRequests = 80, 80, 20, 1
		}},
		{"stopped_unused", func(g *billingLaneV1Grant) { g.Phase = "stopped" }},
		{"stopped_used", func(g *billingLaneV1Grant) {
			g.Phase, g.Spent, g.PaidAvailable, g.KeyAvailable = "stopped", 5, 95, 95
		}},
		{"drained_original", func(g *billingLaneV1Grant) {
			g.Phase, g.PaidAvailable, g.KeyAvailable, g.PaidReturned, g.KeyReturned = "drained", 0, 0, 100, 100
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := paidFundingIdentityV2Fixture(t)
			tc.edit(&s.Grant)
			got, err := deriveOfflinePaidFundingWalletIdentityV2(s)
			require.NoError(t, err)
			require.Equal(t, want, got, "fund attribution is not current eligibility or close permission")
		})
	}
}

func TestOfflinePaidFundingWalletIdentityV2RejectsInconsistentEvidence(t *testing.T) {
	cases := []struct {
		name string
		edit func(*billingLaneFundingIdentityV2Evidence)
	}{
		{"missing_grant", func(s *billingLaneFundingIdentityV2Evidence) { s.Grant = billingLaneV1Grant{} }},
		{"missing_original_fk", func(s *billingLaneFundingIdentityV2Evidence) { s.LinkedFundingID = "" }},
		{"different_original_fk", func(s *billingLaneFundingIdentityV2Evidence) { s.LinkedFundingID = "other" }},
		{"missing_transfer", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding = billingLaneV1Transfer{} }},
		{"different_lane", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.Binding.LaneID = "other" }},
		{"different_user", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.Binding.UserID++ }},
		{"different_key", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.Binding.TokenID++ }},
		{"different_key_revision", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.Binding.TokenRevision++ }},
		{"different_key_fingerprint", func(s *billingLaneFundingIdentityV2Evidence) {
			s.Funding.Binding.TokenFingerprint = strings.Repeat("b", 64)
		}},
		{"different_epoch", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.Binding.Epoch++ }},
		{"different_generation", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.Binding.Generation++ }},
		{"different_auth_version", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.Binding.UserAuthVersion++ }},
		{"different_user_revision", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.Binding.UserRevision++ }},
		{"invalid_grant_conservation", func(s *billingLaneFundingIdentityV2Evidence) { s.Grant.PaidAvailable++ }},
		{"unequal_key_budget", func(s *billingLaneFundingIdentityV2Evidence) { s.Grant.KeyBudget++; s.Grant.KeyAvailable++ }},
		{"wrong_amount", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.Amount++ }},
		{"missing_signature", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.Signature = "" }},
		{"initial_lease_after_grant", func(s *billingLaneFundingIdentityV2Evidence) { s.Grant.LeaseExpiresAt-- }},
		{"negative_wallet", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.PaidAfter = -1 }},
		{"oversized_wallet", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.PaidBefore = common.MaxWalletQuota + 1 }},
		{"key_remaining_not_funded", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.KeyRemainingAfter++ }},
		{"negative_key_used", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.KeyUsed = -1 }},
		{"missing_operation_fk", func(s *billingLaneFundingIdentityV2Evidence) { s.Funding.LedgerOperationID = 0 }},
		{"missing_header", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingOperation = BalanceLedgerOperation{} }},
		{"different_header_id", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingOperation.Id++ }},
		{"different_header_user", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingOperation.UserId++ }},
		{"header_idempotency_mismatch", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingOperation.IdempotencyKey = "recharge" }},
		{"header_signature_mismatch", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingOperation.OperationSignature = "" }},
		{"header_total_mismatch", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingOperation.TotalAfter++ }},
		{"zero_details", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows = nil }},
		{"duplicate_details", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows = append(s.FundingRows, s.FundingRows[0]) }},
		{"missing_detail_id", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].Id = 0 }},
		{"detail_wrong_header", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].OperationId++ }},
		{"detail_wrong_user", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].UserId++ }},
		{"detail_wrong_account", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].Account = string(AccountBonus) }},
		{"detail_wrong_delta", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].Delta++ }},
		{"detail_wrong_balance", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].BalanceAfter++ }},
		{"detail_wrong_total", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].TotalBefore++ }},
		{"detail_wrong_reason", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].Reason = "recharge" }},
		{"detail_wrong_reference_type", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].ReferenceType = "recharge" }},
		{"detail_wrong_reference_id", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].ReferenceId = "other" }},
		{"detail_wrong_idempotency", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].IdempotencyKey = "other" }},
		{"detail_request_scope", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].RequestId = "request" }},
		{"detail_operator", func(s *billingLaneFundingIdentityV2Evidence) { s.FundingRows[0].OperatorId = 1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := paidFundingIdentityV2Fixture(t)
			tc.edit(&s)
			got, err := deriveOfflinePaidFundingWalletIdentityV2(s)
			require.ErrorIs(t, err, moneyidentity.ErrUnattributable)
			require.Equal(t, moneyidentity.WalletAssociation{}, got)
		})
	}
}

func TestOfflinePaidFundingWalletIdentityV2RejectsSameIDUnrelatedRecharge(t *testing.T) {
	s := paidFundingIdentityV2Fixture(t)
	// A real unrelated operation may coincide in textual reference and numeric
	// ID. Its consistent credit header/detail still cannot be funding evidence.
	entry := LedgerEntry{UserId: 3, Account: AccountPaid, Delta: 100, Reason: "payment_recharge",
		ReferenceType: "payment", ReferenceId: s.Funding.TransferID, IdempotencyKey: "payment:" + s.Funding.TransferID}
	s.FundingOperation = BalanceLedgerOperation{Id: 7, IdempotencyKey: entry.IdempotencyKey, UserId: 3,
		Operation: string(ledgerOpCredit), OperationSignature: ledgerOperationSignature(entry, ledgerOpCredit), TotalBefore: 400, TotalAfter: 500}
	s.FundingRows = []BalanceLedger{{Id: 8, OperationId: 7, UserId: 3, IdempotencyKey: entry.IdempotencyKey,
		Account: string(AccountPaid), Delta: 100, BalanceBefore: 400, BalanceAfter: 500, TotalBefore: 400, TotalAfter: 500,
		Reason: entry.Reason, ReferenceType: entry.ReferenceType, ReferenceId: entry.ReferenceId}}
	got, err := deriveOfflinePaidFundingWalletIdentityV2(s)
	require.ErrorIs(t, err, moneyidentity.ErrUnattributable)
	require.Equal(t, moneyidentity.WalletAssociation{}, got)
}

func TestOfflinePaidFundingWalletIdentityV2RejectsMissingOriginalFingerprint(t *testing.T) {
	for _, fingerprint := range []string{"", "not-hex", strings.Repeat("0", 64)} {
		s := paidFundingIdentityV2Fixture(t)
		s.Grant.Binding.TokenFingerprint = fingerprint
		s.Funding.Binding = s.Grant.Binding
		// Even a zero digest that passes the V1 hex format and signature does
		// not become a usable original Key identity in the V2 contract.
		if signature, err := billingLaneV1FundingSignature(s.Grant.Binding, s.Funding.TransferID, s.Funding.Amount, s.Funding.InitialLeaseExpiresAt); err == nil {
			s.Funding.Signature = signature
		}
		got, err := deriveOfflinePaidFundingWalletIdentityV2(s)
		require.ErrorIs(t, err, moneyidentity.ErrUnattributable)
		require.Equal(t, moneyidentity.WalletAssociation{}, got)
	}
}

func TestOfflinePaidFundingWalletIdentityV2DoesNotProvePersistence(t *testing.T) {
	// No DB/transaction is involved: these coherent records were manufactured
	// here. Acceptance MUST NOT be treated as provenance or COMMIT proof.
	s := paidFundingIdentityV2Fixture(t)
	got, err := deriveOfflinePaidFundingWalletIdentityV2(s)
	require.NoError(t, err)
	require.NotEqual(t, moneyidentity.WalletAssociation{}, got)
}
