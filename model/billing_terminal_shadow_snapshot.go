package model

import "github.com/QuantumNous/new-api/internal/billingshadow"

// NewBillingTerminalShadowSnapshot is a dormant, memory-only verification seam
// for a complete frozen synthetic fixture. There are no callers in the runtime,
// migrations, workers, recovery paths, financial mutations or DB reads here.
// Pass whole owner values: JSON DTOs deliberately omit original token identity
// and recovery evidence and cannot be used for exact owner-copy verification.
//
// The returned sealed snapshot retains all original IDs/fields in memory and
// allows only bounded paging, opaque cursors and exact copy verification. It
// cannot establish database snapshot completeness, legacy NULL provenance,
// ledger correctness, or archive eligibility. Never prune the original owner
// or use this inventory as a money-authority or a recovery source.
func NewBillingTerminalShadowSnapshot(rows []BillingFinalization) (*billingshadow.Snapshot, error) {
	return billingshadow.NewSnapshot(rows)
}
