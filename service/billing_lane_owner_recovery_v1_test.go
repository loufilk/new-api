package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// These are source-level port-contract regressions, not real PostgreSQL,
// upstream-dispatch, crash or ledger reconciliation evidence.
func TestPaidLaneResumeCannotRedispatchOrRefund(t *testing.T) {
	for _, state := range []string{"lane_held_v1", "lane_dispatched_v1", "lane_unknown_v1", "lane_review_v1", "lane_refunded_v1"} {
		t.Run(state, func(t *testing.T) {
			s, port, _, _, _ := paidLaneAdapterFixture(t)
			port.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
				require.Equal(t, "resume", e.Action)
				require.Zero(t, e.Actual)
				return paidLaneOwnerAck{Owner: e.Owner, State: state}, nil
			}
			recovered, err := resumePaidLaneOwnerAdapter(t.Context(), port, s.owner, s.quote)
			require.NoError(t, err)
			owned, err := recovered.settleRecorded(t.Context())
			require.True(t, owned)
			require.Error(t, err)
			allowed, err := recovered.adapter.dispatch(t.Context(), []byte(paidLaneTestBody))
			require.False(t, allowed)
			require.Error(t, err)
			require.Error(t, recovered.adapter.releaseNeverDispatched(t.Context()))
			require.Len(t, port.calls, 1, "resume reads only; unknown/held are not release evidence")
		})
	}
}

func TestPaidLaneResumePreservesEveryOriginalBinding(t *testing.T) {
	changes := map[string]func(*paidLaneOwnerAck){
		"request":         func(a *paidLaneOwnerAck) { a.Owner.RequestID = "another" },
		"lane":            func(a *paidLaneOwnerAck) { a.Owner.LaneID = "another" },
		"epoch":           func(a *paidLaneOwnerAck) { a.Owner.Epoch++ },
		"generation":      func(a *paidLaneOwnerAck) { a.Owner.Generation++ },
		"user":            func(a *paidLaneOwnerAck) { a.Owner.UserID++ },
		"key":             func(a *paidLaneOwnerAck) { a.Owner.TokenID++ },
		"key_fingerprint": func(a *paidLaneOwnerAck) { a.Owner.TokenFingerprint = "changed" },
		"key_revision":    func(a *paidLaneOwnerAck) { a.Owner.TokenRevision++ },
		"user_auth":       func(a *paidLaneOwnerAck) { a.Owner.UserAuthVersion++ },
		"user_revision":   func(a *paidLaneOwnerAck) { a.Owner.UserRevision++ },
		"quote":           func(a *paidLaneOwnerAck) { a.Owner.QuoteDigest[0] ^= 1 },
		"reserved":        func(a *paidLaneOwnerAck) { a.Owner.Reserved++ },
		"fresh_dispatch":  func(a *paidLaneOwnerAck) { a.State = "lane_dispatched_v1"; a.FreshDispatchCommitted = true },
		"missing_event":   func(a *paidLaneOwnerAck) { a.AccountingEventID = "" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			s, port, _, _, _ := paidLaneAdapterFixture(t)
			port.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
				a := paidLaneOwnerAck{Owner: e.Owner, State: "lane_settled_v1", Actual: 22, AccountingEventID: e.Owner.RequestID}
				change(&a)
				return a, nil
			}
			recovered, err := resumePaidLaneOwnerAdapter(t.Context(), port, s.owner, s.quote)
			require.Error(t, err)
			require.Nil(t, recovered)
			require.Len(t, port.calls, 1)
		})
	}
}

func TestPaidLaneResumeRecordedSettlementRetryOnly(t *testing.T) {
	s, port, _, _, _ := paidLaneAdapterFixture(t)
	settles := 0
	port.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
		require.Equal(t, s.owner, e.Owner)
		if e.Action == "resume" {
			return paidLaneOwnerAck{Owner: e.Owner, State: "lane_observed_v1", Actual: 22}, nil
		}
		require.Equal(t, "settle", e.Action)
		require.Zero(t, e.Actual, "recover immutable SQL observation, not a new calculated price")
		settles++
		if settles == 1 {
			return paidLaneOwnerAck{}, context.DeadlineExceeded
		}
		return paidLaneOwnerAck{Owner: e.Owner, State: "lane_settled_v1", Actual: 22, AccountingEventID: e.Owner.RequestID}, nil
	}
	recovered, err := resumePaidLaneOwnerAdapter(t.Context(), port, s.owner, s.quote)
	require.NoError(t, err)
	s.quote.ModelRatio = 999 // later caller-side price edits cannot alter recovery
	owned, err := recovered.settleRecorded(t.Context())
	require.True(t, owned)
	require.Error(t, err)
	owned, err = recovered.settleRecorded(t.Context())
	require.True(t, owned)
	require.NoError(t, err)
	owned, err = recovered.settleRecorded(t.Context())
	require.True(t, owned)
	require.NoError(t, err)
	require.Len(t, port.calls, 3, "acknowledged settlement replay causes no further write")
}

func TestPaidLaneResumeReadFailureDoesNotFallback(t *testing.T) {
	s, port, _, _, _ := paidLaneAdapterFixture(t)
	port.ack = func(e paidLaneOwnerEvent) (paidLaneOwnerAck, error) {
		require.Equal(t, "resume", e.Action)
		return paidLaneOwnerAck{}, context.DeadlineExceeded
	}
	recovered, err := resumePaidLaneOwnerAdapter(t.Context(), port, s.owner, s.quote)
	require.Nil(t, recovered)
	require.Error(t, err)
	require.Len(t, port.calls, 1)
}
