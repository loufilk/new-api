package service

import (
	"context"
	"crypto/sha256"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// These cases reach the actual service's receipt and one-shot ticket checks.
// A healthy synthetic sender is registered but must not be invoked. Store
// receipts are fixtures, not evidence of a real PostgreSQL commit or send.
func TestSealedPaidLaneHandoffRejectsDifferentWireOrDurableQuote(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stage string
		calls [4]int
	}{
		{"reserve_canonical_quote_changed", "reserve_pending", [4]int{1, 0, 0, 0}},
		{"dispatch_canonical_quote_changed", "dispatch_pending", [4]int{1, 1, 0, 0}},
		{"dispatch_bytes_changed_without_json_change", "dispatch_recorded", [4]int{1, 1, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, calls := paidLaneSessionFixture(t)
			changed := paidlanequote.Quote(s.state.quote)
			changed.GroupConfigVersion++ // well-formed, but not the price authority that reserved the hold
			otherCanonical, otherDigest, err := paidlanequote.Canonical(changed)
			require.NoError(t, err)
			require.NotEqual(t, s.state.owner.QuoteDigest, otherDigest)

			store := s.state.store.(*paidLaneModelStoreStub)
			reserve := store.reserve
			store.reserve = func(ctx context.Context, ref model.PaidLaneV1OwnerRef, quote []byte, ip string) (model.PaidLaneV1Receipt, error) {
				r, err := reserve(ctx, ref, quote, ip)
				if tc.name == "reserve_canonical_quote_changed" {
					r.Quote = otherCanonical
				}
				return r, err
			}
			mark := s.state.gate.state.mark
			s.state.gate.state.mark = func(ctx context.Context, ref model.PaidLaneV1OwnerRef, hash [sha256.Size]byte, ip string) (model.PaidLaneV1Receipt, bool, error) {
				r, fresh, err := mark(ctx, ref, hash, ip)
				switch tc.name {
				case "dispatch_canonical_quote_changed":
					r.Quote = otherCanonical
				case "dispatch_bytes_changed_without_json_change":
					// Fault injection models a would-be rebuild between the
					// committed marker and enqueue. Valid JSON is not enough.
					s.state.gate.state.body = append(s.state.gate.state.body, ' ')
				}
				return r, fresh, err
			}

			got, err := s.run(t.Context())
			require.ErrorIs(t, err, errPaidLaneAdapter)
			require.Equal(t, tc.stage, got.Stage)
			require.True(t, got.RequiresReconciliation, "the original hold may exist")
			require.False(t, got.AccountingCommitted)
			require.Equal(t, tc.calls, *calls, "no sender or terminal observation")
			copy := *s
			_, err = copy.run(t.Context())
			require.ErrorIs(t, err, errPaidLaneAdapter)
			require.Equal(t, tc.calls, *calls, "retry through a wrapper cannot authorize a paid attempt")
		})
	}
}

