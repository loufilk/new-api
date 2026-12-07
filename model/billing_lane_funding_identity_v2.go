package model

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/moneyidentity"
)

// billingLaneFundingIdentityV2Evidence is an OFFLINE, caller-supplied copy of
// the original V1 funding records. LinkedFundingID must be read from the grant's
// persisted funding_transfer_id, never filled from Funding.TransferID to make
// the input agree. The snapshot producer and its commit provenance are absent.
// No field, including a matching signature, authenticates supplied evidence.
//
// This input is deliberately not a complete grant activity inventory. The
// current lane control is not used: an original funding association survives
// later stop/drain or a newer control epoch, and grants no current authority.
// No records are loaded, mutated, persisted, exposed or logged here.
type billingLaneFundingIdentityV2Evidence struct {
	Grant            billingLaneV1Grant
	LinkedFundingID  string
	Funding          billingLaneV1Transfer
	FundingOperation BalanceLedgerOperation
	FundingRows      []BalanceLedger
}

// deriveOfflinePaidFundingWalletIdentityV2 checks only the internally consistent
// original paid funding operation and classifies its HEADER as FundLane. It does
// not authorize dispatch, settle, return, close, or any other money transition.
// Success is not COMMIT acknowledgement, writer fencing, a complete inventory,
// or verification of general/empty wallet headers. No runtime caller exists.
//
// V1 has no independently identified Key movement. Its finite-Key binding is
// retained in the wallet scope, but no KeyAssociation or KeyMovementID is made.
func deriveOfflinePaidFundingWalletIdentityV2(s billingLaneFundingIdentityV2Evidence) (moneyidentity.WalletAssociation, error) {
	bad := func() (moneyidentity.WalletAssociation, error) {
		return moneyidentity.WalletAssociation{}, moneyidentity.ErrUnattributable
	}
	g, f, b := s.Grant, s.Funding, s.Grant.Binding
	if !g.valid() || !f.Binding.same(b) || f.TransferID != s.LinkedFundingID ||
		f.Amount != g.PaidBudget || f.Amount != g.KeyBudget || f.LedgerOperationID <= 0 ||
		f.InitialLeaseExpiresAt > g.LeaseExpiresAt || len(s.FundingRows) != 1 {
		return bad()
	}
	// Use exactly the V1 funding signature and ledger predicates, not a prefix
	// match or a label-based guess. A matching digest still is NOT authentication.
	signature, err := billingLaneV1FundingSignature(b, f.TransferID, f.Amount, f.InitialLeaseExpiresAt)
	if err != nil || signature != f.Signature {
		return bad()
	}
	for _, value := range []int{f.PaidBefore, f.PaidAfter, f.KeyRemainingBefore, f.KeyRemainingAfter, f.KeyUsed} {
		if value < 0 || value > common.MaxWalletQuota {
			return bad()
		}
	}
	if int64(f.PaidBefore)-int64(f.PaidAfter) != int64(f.Amount) ||
		int64(f.KeyRemainingBefore)-int64(f.KeyRemainingAfter) != int64(f.Amount) {
		return bad()
	}
	entry := billingLaneV1FundingEntry(b, f.TransferID, f.Amount)
	op, row := s.FundingOperation, s.FundingRows[0]
	if op.Id != f.LedgerOperationID || op.IdempotencyKey != entry.IdempotencyKey || !verifyReplay(&op, entry, ledgerOpDebit) ||
		op.TotalBefore != f.PaidBefore || op.TotalAfter != f.PaidAfter || row.Id <= 0 || row.OperationId != op.Id ||
		row.IdempotencyKey != entry.IdempotencyKey || row.UserId != b.UserID || row.Account != string(AccountPaid) ||
		row.Delta != -f.Amount || row.BalanceBefore != f.PaidBefore || row.BalanceAfter != f.PaidAfter ||
		row.TotalBefore != op.TotalBefore || row.TotalAfter != op.TotalAfter || row.Reason != entry.Reason ||
		row.ReferenceType != entry.ReferenceType || row.ReferenceId != entry.ReferenceId || row.RequestId != "" || row.OperatorId != 0 {
		return bad()
	}
	fingerprint, err := hex.DecodeString(b.TokenFingerprint)
	if err != nil || len(fingerprint) != sha256.Size {
		return bad()
	}
	key, err := moneyidentity.BindOriginalKey(moneyidentity.UserID(b.UserID), int64(b.TokenID), b.TokenRevision, [sha256.Size]byte(fingerprint))
	if err != nil {
		return bad()
	}
	scope, err := moneyidentity.ForPaidLane(moneyidentity.Lane{
		User: moneyidentity.UserID(b.UserID), Grant: moneyidentity.GrantID(b.LaneID),
		Epoch: b.Epoch, HolderGeneration: b.Generation, Funding: moneyidentity.FundingTransferID(f.TransferID),
		Key: key, Purpose: moneyidentity.FundLane,
	})
	if err != nil {
		return bad()
	}
	return moneyidentity.AssociateWallet(moneyidentity.LedgerOperationID(op.Id), moneyidentity.UserID(b.UserID), scope)
}
