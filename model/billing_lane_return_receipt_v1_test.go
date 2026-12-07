package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Source-only proof corruption fixtures. No SQL, wallet or Key mutation is
// performed by these cases; a successful predicate is not a commit receipt.
func TestBillingLaneV1ReturnReceiptAndCreditRequireExactOriginalEvidence(t *testing.T) {
	grant, _ := laneV1PlanFixture()
	b := grant.Binding
	r := billingLaneV1Return{ReturnID: "return-proof-1", Binding: b, FundingTransferID: "allocation-proof-1",
		Amount: 30, PaidBefore: 70, PaidAfter: 100, KeyRemainingBefore: 90, KeyRemainingAfter: 120,
		KeyUsed: 7, LedgerOperationID: 8}
	entry := billingLaneV1ReturnEntry(b, r.ReturnID, r.Amount)
	op := BalanceLedgerOperation{Id: r.LedgerOperationID, IdempotencyKey: entry.IdempotencyKey,
		UserId: b.UserID, Operation: string(ledgerOpCredit),
		OperationSignature: ledgerOperationSignature(entry, ledgerOpCredit),
		TotalBefore:        r.PaidBefore, TotalAfter: r.PaidAfter}
	line := BalanceLedger{Id: 9, OperationId: op.Id, IdempotencyKey: entry.IdempotencyKey,
		UserId: b.UserID, Account: string(AccountPaid), Delta: r.Amount,
		BalanceBefore: r.PaidBefore, BalanceAfter: r.PaidAfter, TotalBefore: op.TotalBefore,
		TotalAfter: op.TotalAfter, Reason: entry.Reason, ReferenceType: entry.ReferenceType, ReferenceId: entry.ReferenceId}
	require.True(t, billingLaneV1ReturnReceiptMatches(r, b, r.FundingTransferID))
	require.True(t, billingLaneV1ReturnCreditMatches(r, &op, []BalanceLedger{line}))

	for _, tc := range []struct {
		name string
		edit func(*billingLaneV1Return)
	}{
		{"foreign_generation", func(r *billingLaneV1Return) { r.Binding.Generation++ }},
		{"foreign_allocation", func(r *billingLaneV1Return) { r.FundingTransferID = "another-funding" }},
		{"wrong_paid_delta", func(r *billingLaneV1Return) { r.PaidAfter++ }},
		{"wrong_key_delta", func(r *billingLaneV1Return) { r.KeyRemainingAfter++ }},
		{"negative_key_used", func(r *billingLaneV1Return) { r.KeyUsed = -1 }},
		{"missing_ledger_header", func(r *billingLaneV1Return) { r.LedgerOperationID = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := r
			tc.edit(&bad)
			require.False(t, billingLaneV1ReturnReceiptMatches(bad, b, r.FundingTransferID))
		})
	}
	for _, tc := range []struct {
		name string
		edit func(*BalanceLedgerOperation, *BalanceLedger)
	}{
		{"forged_header_total", func(op *BalanceLedgerOperation, _ *BalanceLedger) { op.TotalAfter++ }},
		{"relabelled_header", func(op *BalanceLedgerOperation, _ *BalanceLedger) { op.IdempotencyKey += "_other" }},
		{"other_line_parent", func(_ *BalanceLedgerOperation, row *BalanceLedger) { row.OperationId++ }},
		{"other_line_identity", func(_ *BalanceLedgerOperation, row *BalanceLedger) { row.IdempotencyKey += "_other" }},
		{"forged_line_total", func(_ *BalanceLedgerOperation, row *BalanceLedger) { row.TotalBefore++ }},
		{"manual_credit_actor", func(_ *BalanceLedgerOperation, row *BalanceLedger) { row.OperatorId = 1 }},
		{"wrong_credit_wallet", func(_ *BalanceLedgerOperation, row *BalanceLedger) { row.Account = string(AccountBonus) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			header, row := op, line
			tc.edit(&header, &row)
			require.False(t, billingLaneV1ReturnCreditMatches(r, &header, []BalanceLedger{row}))
		})
	}
	require.False(t, billingLaneV1ReturnCreditMatches(r, nil, []BalanceLedger{line}))
	require.False(t, billingLaneV1ReturnCreditMatches(r, &op, []BalanceLedger{line, line}))
}

func TestBillingLaneV1ReturnFundingUsesPersistedAllocationLink(t *testing.T) {
	s := usedPaidInventoryFixture(t)
	require.True(t, billingLaneV1FundingReceiptMatches(s.Grant, s.LinkedFundingID, s.Funding, &s.FundingOperation, s.FundingRows))
	require.False(t, billingLaneV1FundingReceiptMatches(s.Grant, "another-funding", s.Funding, &s.FundingOperation, s.FundingRows))
	s.FundingRows[0].TotalAfter++
	require.False(t, billingLaneV1FundingReceiptMatches(s.Grant, s.LinkedFundingID, s.Funding, &s.FundingOperation, s.FundingRows))
}
