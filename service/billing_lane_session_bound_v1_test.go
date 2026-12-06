package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/internal/paidlanebound"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// Build the synthetic provider's immutable registered record up front. This
// test source never echoes the requested target as proof or calls a provider.
func paidLaneBoundAdmissionFixture(t *testing.T, owner paidLaneOwnerRef, quote paidLaneTextQuote, body []byte) paidLaneBoundAdmission {
	t.Helper()
	return paidLaneBoundAdmissionForModelsFixture(t, owner, quote, body, "test-model", "test-model")
}

func paidLaneBoundAdmissionForModelsFixture(t *testing.T, owner paidLaneOwnerRef, quote paidLaneTextQuote, body []byte, originModel, upstreamModel string) paidLaneBoundAdmission {
	t.Helper()
	provider := paidLaneProviderBillingRef{
		channelID:               quote.ChannelID,
		upstreamModel:           upstreamModel,
		routeAccountCommitment:  sha256.Sum256([]byte("synthetic-route-account-generation")),
		billingPolicyCommitment: sha256.Sum256([]byte("synthetic-billing-policy-version")),
	}
	_, digest, err := paidlanequote.Canonical(paidlanequote.Quote(quote))
	require.NoError(t, err)
	registered := paidlanebound.Target{
		Scope: paidLaneBoundScope(owner, provider), QuoteDigest: digest, OutboundDigest: sha256.Sum256(body),
	}
	return paidLaneBoundAdmission{provider: provider, originModel: originModel, verify: func(target paidlanebound.Target) (paidlanebound.Coverage, error) {
		if target != registered {
			return paidlanebound.Coverage{}, paidlanebound.ErrUnproven
		}
		return paidlanebound.Coverage{
			Target: registered, MaxBilledInputTokens: 10 + 6, // visible + declared hidden framing overhead
			PlainNativeOpenAIText: true, CoversAllBilledInput: true,
			EnforcedBilledOutputCap: true, OnlyFrozenTextRatioFees: true,
		}, nil
	}}
}

func TestSealedServiceBoundRejectsBeforeCallingReserve(t *testing.T) {
	for _, kind := range []string{"missing_verifier", "wrong_owner", "wrong_key_revision", "unproven_route_account", "unproven_policy", "wrong_channel", "wrong_origin", "missing_origin", "wrong_wire_model", "missing_wire_model", "modified_bytes", "unsupported_body", "below_proven_hold", "canceled_after_proof"} {
		t.Run(kind, func(t *testing.T) {
			owner, quote, _ := paidLaneDispatchProofFixture(t)
			body := []byte(paidLaneTestBody)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if kind == "unsupported_body" {
				body = []byte(`{"model":"test-model","messages":[{"role":"user","content":"synthetic"}],"max_tokens":10,"n":2}`)
				quote.OutboundDigest = sha256.Sum256(body)
				digest, err := quote.digest()
				require.NoError(t, err)
				owner.QuoteDigest = digest
			}
			admission := paidLaneBoundAdmissionFixture(t, owner, quote, body)
			switch kind {
			case "missing_verifier":
				admission.verify = nil
			case "wrong_owner":
				owner.Generation++
			case "wrong_key_revision":
				owner.TokenRevision++
			case "unproven_route_account":
				admission.provider.routeAccountCommitment[0] ^= 1
			case "unproven_policy":
				admission.provider.billingPolicyCommitment[0] ^= 1
			case "wrong_channel":
				admission.provider.channelID++
			case "wrong_origin":
				admission.originModel = "other-authorized-model"
			case "missing_origin":
				admission.originModel = ""
			case "wrong_wire_model":
				admission.provider.upstreamModel = "other-provider-model"
			case "missing_wire_model":
				admission.provider.upstreamModel = ""
			case "modified_bytes":
				body = append(body, ' ')
			case "below_proven_hold":
				owner.Reserved = 45 // (16 + 10*3) * 2 * .5 = 46
			case "canceled_after_proof":
				verify := admission.verify
				admission.verify = func(target paidlanebound.Target) (paidlanebound.Coverage, error) {
					proof, err := verify(target)
					cancel()
					return proof, err
				}
			}
			calls := 0
			store := &paidLaneModelStoreStub{reserve: func(context.Context, model.PaidLaneV1OwnerRef, []byte, string) (model.PaidLaneV1Receipt, error) {
				calls++
				return model.PaidLaneV1Receipt{}, nil
			}}
			receipt, attempted, err := admission.reserve(ctx, store, owner, quote, body, "192.0.2.1")
			require.ErrorIs(t, err, errPaidLaneAdapter)
			require.False(t, attempted)
			require.Zero(t, calls, "reserve callback must not see an unqualified hold")
			require.Equal(t, model.PaidLaneV1Receipt{}, receipt)
		})
	}
}

