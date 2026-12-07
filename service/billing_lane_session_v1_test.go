package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// Synthetic callbacks only. These tests do not assert PG commits, real
// upstream delivery, qualifying provider bounds, settlement or fund release.
func paidLaneSessionFixture(t *testing.T) (*paidLaneSession, *[4]int) {
	t.Helper()
	owner, quote, dispatch := paidLaneDispatchProofFixture(t)
	admission := paidLaneBoundAdmissionFixture(t, owner, quote, []byte(paidLaneTestBody))
	counts := new([4]int)
	store := &paidLaneModelStoreStub{reserve: func(ctx context.Context, ref model.PaidLaneV1OwnerRef, q []byte, ip string) (model.PaidLaneV1Receipt, error) {
		counts[0]++
		require.NoError(t, ctx.Err())
		require.Equal(t, dispatch.Owner, ref)
		require.Equal(t, dispatch.Quote, q)
		require.Equal(t, "192.0.2.1", ip)
		r := dispatch
		r.State = "lane_held_v1"
		return r, nil
	}}
	mark := func(ctx context.Context, ref model.PaidLaneV1OwnerRef, outbound [sha256.Size]byte, ip string) (model.PaidLaneV1Receipt, bool, error) {
		counts[1]++
		require.NoError(t, ctx.Err())
		require.Equal(t, dispatch.Owner, ref)
		require.Equal(t, quote.OutboundDigest, outbound)
		require.Equal(t, "192.0.2.1", ip)
		return dispatch, true, nil
	}
	transport := func(ctx context.Context, request paidLaneTransportRequest) (int, []byte, error) {
		counts[2]++
		require.NoError(t, ctx.Err())
		require.Equal(t, owner, request.Owner)
		require.Equal(t, quote, request.Quote)
		require.Equal(t, admission.provider, request.Provider)
		require.Equal(t, []byte(paidLaneTestBody), request.Body)
		// Mutating the callback's private copy after consuming it must not
		// change the session's frozen proof input.
		request.Body[0] ^= 1
		return http.StatusOK, []byte(paidLaneTerminalWire), nil
	}
	observe := func(ctx context.Context, ref model.PaidLaneV1OwnerRef, evidence paidLaneTerminalUsageEvidence) (paidLaneObservedReceipt, error) {
		counts[3]++
		require.NoError(t, ctx.Err())
		require.Equal(t, dispatch.Owner, ref)
		require.Equal(t, owner, evidence.Owner)
		require.Equal(t, quote.OutboundDigest, evidence.OutboundDigest)
		require.Equal(t, sha256.Sum256([]byte(paidLaneTerminalWire)), evidence.ResponseDigest)
		require.Equal(t, 10, evidence.PromptTokens)
		require.Equal(t, 4, evidence.CompletionTokens)
		require.Equal(t, 14, evidence.TotalTokens)
		r := dispatch
		r.State, r.Actual = "lane_observed_v1", 22
		return paidLaneObservedReceipt{Receipt: r, Evidence: evidence}, nil
	}
	// Explicit synthetic fence. The model fixture separately exercises actual
	// PG locks around loopback HTTP; this helper only composes service phases.
	fence := func(ctx context.Context, body []byte, send func(context.Context, []byte) error) error {
		return send(ctx, body)
	}
	s, err := newPaidLaneSession(store, mark, fence, paidLaneTrustedTransport{provider: admission.provider, send: transport}, observe, owner, quote, []byte(paidLaneTestBody), "192.0.2.1", admission)
	require.NoError(t, err)
	return s, counts
}

func TestSealedSessionOriginalAttemptObservedOnlyOnce(t *testing.T) {
	s, counts := paidLaneSessionFixture(t)
	copy := *s
	got, err := s.run(t.Context())
	require.NoError(t, err)
	require.Equal(t, "observed_pending_settlement", got.Stage)
	require.True(t, got.SettlementPending)
	require.True(t, got.RequiresReconciliation)
	require.Equal(t, "lane_observed_v1", got.Acknowledged.State)
	require.Equal(t, 22, got.Acknowledged.Actual)
	require.Empty(t, got.Acknowledged.AccountingEventID)
	require.False(t, got.Acknowledged.FreshDispatchCommitted)
	_, err = copy.run(t.Context())
	require.Error(t, err)
	_, err = s.run(t.Context())
	require.Error(t, err)
	require.Equal(t, [4]int{1, 1, 1, 1}, *counts)
}

