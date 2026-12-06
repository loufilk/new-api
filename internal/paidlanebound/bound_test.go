package paidlanebound

import (
	"crypto/sha256"
	"errors"
	"math"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
)

func laneBoundFixture(t *testing.T) (paidlanequote.Quote, []byte, Coverage) {
	t.Helper()
	body := []byte(`{"model":"fixture-text","messages":[{"role":"user","content":"sample"}],"max_completion_tokens":20}`)
	quote := paidlanequote.Quote{Version: 1, Model: "fixture-text", Group: "fixture-paid", GroupConfigVersion: 7,
		ChannelID: 3, ModelRatio: 0.1, CompletionRatio: 2, GroupRatio: 0.5, OutputLimit: 20, OutboundDigest: sha256.Sum256(body)}
	_, digest, err := paidlanequote.Canonical(quote)
	require.NoError(t, err)
	proof := Coverage{Target: Target{Scope: Scope{RequestID: "fixture-request-a",
		OwnerCommitment: sha256.Sum256([]byte("fixture-owner-a")), RouteAccountCommitment: sha256.Sum256([]byte("fixture-route-account-a")),
		BillingPolicyCommitment: sha256.Sum256([]byte("fixture-plan-a"))}, QuoteDigest: digest, OutboundDigest: quote.OutboundDigest},
		MaxBilledInputTokens: 103, PlainNativeOpenAIText: true, CoversAllBilledInput: true,
		EnforcedBilledOutputCap: true, OnlyFrozenTextRatioFees: true}
	return quote, body, proof
}

func TestMinimumHoldRoundsUpAndChecksBothTokenSides(t *testing.T) {
	quote, body, proof := laneBoundFixture(t)
	verifier := func(target Target) (Coverage, error) {
		require.Equal(t, proof.Target, target)
		return proof, nil
	}
	minimum, err := MinimumHold(proof.Scope, quote, body, verifier)
	require.NoError(t, err)
	require.Equal(t, 8, minimum, "ceiling of (103+20*2)*0.1*0.5, not output-only or zero-output pricing")
	require.ErrorIs(t, CheckHold(7, proof.Scope, quote, body, verifier), ErrInsufficientHold)
	require.NoError(t, CheckHold(8, proof.Scope, quote, body, verifier))
	require.ErrorIs(t, CheckHold(-1, proof.Scope, quote, body, verifier), ErrInsufficientHold)
}

func TestMinimumHoldFailsClosedOnAmbiguousCosts(t *testing.T) {
	quote, body, proof := laneBoundFixture(t)
	for _, tc := range []struct {
		name   string
		mutate func(*Coverage)
	}{
		{"empty-billable-input-ceiling", func(p *Coverage) { p.MaxBilledInputTokens = 0 }},
		{"oversized-input-ceiling", func(p *Coverage) { p.MaxBilledInputTokens = common.MaxRequestTokens + 1 }},
		{"opaque-or-converted-input", func(p *Coverage) { p.PlainNativeOpenAIText = false }},
		{"unproven-provider-framing", func(p *Coverage) { p.CoversAllBilledInput = false }},
		{"unbounded-billable-output", func(p *Coverage) { p.EnforcedBilledOutputCap = false }},
		{"unknown-extra-fee", func(p *Coverage) { p.OnlyFrozenTextRatioFees = false }},
		{"foreign-request-evidence", func(p *Coverage) { p.OutboundDigest[0] ^= 1 }},
		{"foreign-price-evidence", func(p *Coverage) { p.QuoteDigest[0] ^= 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := proof
			tc.mutate(&candidate)
			hold, err := MinimumHold(proof.Scope, quote, body, func(Target) (Coverage, error) { return candidate, nil })
			require.ErrorIs(t, err, ErrUnproven)
			require.Zero(t, hold)
		})
	}
	_, err := MinimumHold(proof.Scope, quote, body, nil)
	require.ErrorIs(t, err, ErrUnproven)
	_, err = MinimumHold(proof.Scope, quote, body, func(Target) (Coverage, error) { return proof, errors.New("no qualified provider contract") })
	require.ErrorIs(t, err, ErrUnproven)
	_, err = MinimumHold(proof.Scope, quote, append(body, ' '), func(Target) (Coverage, error) { return proof, nil })
	require.ErrorIs(t, err, ErrUnproven, "transport must use exactly the originally quoted bytes")
	quote.GroupRatio = 0.6 // a previously valid proof cannot cover different frozen prices
	_, err = MinimumHold(proof.Scope, quote, body, func(Target) (Coverage, error) { return proof, nil })
	require.ErrorIs(t, err, ErrUnproven)
}

