package model

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/QuantumNous/new-api/common"
)

// This is a pure allocation plan, NOT a capability and NOT evidence that a
// funding transaction committed. A future adapter must populate every field
// from the same locked PG user/Key snapshot, never from cached/client data.
// No cleartext Key is accepted by the model or embedded in its signature.
type billingLaneV1FundingSnapshot struct {
	Binding       billingLaneV1Binding
	UserEnabled   bool
	KeyEnabled    bool
	KeyUnlimited  bool
	KeyExpiresAt  int64
	PaidAvailable int
	KeyRemaining  int
	KeyUsed       int
}

type billingLaneV1AllocationPlan struct {
	TransferID         string
	Binding            billingLaneV1Binding
	Amount             int
	PaidBefore         int
	PaidAfter          int
	KeyRemainingBefore int
	KeyRemainingAfter  int
	KeyUsedBefore      int
	KeyUsedAfter       int
	// Signature freezes the requested transfer, not the mutable before/after
	// snapshots. A replay must load its immutable committed transfer receipt;
	// recomputing from today's balances would deduct twice.
	Signature string
}

func planBillingLaneV1Allocation(s billingLaneV1FundingSnapshot, transferID string, amount int, databaseNow int64) (billingLaneV1AllocationPlan, error) {
	if !s.Binding.valid() || !billingLaneV1ID.MatchString(transferID) || amount <= 0 || amount > common.MaxQuota ||
		databaseNow <= 0 || !s.UserEnabled || !s.KeyEnabled || s.KeyUnlimited ||
		s.KeyExpiresAt != -1 && s.KeyExpiresAt <= databaseNow ||
		s.PaidAvailable < amount || s.PaidAvailable > common.MaxWalletQuota ||
		s.KeyRemaining < amount || s.KeyRemaining > common.MaxWalletQuota ||
		s.KeyUsed < 0 || s.KeyUsed > common.MaxWalletQuota {
		return billingLaneV1AllocationPlan{}, errBillingLaneV1Plan
	}
	identity := struct {
		Version    int
		Kind       string
		TransferID string
		Binding    billingLaneV1Binding
		Amount     int
	}{1, "paid_lane_allocation", transferID, s.Binding, amount}
	encoded, err := common.Marshal(identity)
	if err != nil {
		return billingLaneV1AllocationPlan{}, err
	}
	signature := sha256.Sum256(encoded)
	return billingLaneV1AllocationPlan{
		TransferID: transferID, Binding: s.Binding, Amount: amount,
		PaidBefore: s.PaidAvailable, PaidAfter: s.PaidAvailable - amount,
		KeyRemainingBefore: s.KeyRemaining, KeyRemainingAfter: s.KeyRemaining - amount,
		KeyUsedBefore: s.KeyUsed, KeyUsedAfter: s.KeyUsed,
		Signature: hex.EncodeToString(signature[:]),
	}, nil
}
