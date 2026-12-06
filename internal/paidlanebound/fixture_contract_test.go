package paidlanebound_test

import (
	"crypto/sha256"
	"testing"

	"github.com/QuantumNous/new-api/internal/paidlanebound"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
)

// These are synthetic, test-only provider contracts. They are not token
// estimates, captured real responses, or qualification of any actual upstream.
// In particular, an official Chat request has no qualified input bound merely
// because a local tokenizer or a different Responses request produced a count.
// Nothing in this file registers a production verifier or allocates money.
type syntheticBoundRecord struct {
	target                 paidlanebound.Target
	visibleInputCeiling    int
	hiddenInputCeiling     int
	inputContractComplete  bool
	outputIncludesThinking bool
	extraFeesExcluded      bool
}

// Verification deliberately cannot create evidence from its argument. The
// record is independently fixed before the requested target is presented.
// Repeated reads return the same evidence, rather than consuming or widening it.
func (record syntheticBoundRecord) verify(target paidlanebound.Target) (paidlanebound.Coverage, error) {
	if target != record.target {
		return paidlanebound.Coverage{}, paidlanebound.ErrUnproven
	}
	return paidlanebound.Coverage{
		Target:                  record.target,
		MaxBilledInputTokens:    record.visibleInputCeiling + record.hiddenInputCeiling,
		PlainNativeOpenAIText:   true,
		CoversAllBilledInput:    record.inputContractComplete,
		EnforcedBilledOutputCap: record.outputIncludesThinking,
		OnlyFrozenTextRatioFees: record.extraFeesExcluded,
	}, nil
}

func syntheticBoundQuote(t *testing.T) (paidlanequote.Quote, []byte, [sha256.Size]byte) {
	t.Helper()
	// These exact bytes are the hypothetical final outbound payload. The
	// synthetic contract declares 80 visible + 23 implicit/framing input tokens
	// and at most 20 total completion tokens, including any billed reasoning.
	// The numbers are declarations of this fixture, NOT a count of this text.
	body := []byte(`{"model":"sealed-synthetic-text","messages":[{"role":"user","content":"synthetic only"}],"max_completion_tokens":20}`)
	quote := paidlanequote.Quote{
		Version: 1, Model: "sealed-synthetic-text", Group: "sealed-synthetic-group",
		GroupConfigVersion: 7, ChannelID: 3, ModelRatio: 0.1, CompletionRatio: 2,
		GroupRatio: 0.5, OutputLimit: 20, OutboundDigest: sha256.Sum256(body),
	}
	_, digest, err := paidlanequote.Canonical(quote)
	require.NoError(t, err)
	return quote, body, digest
}

func syntheticOriginalScope() paidlanebound.Scope {
	return paidlanebound.Scope{
		RequestID:               "synthetic-original-request",
		OwnerCommitment:         sha256.Sum256([]byte("synthetic-original-owner-generation-1")),
		RouteAccountCommitment:  sha256.Sum256([]byte("synthetic-original-account-generation-1")),
		BillingPolicyCommitment: sha256.Sum256([]byte("synthetic-original-billing-policy-1")),
	}
}

func syntheticIsolatedScope() paidlanebound.Scope {
	return paidlanebound.Scope{
		RequestID:               "synthetic-isolated-request",
		OwnerCommitment:         sha256.Sum256([]byte("synthetic-isolated-owner-generation-1")),
		RouteAccountCommitment:  sha256.Sum256([]byte("synthetic-isolated-account-generation-1")),
		BillingPolicyCommitment: sha256.Sum256([]byte("synthetic-isolated-billing-policy-1")),
	}
}

func syntheticRecord(target paidlanebound.Target) syntheticBoundRecord {
	return syntheticBoundRecord{
		target: target, visibleInputCeiling: 80, hiddenInputCeiling: 23,
		inputContractComplete: true, outputIncludesThinking: true, extraFeesExcluded: true,
	}
}

