package model

import (
	"context"
	"crypto/sha256"

	"gorm.io/gorm"
)

// PaidLaneV1TerminalUsageProof carries aggregate evidence from the same trusted
// one-shot native buffered or terminal SSE response. Its type and digests alone
// do not authenticate provenance. Client input, logs, a different attempt and
// estimated usage cannot supply it. Fields are excluded from JSON payloads.
type PaidLaneV1TerminalUsageProof struct {
	OutboundDigest         [sha256.Size]byte `json:"-"`
	TerminalResponseDigest [sha256.Size]byte `json:"-"`
	PromptTokens           int               `json:"-"`
	CompletionTokens       int               `json:"-"`
	NativeStream           bool              `json:"-"`
	TotalTokens            int               `json:"-"`
}

// MarkDispatch exposes the existing sealed lab transition without exposing its
// capability or DB. Fresh is true only for this call's acknowledged outer
// COMMIT, never for lookup/replay, a savepoint, cancellation or ambiguous COMMIT.
// A fresh mark is still not proof of delivery and performs no network I/O.
func (s *PaidLaneV1Store) MarkDispatch(ctx context.Context, ref PaidLaneV1OwnerRef, outboundDigest [sha256.Size]byte, clientIP string) (PaidLaneV1Receipt, bool, error) {
	return s.markDispatch(ctx, ref, outboundDigest, clientIP)
}

// Observe atomically retains original-owner usage, without settling or releasing
// funds. The primitive verifies the canonical quote and exact immutable evidence
// on both fresh writes and replay. Only the store's own acknowledged outer COMMIT
// returns a committed receipt and the matching aggregate proof. Unknown COMMIT
// returns neither: recover by original request ID, never redispatch or refund.
// The proof echo binds this acknowledgement to the supplied trusted evidence;
// it is not independent proof that arbitrary caller-supplied data came upstream.
func (s *PaidLaneV1Store) Observe(ctx context.Context, ref PaidLaneV1OwnerRef, proof PaidLaneV1TerminalUsageProof) (PaidLaneV1Receipt, PaidLaneV1TerminalUsageProof, error) {
	if err := s.validate(ctx, ref); err != nil {
		return PaidLaneV1Receipt{}, PaidLaneV1TerminalUsageProof{}, err
	}
	var receipt PaidLaneV1Receipt
	err := s.db.Session(&gorm.Session{NewDB: true, Context: ctx}).Transaction(func(tx *gorm.DB) error {
		cap, err := s.ownerMutationCapability(tx)
		if err != nil {
			return err
		}
		receipt, err = observeBillingLaneV1TerminalUsageTx(tx, cap, ref, billingLaneV1TerminalUsageProof(proof))
		return err
	})
	if err != nil {
		return PaidLaneV1Receipt{}, PaidLaneV1TerminalUsageProof{}, err
	}
	if err = ctx.Err(); err != nil {
		return PaidLaneV1Receipt{}, PaidLaneV1TerminalUsageProof{}, err
	}
	receipt.Committed = true
	return receipt, proof, nil
}
