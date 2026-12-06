package service

import (
	"context"
	"crypto/sha256"
	"fmt"

	"github.com/QuantumNous/new-api/internal/paidlanebound"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
)

// Assemble this identity only from the originally selected trusted route,
// billing account/credential generation, and effective provider policy.
// It is independent of the verifier's Coverage. Neither credentials nor
// client-supplied policy/route attributes belong in this value.
type paidLaneProviderBillingRef struct {
	channelID int
	// Exact wire name from the originally selected trusted route and policy, not Coverage.
	upstreamModel           string
	routeAccountCommitment  [sha256.Size]byte
	billingPolicyCommitment [sha256.Size]byte
}

// Private and sealed by default. No production adapter can infer trusted
// coverage from local token estimates, another endpoint, or another account.
// The verifier is a pure evidence callback; it must not dispatch a request or
// mutate funds. The selected transport must separately pin the same account.
type paidLaneBoundAdmission struct {
	provider paidLaneProviderBillingRef
	// Independent name from the original server-authorized request. V1 uses
	// this same name in its tariff quote; a current alias is not authority.
	originModel string
	verify      paidlanebound.Verifier
}

func paidLaneBoundScope(owner paidLaneOwnerRef, provider paidLaneProviderBillingRef) paidlanebound.Scope {
	// All textual owner fields are restricted identifiers or a fixed
	// fingerprint, so NUL-delimited canonical identity fields are unambiguous.
	// Quote and exact outbound bytes are independently committed by Target.
	identity := fmt.Appendf(nil, "sealed-paid-lane-owner-scope-v1\x00%s\x00%s\x00%d\x00%d\x00%d\x00%d\x00%s\x00%d\x00%d\x00%d",
		owner.RequestID, owner.LaneID, owner.Epoch, owner.Generation, owner.UserID, owner.TokenID,
		owner.TokenFingerprint, owner.TokenRevision, owner.UserAuthVersion, owner.UserRevision)
	return paidlanebound.Scope{
		RequestID: owner.RequestID, OwnerCommitment: sha256.Sum256(identity),
		RouteAccountCommitment:  provider.routeAccountCommitment,
		BillingPolicyCommitment: provider.billingPolicyCommitment,
	}
}

// Owns the bounds-before-funds order for both isolated service reserve seams.
// outbound must be the frozen, exact body the selected transport would consume.
// attempted is false when no mutation callback was invoked and true even if
// a reserve acknowledgment was lost. It does not grant a dispatch permit.
func (a paidLaneBoundAdmission) reserve(ctx context.Context, store paidLaneOwnerModelStore, owner paidLaneOwnerRef, quote paidLaneTextQuote, outbound []byte, clientIP string) (receipt model.PaidLaneV1Receipt, attempted bool, err error) {
	if ctx == nil || ctx.Err() != nil || store == nil || !owner.valid() || a.verify == nil || a.provider.channelID != quote.ChannelID ||
		!paidLaneSupportedModel(a.originModel) || a.originModel != quote.Model || !paidLaneSupportedModel(a.provider.upstreamModel) {
		return receipt, false, errPaidLaneAdapter
	}
	canonical, digest, err := paidlanequote.Canonical(paidlanequote.Quote(quote))
	if err != nil || digest != owner.QuoteDigest || validatePaidLaneOutbound(outbound, a.provider.upstreamModel, quote.OutputLimit) != nil {
		return receipt, false, errPaidLaneAdapter
	}
	if paidlanebound.CheckHold(owner.Reserved, paidLaneBoundScope(owner, a.provider), paidlanequote.Quote(quote), outbound, a.verify) != nil || ctx.Err() != nil {
		return receipt, false, errPaidLaneAdapter
	}
	receipt, err = store.Reserve(ctx, paidLaneModelOwnerRef(owner), canonical, clientIP)
	if err != nil {
		// The callback was invoked: a missing acknowledgment does not prove
		// rollback. Never hand a partially populated receipt to the caller.
		return model.PaidLaneV1Receipt{}, true, err
	}
	if err = ctx.Err(); err != nil {
		return model.PaidLaneV1Receipt{}, true, err
	}
	return receipt, true, nil
}