func TestSealedSyntheticBoundRequiresIndependentlyRegisteredOriginalScope(t *testing.T) {
	quote, body, quoteDigest := syntheticBoundQuote(t)
	originalRecord := syntheticRecord(paidlanebound.Target{
		Scope: syntheticOriginalScope(), QuoteDigest: quoteDigest, OutboundDigest: quote.OutboundDigest,
	})
	// Trusted caller state is assembled separately. Never obtain expected
	// request/account/owner/policy identity by copying an offered proof's scope.
	isolatedScope := syntheticIsolatedScope()
	require.NotEqual(t, originalRecord.target.Scope, isolatedScope)

	// Identical model, body, channel and prices cannot transfer a proof from
	// the original account/request into an isolated account/request.
	hold, err := paidlanebound.MinimumHold(isolatedScope, quote, body, originalRecord.verify)
	require.ErrorIs(t, err, paidlanebound.ErrUnproven)
	require.Zero(t, hold)

	// Even a broken adapter returning another request's registered evidence
	// must be rejected by the actual funding-bound boundary.
	wrongScopeProof, err := originalRecord.verify(originalRecord.target)
	require.NoError(t, err)
	hold, err = paidlanebound.MinimumHold(isolatedScope, quote, body,
		func(paidlanebound.Target) (paidlanebound.Coverage, error) { return wrongScopeProof, nil })
	require.ErrorIs(t, err, paidlanebound.ErrUnproven)
	require.Zero(t, hold)

	// Only this separately supplied hypothetical isolated-provider contract
	// qualifies the exact original allocation. No real-provider claim is made.
	isolatedRecord := syntheticRecord(paidlanebound.Target{
		Scope: syntheticIsolatedScope(), QuoteDigest: quoteDigest, OutboundDigest: quote.OutboundDigest,
	})
	hold, err = paidlanebound.MinimumHold(isolatedScope, quote, body, isolatedRecord.verify)
	require.NoError(t, err)
	require.Equal(t, 8, hold, "ceil((80+23+20*2)*0.1*0.5); includes hidden input and all output")
	require.ErrorIs(t, paidlanebound.CheckHold(7, isolatedScope, quote, body, isolatedRecord.verify), paidlanebound.ErrInsufficientHold)
	require.NoError(t, paidlanebound.CheckHold(8, isolatedScope, quote, body, isolatedRecord.verify))

	// Bound verification is a repeatable read, not a debit or a dispatch.
	// Database reservation/dispatch deduplication must be tested separately.
	repeatedHold, err := paidlanebound.MinimumHold(isolatedScope, quote, body, isolatedRecord.verify)
	require.NoError(t, err)
	require.Equal(t, hold, repeatedHold)
	require.Equal(t, syntheticOriginalScope(), originalRecord.target.Scope)
}

func TestSealedSyntheticBoundCannotExtendRegisteredAuthority(t *testing.T) {
	quote, body, quoteDigest := syntheticBoundQuote(t)
	record := syntheticRecord(paidlanebound.Target{
		Scope: syntheticIsolatedScope(), QuoteDigest: quoteDigest, OutboundDigest: quote.OutboundDigest,
	})
	for _, tc := range []struct {
		name   string
		mutate func(*paidlanebound.Scope)
	}{
		{"new-request-same-body", func(scope *paidlanebound.Scope) { scope.RequestID = "synthetic-next-request" }},
		{"new-owner-generation", func(scope *paidlanebound.Scope) { scope.OwnerCommitment[0] ^= 1 }},
		{"different-account-same-channel", func(scope *paidlanebound.Scope) { scope.RouteAccountCommitment[0] ^= 1 }},
		{"changed-billing-policy", func(scope *paidlanebound.Scope) { scope.BillingPolicyCommitment[0] ^= 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := syntheticIsolatedScope()
			tc.mutate(&scope)
			hold, err := paidlanebound.MinimumHold(scope, quote, body, record.verify)
			require.ErrorIs(t, err, paidlanebound.ErrUnproven)
			require.Zero(t, hold)
		})
	}

	t.Run("requote-does-not-register-changed-bytes", func(t *testing.T) {
		changedBody := append(append([]byte(nil), body...), ' ')
		changedQuote := quote
		changedQuote.OutboundDigest = sha256.Sum256(changedBody)
		hold, err := paidlanebound.MinimumHold(syntheticIsolatedScope(), changedQuote, changedBody, record.verify)
		require.ErrorIs(t, err, paidlanebound.ErrUnproven)
		require.Zero(t, hold)
	})
	t.Run("requote-does-not-register-new-price", func(t *testing.T) {
		changedQuote := quote
		changedQuote.GroupRatio = 0.6
		hold, err := paidlanebound.MinimumHold(syntheticIsolatedScope(), changedQuote, body, record.verify)
		require.ErrorIs(t, err, paidlanebound.ErrUnproven)
		require.Zero(t, hold)
	})
}

func TestSealedSyntheticBoundWithholdsIncompleteProviderContract(t *testing.T) {
	quote, body, quoteDigest := syntheticBoundQuote(t)
	record := syntheticRecord(paidlanebound.Target{
		Scope: syntheticIsolatedScope(), QuoteDigest: quoteDigest, OutboundDigest: quote.OutboundDigest,
	})
	for _, tc := range []struct {
		name   string
		mutate func(*syntheticBoundRecord)
	}{
		{"hidden-prompt-not-proven", func(r *syntheticBoundRecord) { r.inputContractComplete = false }},
		{"output-cap-excludes-billed-reasoning", func(r *syntheticBoundRecord) { r.outputIncludesThinking = false }},
		{"unknown-additional-fees", func(r *syntheticBoundRecord) { r.extraFeesExcluded = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			incomplete := record
			tc.mutate(&incomplete)
			hold, err := paidlanebound.MinimumHold(syntheticIsolatedScope(), quote, body, incomplete.verify)
			require.ErrorIs(t, err, paidlanebound.ErrUnproven)
			require.Zero(t, hold)
		})
	}
}
