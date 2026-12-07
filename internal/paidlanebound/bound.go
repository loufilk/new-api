// Package paidlanebound defines the funding admission contract for the sealed
// native OpenAI text lane. It has no default verifier, transport, or runtime
// caller. A local estimate is not evidence of an upstream token ceiling.
package paidlanebound

import (
	"crypto/sha256"
	"errors"
	"regexp"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/shopspring/decimal"
)

var ErrUnproven = errors.New("sealed paid-lane cost bound is unavailable")
var ErrInsufficientHold = errors.New("sealed paid-lane hold does not cover its verified cost bound")

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Scope must be assembled from independent trusted server state, not copied
// from Coverage. RequestID is the opaque original owner row's primary ID;
// OwnerCommitment identifies its immutable allocation/credential generation.
// RouteAccountCommitment binds the selected upstream deployment, billing
// account and credential generation. BillingPolicyCommitment binds that
// account's effective provider policy/plan revision. The commitments are
// opaque server-issued identities, never raw Keys or customer/provider data.
type Scope struct {
	RequestID               string
	OwnerCommitment         [sha256.Size]byte
	RouteAccountCommitment  [sha256.Size]byte
	BillingPolicyCommitment [sha256.Size]byte
}

func (s Scope) valid() bool {
	return requestIDPattern.MatchString(s.RequestID) && s.OwnerCommitment != [sha256.Size]byte{} &&
		s.RouteAccountCommitment != [sha256.Size]byte{} && s.BillingPolicyCommitment != [sha256.Size]byte{}
}

// Target identifies one request, its original allocation and provider
// billing scope, plus the exact quote and bytes. The quote digest includes
// the model, group, channel, output limit and frozen price ratios.
type Target struct {
	Scope
	QuoteDigest, OutboundDigest [sha256.Size]byte
}

// Coverage is a trusted server verifier's result, not a client payload. It
// must account for any provider message framing/implicit context as well as
// the input text. The output limit must bind all billed output, including
// reasoning if billed as completion tokens. Unknown evidence is false.
type Coverage struct {
	Target
	MaxBilledInputTokens    int
	PlainNativeOpenAIText   bool
	CoversAllBilledInput    bool
	EnforcedBilledOutputCap bool
	OnlyFrozenTextRatioFees bool
}

// Verifier must come from a trusted, qualified server adapter. It is not an
// estimator, feature flag, usage from another request, or client assertion.
// There is deliberately no implementation here. If no provider/protocol
// contract proves every field, the request is not eligible for the lane.
type Verifier func(Target) (Coverage, error)

// MinimumHold uses the same decimal token-ratio multiplication as actual
// settlement. Reserving the ceiling is conservative relative to half-away
// rounding. Oversized amounts are rejected, never accepted through clamping.
func MinimumHold(scope Scope, quote paidlanequote.Quote, outbound []byte, verify Verifier) (int, error) {
	if verify == nil || !scope.valid() || len(outbound) == 0 || quote.OutputLimit <= 0 || quote.OutputLimit > common.MaxRequestTokens {
		return 0, ErrUnproven
	}
	_, quoteDigest, err := paidlanequote.Canonical(quote)
	if err != nil || sha256.Sum256(outbound) != quote.OutboundDigest {
		return 0, ErrUnproven
	}
	target := Target{Scope: scope, QuoteDigest: quoteDigest, OutboundDigest: quote.OutboundDigest}
	proof, err := verify(target)
	if err != nil || proof.Target != target || proof.MaxBilledInputTokens <= 0 || proof.MaxBilledInputTokens > common.MaxRequestTokens ||
		!proof.PlainNativeOpenAIText || !proof.CoversAllBilledInput || !proof.EnforcedBilledOutputCap || !proof.OnlyFrozenTextRatioFees {
		return 0, ErrUnproven
	}

	amount := decimal.NewFromInt(int64(proof.MaxBilledInputTokens)).
		Add(decimal.NewFromInt(int64(quote.OutputLimit)).Mul(decimal.NewFromFloat(quote.CompletionRatio))).
		Mul(decimal.NewFromFloat(quote.ModelRatio)).Mul(decimal.NewFromFloat(quote.GroupRatio)).Ceil()
	if amount.GreaterThan(decimal.NewFromInt(common.MaxQuota)) {
		return 0, ErrUnproven
	}
	quota, err := common.QuotaFromDecimalStrict(amount)
	if err != nil || quota < 0 {
		return 0, ErrUnproven
	}
	return max(quota, 1), nil
}

// CheckHold does not allocate funds. It checks an amount before the original
// owner/available-balance transaction; the caller must still reserve exactly
// one identified owner's funds, never fall back to ordinary billing on error.
func CheckHold(held int, scope Scope, quote paidlanequote.Quote, outbound []byte, verify Verifier) error {
	minimum, err := MinimumHold(scope, quote, outbound, verify)
	if err != nil {
		return err
	}
	if held < minimum || held > common.MaxQuota {
		return ErrInsufficientHold
	}
	return nil
}
