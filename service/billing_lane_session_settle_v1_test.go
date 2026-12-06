package service

import (
	"context"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// Pure source-contract fixture. The callback returns asserted receipts only;
// monetary effects, surplus release and event uniqueness require later real PG
// verification. No test here represents a successful ledger/database run.
func paidLaneSettlingFixture(t *testing.T) (*paidLaneSession, *[4]int, *int) {
	t.Helper()
	s, calls := paidLaneSessionFixture(t)
	_, _, receipt := paidLaneDispatchProofFixture(t)
	receipt.State, receipt.Actual = "lane_settled_v1", 22
	receipt.AccountingEventID = s.state.owner.RequestID
	settlements := new(int)
	s.state.settle = func(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
		*settlements++
		require.NoError(t, ctx.Err())
		require.Equal(t, receipt.Owner, ref)
		require.Equal(t, 1, calls[3], "settlement only follows acknowledged exact observation")
		return receipt, nil
	}
	stub := s.state.store.(*paidLaneModelStoreStub)
	stub.lookup = func(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
		require.NoError(t, ctx.Err())
		require.Equal(t, receipt.Owner, ref)
		r := receipt
		r.AccountingEventID = "" // actual Lookup has no financial event proof
		r.Replayed = true
		return r, nil
	}
	return s, calls, settlements
}

func TestSealedSessionConfirmedSettlementIsNotAnalyticsDelivery(t *testing.T) {
	s, calls, settlements := paidLaneSettlingFixture(t)
	got, err := s.run(t.Context())
	require.NoError(t, err)
	require.Equal(t, "settled", got.Stage)
	require.True(t, got.AccountingCommitted)
	require.True(t, got.AnalyticsUnconfirmed)
	require.False(t, got.SettlementPending)
	require.False(t, got.RequiresReconciliation)
	require.Equal(t, s.state.owner.RequestID, got.Acknowledged.AccountingEventID)
	require.Equal(t, 22, got.Acknowledged.Actual)
	require.Equal(t, 80, got.Acknowledged.Owner.Reserved, "surplus never changes original cap")
	require.False(t, got.Acknowledged.FreshDispatchCommitted)
	_, err = s.run(t.Context())
	require.Error(t, err, "the completed session never sends again")
	replayed, err := got.settlement.attempt(t.Context())
	require.NoError(t, err)
	require.Equal(t, got.Acknowledged, replayed.Acknowledged)
	require.Equal(t, 1, *settlements)
	require.Equal(t, [4]int{1, 1, 1, 1}, *calls)
}

func TestSealedSettlementUnknownRequiresReadbackWithoutTransport(t *testing.T) {
	s, calls, settlements := paidLaneSettlingFixture(t)
	settle := s.state.settle
	s.state.settle = func(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
		r, err := settle(ctx, ref)
		if *settlements == 1 {
			return r, context.DeadlineExceeded
		}
		r.Replayed = true
		return r, err
	}
	pending, err := s.run(t.Context())
	require.Error(t, err)
	require.Equal(t, "observed_pending_settlement", pending.Stage)
	require.True(t, pending.RequiresReconciliation)
	require.True(t, pending.SettlementPending)
	require.False(t, pending.AccountingCommitted)
	_, err = pending.settlement.attempt(t.Context())
	require.Error(t, err, "do not automatically retry after ambiguous COMMIT")
	require.Equal(t, 1, *settlements)
	read, err := pending.settlement.readback(t.Context())
	require.NoError(t, err)
	require.False(t, read.AccountingCommitted, "a read-only settled lookup cannot prove the financial event")
	require.True(t, read.SettlementPending)
	confirmed, err := pending.settlement.attempt(t.Context())
	require.NoError(t, err)
	require.True(t, confirmed.AccountingCommitted)
	require.Equal(t, 2, *settlements, "one original-ID explicit exact replay, not a new charge")
	require.Equal(t, [4]int{1, 1, 1, 1}, *calls)
}

func TestSealedSettlementRejectsEveryUnprovenTerminalReceipt(t *testing.T) {
	for _, kind := range []string{"prepared", "wrong_owner", "changed_cap", "wrong_quote", "changed_actual", "wrong_event", "empty_event", "only_observed", "review", "zero_actual", "canceled_after_commit"} {
		t.Run(kind, func(t *testing.T) {
			s, calls, settlements := paidLaneSettlingFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			settle := s.state.settle
			s.state.settle = func(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
				r, err := settle(ctx, ref)
				switch kind {
				case "prepared":
					r.Committed = false
				case "wrong_owner":
					r.Owner.TokenID++
				case "changed_cap":
					r.Owner.Reserved++
				case "wrong_quote":
					r.Quote = nil
				case "changed_actual":
					r.Actual++
				case "wrong_event":
					r.AccountingEventID = "another-request"
				case "empty_event":
					r.AccountingEventID = ""
				case "only_observed":
					r.State, r.AccountingEventID = "lane_observed_v1", ""
				case "review":
					r.State = "lane_review_v1"
				case "zero_actual":
					r.Actual = 0
				case "canceled_after_commit":
					cancel()
				}
				return r, err
			}
			got, err := s.run(ctx)
			require.Error(t, err)
			require.Equal(t, "observed_pending_settlement", got.Stage)
			require.False(t, got.AccountingCommitted)
			require.True(t, got.RequiresReconciliation)
			_, err = got.settlement.attempt(t.Context())
			require.Error(t, err)
			require.Equal(t, 1, *settlements)
			require.Equal(t, [4]int{1, 1, 1, 1}, *calls)
		})
	}
}

func TestSealedSettlementRecoveryCannotSwitchOwnerOrGuessFunds(t *testing.T) {
	for _, kind := range []string{"read_error", "uncommitted", "wrong_owner", "wrong_actual", "wrong_quote", "held", "unknown", "review", "wrong_event"} {
		t.Run(kind, func(t *testing.T) {
			s, calls, settlements := paidLaneSettlingFixture(t)
			settle := s.state.settle
			s.state.settle = func(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
				r, _ := settle(ctx, ref)
				return r, context.DeadlineExceeded
			}
			pending, err := s.run(t.Context())
			require.Error(t, err)
			stub := s.state.store.(*paidLaneModelStoreStub)
			lookup := stub.lookup
			stub.lookup = func(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
				r, err := lookup(ctx, ref)
				switch kind {
				case "read_error":
					err = context.DeadlineExceeded
				case "uncommitted":
					r.Committed = false
				case "wrong_owner":
					r.Owner.UserID++
				case "wrong_actual":
					r.Actual++
				case "wrong_quote":
					r.Quote = nil
				case "held":
					r.State = "lane_held_v1"
				case "unknown":
					r.State = "lane_unknown_v1"
				case "review":
					r.State = "lane_review_v1"
				case "wrong_event":
					r.AccountingEventID = "different-request"
				}
				return r, err
			}
			_, err = pending.settlement.readback(t.Context())
			require.Error(t, err)
			_, err = pending.settlement.attempt(t.Context())
			require.Error(t, err)
			require.Equal(t, 1, *settlements)
			require.Equal(t, [4]int{1, 1, 1, 1}, *calls)
		})
	}
}

func TestSealedSettlementNotInvokedForUnobservedOrReviewEvidence(t *testing.T) {
	for _, kind := range []string{"transport_unknown", "observe_unknown", "review"} {
		t.Run(kind, func(t *testing.T) {
			s, _, settlements := paidLaneSettlingFixture(t)
			if kind == "transport_unknown" {
				s.state.transport.send = func(context.Context, paidLaneTransportRequest) (int, []byte, error) {
					return 0, nil, context.DeadlineExceeded
				}
			} else {
				observe := s.state.observe
				s.state.observe = func(ctx context.Context, ref model.PaidLaneV1OwnerRef, proof paidLaneTerminalUsageEvidence) (paidLaneObservedReceipt, error) {
					r, err := observe(ctx, ref, proof)
					if kind == "review" {
						r.Receipt.State = "lane_review_v1"
					} else {
						err = context.DeadlineExceeded
					}
					return r, err
				}
			}
			got, err := s.run(t.Context())
			require.Error(t, err)
			require.Nil(t, got.settlement)
			require.Zero(t, *settlements)
		})
	}
}

func TestSealedSettlementConcurrentExplicitAttemptsShareOneCommit(t *testing.T) {
	s, calls, settlements := paidLaneSettlingFixture(t)
	settle := s.state.settle
	s.state.settle = nil // stop source fixture at the observed COMMIT
	observed, err := s.run(t.Context())
	require.NoError(t, err)
	r, err := newPaidLaneSettlementContinuation(s.state.store, settle, s.state.owner, observed.Acknowledged)
	require.NoError(t, err)
	var group sync.WaitGroup
	results := make(chan paidLaneSessionResult, 12)
	for range 12 {
		group.Go(func() {
			got, err := r.attempt(t.Context())
			require.NoError(t, err)
			results <- got
		})
	}
	group.Wait()
	close(results)
	for got := range results {
		require.True(t, got.AccountingCommitted)
	}
	require.Equal(t, 1, *settlements)
	require.Equal(t, [4]int{1, 1, 1, 1}, *calls)
	owner := s.state.owner
	owner.RequestID = ""
	ack := observed.Acknowledged
	ack.Owner = owner
	_, err = newPaidLaneSettlementContinuation(s.state.store, settle, owner, ack)
	require.Error(t, err)
}
