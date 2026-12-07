package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/QuantumNous/new-api/model"
)

// Exact body plus SHA256(method + "\n" + exact target URL), not authority alone.
type ScopedChatDispatchBinding struct{ OutboundDigest, TargetDigest [sha256.Size]byte }

// No exported issuer. Only the private isolated original-hold adapter may join
// actual ingress/price proofs to the committed claim. Zero values are unusable.
type ScopedChatDispatchPermit struct {
	claim *model.ScopedChatCommittedClaim
}

func (*ScopedChatDispatchPermit) String() string   { return "[scoped Chat dispatch permit]" }
func (*ScopedChatDispatchPermit) GoString() string { return "[scoped Chat dispatch permit]" }
func (*ScopedChatDispatchPermit) Format(s fmt.State, _ rune) {
	_, _ = s.Write([]byte("[scoped Chat dispatch permit]"))
}
func (p *ScopedChatDispatchPermit) Consume(ctx context.Context, b ScopedChatDispatchBinding) error {
	if p == nil || p.claim == nil {
		return model.ErrScopedChatClaimUnavailable
	}
	return p.claim.Consume(ctx, b.OutboundDigest, b.TargetDigest)
}