func TestSealedSessionFullGrantRequiresRotationWithoutDispatch(t *testing.T) {
	s, counts := paidLaneSessionFixture(t)
	s.state.store.(*paidLaneModelStoreStub).reserve = func(context.Context, model.PaidLaneV1OwnerRef, []byte, string) (model.PaidLaneV1Receipt, error) {
		counts[0]++
		return model.PaidLaneV1Receipt{}, errors.Join(model.ErrBillingLaneV1GrantFull, errors.New("synthetic database detail"))
	}
	result, err := s.run(t.Context())
	require.ErrorIs(t, err, errPaidLaneAdapter)
	require.ErrorIs(t, err, model.ErrBillingLaneV1GrantFull)
	require.NotContains(t, err.Error(), "synthetic database detail")
	require.Equal(t, "grant_capacity_exhausted", result.Stage)
	require.True(t, result.RequiresReconciliation)
	require.False(t, result.AccountingCommitted)
	require.Equal(t, paidLaneOwnerAck{}, result.Acknowledged)
	require.Equal(t, [4]int{1, 0, 0, 0}, *counts, "no dispatch, transport, observation or fallback after capacity refusal")
	_, err = s.run(t.Context())
	require.Error(t, err)
	require.Equal(t, [4]int{1, 0, 0, 0}, *counts)
}

func TestSealedSessionReserveCannotConferDispatchOrRecoveryReplay(t *testing.T) {
	for _, kind := range []string{"replayed_held", "dispatched", "observed", "unknown", "uncommitted", "different_owner", "commit_ambiguity", "cancel_after_commit"} {
		t.Run(kind, func(t *testing.T) {
			s, counts := paidLaneSessionFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stub := s.state.store.(*paidLaneModelStoreStub)
			reserve := stub.reserve
			stub.reserve = func(ctx context.Context, ref model.PaidLaneV1OwnerRef, q []byte, ip string) (model.PaidLaneV1Receipt, error) {
				r, err := reserve(ctx, ref, q, ip)
				switch kind {
				case "replayed_held":
					r.Replayed = true
				case "dispatched":
					r.State = "lane_dispatched_v1"
				case "observed":
					r.State, r.Actual = "lane_observed_v1", 22
				case "unknown":
					r.State = "lane_unknown_v1"
				case "uncommitted":
					r.Committed = false
				case "different_owner":
					r.Owner.Generation++
				case "commit_ambiguity":
					err = context.DeadlineExceeded
				case "cancel_after_commit":
					cancel()
				}
				return r, err
			}
			got, err := s.run(ctx)
			require.Error(t, err)
			require.True(t, got.RequiresReconciliation)
			_, err = s.run(t.Context())
			require.Error(t, err)
			require.Equal(t, [4]int{1, 0, 0, 0}, *counts)
		})
	}
}

func TestSealedSessionDispatchAndNativeFailureRetainsOriginalHold(t *testing.T) {
	for _, kind := range []string{"mark_ambiguity", "mark_replay", "cancel_after_mark", "cancel_during_transport", "transport_error", "partial_read", "non_200", "malformed_native"} {
		t.Run(kind, func(t *testing.T) {
			s, counts := paidLaneSessionFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			mark := s.state.gate.state.mark
			s.state.gate.state.mark = func(ctx context.Context, ref model.PaidLaneV1OwnerRef, digest [sha256.Size]byte, ip string) (model.PaidLaneV1Receipt, bool, error) {
				r, fresh, err := mark(ctx, ref, digest, ip)
				switch kind {
				case "mark_ambiguity":
					err = context.DeadlineExceeded
				case "mark_replay":
					fresh = false
				case "cancel_after_mark":
					cancel()
				}
				return r, fresh, err
			}
			transport := s.state.transport.send
			s.state.transport.send = func(gotCtx context.Context, request paidLaneTransportRequest) (int, []byte, error) {
				require.Equal(t, ctx, gotCtx, "transport retains the original lifecycle")
				status, raw, err := transport(gotCtx, request)
				switch kind {
				case "cancel_during_transport":
					cancel()
				case "transport_error":
					err = errors.New("synthetic private upstream URL must not escape")
				case "partial_read":
					err = io.ErrUnexpectedEOF
				case "non_200":
					status = http.StatusBadGateway
				case "malformed_native":
					raw = []byte(`{"usage":{}}`)
				}
				return status, raw, err
			}
			got, err := s.run(ctx)
			require.ErrorIs(t, err, errPaidLaneAdapter)
			require.True(t, got.RequiresReconciliation)
			require.Zero(t, counts[3], "no observation or guessed usage on failed native capture")
			before := *counts
			_, err = s.run(t.Context())
			require.Error(t, err)
			require.Equal(t, before, *counts, "no retry with a replacement context")
		})
	}
}