func TestSealedServiceBoundOnlyPassesExactSyntheticHoldToReserve(t *testing.T) {
	owner, quote, _ := paidLaneDispatchProofFixture(t)
	owner.Reserved = 46 // exact conservative quota for the synthetic contract
	body := []byte(paidLaneTestBody)
	admission := paidLaneBoundAdmissionFixture(t, owner, quote, body)
	canonical, _, err := paidlanequote.Canonical(paidlanequote.Quote(quote))
	require.NoError(t, err)
	ctx := t.Context()
	calls := 0
	store := &paidLaneModelStoreStub{reserve: func(gotCtx context.Context, ref model.PaidLaneV1OwnerRef, raw []byte, ip string) (model.PaidLaneV1Receipt, error) {
		calls++
		require.Equal(t, ctx, gotCtx)
		require.Equal(t, paidLaneModelOwnerRef(owner), ref)
		require.Equal(t, canonical, raw)
		require.Equal(t, "192.0.2.1", ip)
		return model.PaidLaneV1Receipt{Owner: ref, Quote: raw, State: "lane_held_v1", Committed: true}, nil
	}}
	receipt, attempted, err := admission.reserve(ctx, store, owner, quote, body, "192.0.2.1")
	require.NoError(t, err)
	require.True(t, attempted)
	require.Equal(t, 1, calls)
	require.True(t, receipt.Committed, "fixture acknowledgment, not a PG transaction")
}

func TestSealedServiceBoundRetainsUncertainReserveWithoutAcknowledgment(t *testing.T) {
	for _, kind := range []string{"lost_ack", "canceled_after_reserve"} {
		t.Run(kind, func(t *testing.T) {
			owner, quote, _ := paidLaneDispatchProofFixture(t)
			body := []byte(paidLaneTestBody)
			admission := paidLaneBoundAdmissionFixture(t, owner, quote, body)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			lostAck := errors.New("synthetic acknowledgment lost")
			calls := 0
			store := &paidLaneModelStoreStub{reserve: func(context.Context, model.PaidLaneV1OwnerRef, []byte, string) (model.PaidLaneV1Receipt, error) {
				calls++
				// Even an apparently acknowledged partial return must not be
				// usable after an error or original lifecycle cancellation.
				r := model.PaidLaneV1Receipt{Owner: paidLaneModelOwnerRef(owner), State: "lane_held_v1", Committed: true}
				if kind == "lost_ack" {
					return r, lostAck
				}
				cancel()
				return r, nil
			}}
			receipt, attempted, err := admission.reserve(ctx, store, owner, quote, body, "192.0.2.1")
			if kind == "lost_ack" {
				require.ErrorIs(t, err, lostAck)
			} else {
				require.ErrorIs(t, err, context.Canceled)
			}
			require.True(t, attempted, "unknown writes require original-owner recovery, not fresh admission")
			require.Equal(t, 1, calls)
			require.Equal(t, model.PaidLaneV1Receipt{}, receipt)
		})
	}
}