func TestMinimumHoldRejectsProofFromDifferentOriginalBillingScope(t *testing.T) {
	quote, body, proof := laneBoundFixture(t)
	for _, tc := range []struct {
		name   string
		mutate func(*Scope)
	}{
		{"other-original-request", func(s *Scope) { s.RequestID = "fixture-request-b" }},
		{"other-owner-generation", func(s *Scope) { s.OwnerCommitment[0] ^= 1 }},
		{"other-upstream-account-same-channel", func(s *Scope) { s.RouteAccountCommitment[0] ^= 1 }},
		{"other-plan-same-account", func(s *Scope) { s.BillingPolicyCommitment[0] ^= 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := proof.Scope
			tc.mutate(&scope)
			hold, err := MinimumHold(scope, quote, body, func(Target) (Coverage, error) { return proof, nil })
			require.ErrorIs(t, err, ErrUnproven, "identical body and quote must not permit proof from a different billing scope")
			require.Zero(t, hold)
		})
	}
}

func TestMinimumHoldRefusesMissingScopeBeforeInvokingVerifier(t *testing.T) {
	quote, body, proof := laneBoundFixture(t)
	for _, tc := range []struct {
		name   string
		mutate func(*Scope)
	}{
		{"missing-request", func(s *Scope) { s.RequestID = "" }},
		{"nonopaque-request", func(s *Scope) { s.RequestID = " fixture/request " }},
		{"missing-owner", func(s *Scope) { s.OwnerCommitment = [sha256.Size]byte{} }},
		{"missing-route-account", func(s *Scope) { s.RouteAccountCommitment = [sha256.Size]byte{} }},
		{"missing-policy", func(s *Scope) { s.BillingPolicyCommitment = [sha256.Size]byte{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := proof.Scope
			tc.mutate(&scope)
			called := false
			hold, err := MinimumHold(scope, quote, body, func(Target) (Coverage, error) {
				called = true
				return proof, nil
			})
			require.ErrorIs(t, err, ErrUnproven)
			require.Zero(t, hold)
			require.False(t, called)
		})
	}
}

func TestMinimumHoldUsesStrictQuotaRange(t *testing.T) {
	quote, body, proof := laneBoundFixture(t)
	verifier := func(target Target) (Coverage, error) {
		proof.Target = target
		return proof, nil
	}
	quote.ModelRatio = 0.00001
	hold, err := MinimumHold(proof.Scope, quote, body, verifier)
	require.NoError(t, err)
	require.Equal(t, 1, hold)
	quote.ModelRatio = 1e100
	hold, err = MinimumHold(proof.Scope, quote, body, verifier)
	require.ErrorIs(t, err, ErrUnproven)
	require.Zero(t, hold, "overflow must not be accepted as a saturated hold")
	quote.ModelRatio = math.NaN()
	_, err = MinimumHold(proof.Scope, quote, body, verifier)
	require.ErrorIs(t, err, ErrUnproven)
	quote.ModelRatio = 1
	quote.OutputLimit = common.MaxRequestTokens + 1
	_, err = MinimumHold(proof.Scope, quote, body, verifier)
	require.ErrorIs(t, err, ErrUnproven)
}