func TestSealedPaidLaneHandoffCannotSwitchRegisteredSenderAfterAdmission(t *testing.T) {
	for _, phase := range []string{"reserve", "dispatch_mark", "dispatch_mark_ack_unknown"} {
		t.Run(phase, func(t *testing.T) {
			s, calls := paidLaneSessionFixture(t)
			foreign := s.state.transport
			foreign.provider.routeAccountCommitment[0] ^= 1
			foreign.provider.billingPolicyCommitment[0] ^= 1
			foreignCalls := 0
			foreign.send = func(context.Context, paidLaneTransportRequest) (int, []byte, error) {
				foreignCalls++
				return http.StatusOK, []byte(paidLaneTerminalWire), nil
			}
			switchRegistration := func() {
				// Synchronous adversarial fixture, not a concurrent mutation API.
				// A late resolver must not use B just because the two mutable
				// fields currently agree with each other.
				s.state.transport = foreign
				s.state.admission.provider = foreign.provider
			}
			if phase == "reserve" {
				store := s.state.store.(*paidLaneModelStoreStub)
				reserve := store.reserve
				store.reserve = func(ctx context.Context, ref model.PaidLaneV1OwnerRef, quote []byte, ip string) (model.PaidLaneV1Receipt, error) {
					r, err := reserve(ctx, ref, quote, ip)
					switchRegistration()
					return r, err
				}
			} else {
				mark := s.state.gate.state.mark
				s.state.gate.state.mark = func(ctx context.Context, ref model.PaidLaneV1OwnerRef, hash [sha256.Size]byte, ip string) (model.PaidLaneV1Receipt, bool, error) {
					r, fresh, err := mark(ctx, ref, hash, ip)
					switchRegistration()
					if phase == "dispatch_mark_ack_unknown" {
						// A full-looking receipt with an error proves neither
						// a committed send permit for A nor eligibility for B.
						err = context.DeadlineExceeded
					}
					return r, fresh, err
				}
			}

			got, err := s.run(t.Context())
			if phase == "dispatch_mark_ack_unknown" {
				require.ErrorIs(t, err, errPaidLaneAdapter)
				require.True(t, got.RequiresReconciliation)
				require.Equal(t, [4]int{1, 1, 0, 0}, *calls, "A also cannot send on an unknown acknowledgment")
			} else {
				require.NoError(t, err)
				require.True(t, got.SettlementPending)
				require.Equal(t, [4]int{1, 1, 1, 1}, *calls, "all callbacks use the first account and quote")
			}
			require.Zero(t, foreignCalls)
			_, err = s.run(t.Context())
			require.ErrorIs(t, err, errPaidLaneAdapter)
			require.Zero(t, foreignCalls)
		})
	}
}

// Here only the fake wire adapter can see the actually selected account,
// headers, and body. The common service passes a pinned proof identity but
// cannot by itself certify arbitrary transport callbacks or intercept their
// wire. The counted synthetic sink is inside that final adapter boundary.
func TestSealedPaidLaneHandoffSyntheticWirePolicy(t *testing.T) {
	for _, name := range []string{"original", "different_account", "different_protocol_header", "duplicate_policy_header", "rebuilt_body"} {
		t.Run(name, func(t *testing.T) {
			s, calls := paidLaneSessionFixture(t)
			pinnedProvider := s.state.admission.provider
			pinnedQuote := s.state.quote
			pinnedHeaders := http.Header{
				"Content-Type":             {"application/json"},
				"X-Synthetic-Billing-Plan": {"plain-text-fixture-v1"},
			}
			boundaryCalls := 0
			paidSink := s.state.transport.send
			s.state.transport.send = func(ctx context.Context, r paidLaneTransportRequest) (int, []byte, error) {
				boundaryCalls++
				// This fixture resolves only the known account/generation and
				// policy, against its own frozen values, not received claims.
				wireHeaders := pinnedHeaders.Clone()
				switch name {
				case "different_account":
					r.Provider.routeAccountCommitment[0] ^= 1
				case "different_protocol_header":
					wireHeaders.Set("Content-Type", "application/octet-stream")
				case "duplicate_policy_header":
					wireHeaders.Add("X-Synthetic-Billing-Plan", "other-plan")
				case "rebuilt_body":
					r.Body = append(r.Body, ' ')
				}
				if ctx.Err() != nil || r.Provider != pinnedProvider || r.Quote != pinnedQuote ||
					sha256.Sum256(r.Body) != pinnedQuote.OutboundDigest ||
					!maps.EqualFunc(pinnedHeaders, wireHeaders, func(a, b []string) bool { return slices.Equal(a, b) }) {
					return 0, nil, errPaidLaneAdapter
				}
				return paidSink(ctx, r)
			}

			got, err := s.run(t.Context())
			require.Equal(t, 1, boundaryCalls)
			require.True(t, got.RequiresReconciliation)
			if name == "original" {
				require.NoError(t, err)
				require.Equal(t, [4]int{1, 1, 1, 1}, *calls)
				return
			}
			require.ErrorIs(t, err, errPaidLaneAdapter)
			require.Equal(t, "lane_dispatched_v1", got.Acknowledged.State)
			require.False(t, got.AccountingCommitted)
			require.Equal(t, [4]int{1, 1, 0, 0}, *calls, "the fake adapter did not reach its paid sink")
			_, err = s.run(t.Context())
			require.ErrorIs(t, err, errPaidLaneAdapter)
			require.Equal(t, 1, boundaryCalls, "the failed boundary cannot retry a different account")
		})
	}
}