func TestSealedServiceMappedProviderKeepsOriginalQuoteContract(t *testing.T) {
	s, _, _, info, _ := paidLaneAdapterFixture(t)
	// The selected provider deployment and the authorized requested model
	// are independent trusted fixture inputs, not extracted from the JSON.
	const origin, selected = "test-model", "provider-deployment"
	body := []byte(`{"model":"provider-deployment","messages":[{"role":"user","content":"synthetic"}],"max_tokens":10}`)
	info.ChannelMeta.UpstreamModelName = selected
	quote, err := freezePaidLaneTextQuote(info, body, s.quote.OutputLimit, s.quote.GroupConfigVersion)
	require.NoError(t, err)

	expected := s.quote
	expected.OutboundDigest = sha256.Sum256(body)
	require.Equal(t, expected, quote)
	require.Equal(t, 1, quote.Version)
	require.Equal(t, origin, quote.Model)
	canonical, digest, err := paidlanequote.Canonical(paidlanequote.Quote(expected))
	require.NoError(t, err)
	owner := s.owner
	owner.QuoteDigest = digest

	// Version-1 pricing and original Key model remain in the persisted quote.
	// The selected wire name is represented by the exact body hash, not by a
	// new version-1 JSON field or an overwrite of the original model.
	calls := 0
	store := &paidLaneModelStoreStub{reserve: func(_ context.Context, ref model.PaidLaneV1OwnerRef, raw []byte, _ string) (model.PaidLaneV1Receipt, error) {
		calls++
		require.Equal(t, paidLaneModelOwnerRef(owner), ref)
		require.Equal(t, canonical, raw)
		back, err := paidlanequote.Decode(raw)
		require.NoError(t, err)
		require.Equal(t, origin, back.Model)
		require.Equal(t, sha256.Sum256(body), back.OutboundDigest)
		return model.PaidLaneV1Receipt{Owner: ref, Quote: raw, State: "lane_held_v1", Committed: true}, nil
	}}
	admission := paidLaneBoundAdmissionForModelsFixture(t, owner, quote, body, origin, selected)
	_, attempted, err := admission.reserve(t.Context(), store, owner, quote, body, "192.0.2.1")
	require.NoError(t, err)
	require.True(t, attempted)
	require.Equal(t, 1, calls) // fixture acknowledgment only

	// Binding the wrong selected model must fail before even asking for a
	// proof, in particular before any reserve callback can change a grant.
	admission.provider.upstreamModel = origin
	admission.verify = func(paidlanebound.Target) (paidlanebound.Coverage, error) {
		t.Fatal("verifier reached with mismatched selected wire model")
		return paidlanebound.Coverage{}, paidlanebound.ErrUnproven
	}
	_, attempted, err = admission.reserve(t.Context(), store, owner, quote, body, "192.0.2.1")
	require.ErrorIs(t, err, errPaidLaneAdapter)
	require.False(t, attempted)
	require.Equal(t, 1, calls)
}

func TestSealedQuoteRejectsVirtualPriceOrUnsupportedProviderModel(t *testing.T) {
	s, _, _, info, _ := paidLaneAdapterFixture(t)
	info.BillingModelName = "virtual-tariff"
	q, err := freezePaidLaneTextQuote(info, []byte(paidLaneTestBody), s.quote.OutputLimit, s.quote.GroupConfigVersion)
	require.ErrorIs(t, err, errPaidLaneAdapter)
	require.Zero(t, q)

	info.BillingModelName = ""
	info.ChannelMeta.UpstreamModelName = "provider-search-preview"
	body := []byte(`{"model":"provider-search-preview","messages":[{"role":"user","content":"synthetic"}],"max_tokens":10}`)
	q, err = freezePaidLaneTextQuote(info, body, s.quote.OutputLimit, s.quote.GroupConfigVersion)
	require.ErrorIs(t, err, errPaidLaneAdapter)
	require.Zero(t, q)
}