func TestSealedSessionRequiresExactCommittedObservation(t *testing.T) {
	for _, kind := range []string{"uncommitted", "wrong_owner", "wrong_quote", "wrong_evidence", "settled", "zero_observed", "held", "review", "commit_ambiguity", "cancel_after_commit"} {
		t.Run(kind, func(t *testing.T) {
			s, counts := paidLaneSessionFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			observe := s.state.observe
			s.state.observe = func(ctx context.Context, ref model.PaidLaneV1OwnerRef, evidence paidLaneTerminalUsageEvidence) (paidLaneObservedReceipt, error) {
				r, err := observe(ctx, ref, evidence)
				switch kind {
				case "uncommitted":
					r.Receipt.Committed = false
				case "wrong_owner":
					r.Receipt.Owner.TokenRevision++
				case "wrong_quote":
					r.Receipt.Quote = nil
				case "wrong_evidence":
					r.Evidence.ResponseDigest[0] ^= 1
				case "settled":
					r.Receipt.State, r.Receipt.AccountingEventID = "lane_settled_v1", ref.RequestID
				case "zero_observed":
					r.Receipt.Actual = 0
				case "held":
					r.Receipt.State, r.Receipt.Actual = "lane_held_v1", 0
				case "review":
					r.Receipt.State = "lane_review_v1"
				case "commit_ambiguity":
					err = context.DeadlineExceeded
				case "cancel_after_commit":
					cancel()
				}
				return r, err
			}
			got, err := s.run(ctx)
			require.Error(t, err)
			require.True(t, got.RequiresReconciliation)
			if kind == "review" {
				require.Equal(t, "lane_review_v1", got.Acknowledged.State)
			}
			_, err = s.run(t.Context())
			require.Error(t, err)
			require.Equal(t, [4]int{1, 1, 1, 1}, *counts)
		})
	}
}

func TestSealedSessionCopiesShareConcurrentOneShot(t *testing.T) {
	s, counts := paidLaneSessionFixture(t)
	copy := *s
	var group sync.WaitGroup
	outcomes := make(chan error, 12)
	for i := range 12 {
		candidate := s
		if i%2 == 0 {
			candidate = &copy
		}
		group.Go(func() { _, err := candidate.run(t.Context()); outcomes <- err })
	}
	group.Wait()
	close(outcomes)
	successes := 0
	for err := range outcomes {
		if err == nil {
			successes++
		}
	}
	require.Equal(t, 1, successes)
	require.Equal(t, [4]int{1, 1, 1, 1}, *counts)
}

func TestSealedModelSessionUnusableStoreNeverReachesTransport(t *testing.T) {
	owner, quote, _ := paidLaneDispatchProofFixture(t)
	admission := paidLaneBoundAdmissionFixture(t, owner, quote, []byte(paidLaneTestBody))
	transportCalls := 0
	transport := func(context.Context, paidLaneTransportRequest) (int, []byte, error) {
		transportCalls++
		return http.StatusOK, []byte(paidLaneTerminalWire), nil
	}
	registered := paidLaneTrustedTransport{provider: admission.provider, send: transport}
	s, err := newPaidLaneModelSession(nil, registered, owner, quote, []byte(paidLaneTestBody), "192.0.2.1", admission)
	require.Error(t, err)
	require.Nil(t, s)
	s, err = newPaidLaneModelSession(&model.PaidLaneV1Store{}, registered, owner, quote, []byte(paidLaneTestBody), "192.0.2.1", admission)
	require.NoError(t, err)
	result, err := s.run(t.Context())
	require.Error(t, err)
	require.Equal(t, "reserve_pending", result.Stage)
	require.Empty(t, result.Acknowledged.State)
	require.True(t, result.RequiresReconciliation)
	require.Zero(t, transportCalls)
}

// Proof failures are checked through the actual service entry, before the
// first callback that can reserve. These are still synthetic source fixtures.
func TestSealedSessionBoundFailureHasNoFundsOrTransportAttempt(t *testing.T) {
	for _, kind := range []string{"missing", "wrong_account", "wrong_policy", "wrong_owner", "wrong_bytes", "uncovered_cap"} {
		t.Run(kind, func(t *testing.T) {
			s, calls := paidLaneSessionFixture(t)
			switch kind {
			case "missing":
				s.state.admission = paidLaneBoundAdmission{}
			case "wrong_account":
				s.state.admission.provider.routeAccountCommitment[0] ^= 1
			case "wrong_policy":
				s.state.admission.provider.billingPolicyCommitment[0] ^= 1
			case "wrong_owner":
				s.state.owner.Generation++
			case "wrong_bytes":
				s.state.gate.state.body = append(s.state.gate.state.body, ' ')
			case "uncovered_cap":
				s.state.owner.Reserved = 45
			}
			got, err := s.run(t.Context())
			require.ErrorIs(t, err, errPaidLaneAdapter)
			require.Equal(t, "bound_rejected", got.Stage)
			require.False(t, got.RequiresReconciliation)
			require.False(t, got.AccountingCommitted)
			require.Equal(t, [4]int{}, *calls)
			_, err = s.run(t.Context())
			require.Error(t, err)
			require.Equal(t, [4]int{}, *calls)
		})
	}
}
