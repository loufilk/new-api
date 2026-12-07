package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// Receipt stubs prove only service checks, not PostgreSQL commits, crash
// recovery, event uniqueness, or wallet effects. Those remain separate gates.
type recordedSettlementStub struct {
	lookup func(context.Context, model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error)
	settle func(context.Context, model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error)
	reads  atomic.Int32
	writes atomic.Int32
}

func (s *recordedSettlementStub) Lookup(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
	s.reads.Add(1)
	return s.lookup(ctx, ref)
}
func (s *recordedSettlementStub) Settle(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
	s.writes.Add(1)
	return s.settle(ctx, ref)
}
func recordedSettlementFixture(t *testing.T, state string) (paidLaneOwnerRef, paidLaneTextQuote, *recordedSettlementStub) {
	t.Helper()
	owner, quote, r := paidLaneDispatchProofFixture(t)
	r.State, r.Actual = state, 22
	stub := &recordedSettlementStub{}
	stub.lookup = func(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
		if ref != r.Owner || ctx.Err() != nil {
			t.Errorf("unexpected original-owner fixture call")
			return model.PaidLaneV1Receipt{}, errPaidLaneAdapter
		}
		result := r
		result.Quote = append([]byte(nil), r.Quote...)
		return result, nil
	}
	stub.settle = func(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
		if ref != r.Owner || ctx.Err() != nil {
			t.Errorf("unexpected original-owner fixture call")
			return model.PaidLaneV1Receipt{}, errPaidLaneAdapter
		}
		result := r
		result.State, result.AccountingEventID = "lane_settled_v1", owner.RequestID
		result.Replayed = state == "lane_settled_v1"
		return result, nil
	}
	return owner, quote, stub
}

func TestSealedRecordedSettlementReadNeverConfirmsAccounting(t *testing.T) {
	for _, state := range []string{"lane_observed_v1", "lane_settled_v1"} {
		t.Run(state, func(t *testing.T) {
			owner, quote, stub := recordedSettlementFixture(t, state)
			recovered, err := lookupPaidLaneRecordedSettlement(t.Context(), stub, owner, quote)
			require.NoError(t, err)
			require.Equal(t, state, recovered.state.recorded, "preserve settled read as read-only, never relabel observed")
			require.False(t, recovered.state.confirmed)
			require.EqualValues(t, 1, stub.reads.Load())
			require.Zero(t, stub.writes.Load())
			got, err := recovered.settleRecorded(t.Context())
			require.NoError(t, err)
			require.True(t, got.AccountingCommitted)
			require.True(t, got.AnalyticsUnconfirmed)
			require.False(t, got.RequiresReconciliation)
			require.Equal(t, owner.RequestID, got.AccountingEventID)
			require.Equal(t, 22, got.Actual)
			copied := *recovered
			second, err := copied.settleRecorded(t.Context())
			require.NoError(t, err)
			require.Equal(t, got, second)
			require.EqualValues(t, 1, stub.writes.Load(), "even settled Lookup must confirm via original Store.Settle")
		})
	}
}

func TestSealedRecordedSettlementRejectsUnprovedLookup(t *testing.T) {
	for _, kind := range []string{"error", "uncommitted", "request", "lane", "epoch", "generation", "user", "key", "fingerprint", "token_revision", "user_revision", "auth_revision", "cap", "digest", "quote", "actual_zero", "actual_over", "event", "held", "dispatched", "unknown", "review", "refunded", "canceled"} {
		t.Run(kind, func(t *testing.T) {
			owner, quote, stub := recordedSettlementFixture(t, "lane_observed_v1")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			lookup := stub.lookup
			stub.lookup = func(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
				r, err := lookup(ctx, ref)
				switch kind {
				case "error":
					err = errors.New("secret upstream or SQL detail")
				case "uncommitted":
					r.Committed = false
				case "request":
					r.Owner.RequestID += "x"
				case "lane":
					r.Owner.LaneID += "x"
				case "epoch":
					r.Owner.Epoch++
				case "generation":
					r.Owner.Generation++
				case "user":
					r.Owner.UserID++
				case "key":
					r.Owner.TokenID++
				case "fingerprint":
					r.Owner.TokenFingerprint = ""
				case "token_revision":
					r.Owner.TokenRevision++
				case "user_revision":
					r.Owner.UserRevision++
				case "auth_revision":
					r.Owner.UserAuthVersion++
				case "cap":
					r.Owner.Reserved++
				case "digest":
					r.Owner.QuoteDigest[0] ^= 1
				case "quote":
					r.Quote = nil
				case "actual_zero":
					r.Actual = 0
				case "actual_over":
					r.Actual = owner.Reserved + 1
				case "event":
					r.AccountingEventID = owner.RequestID
				case "held":
					r.State = "lane_held_v1"
				case "dispatched":
					r.State = "lane_dispatched_v1"
				case "unknown":
					r.State = "lane_unknown_v1"
				case "review":
					r.State = "lane_review_v1"
				case "refunded":
					r.State = "lane_refunded_v1"
				case "canceled":
					cancel()
				}
				return r, err
			}
			got, err := lookupPaidLaneRecordedSettlement(ctx, stub, owner, quote)
			require.ErrorIs(t, err, errPaidLaneAdapter)
			require.Nil(t, got)
			require.Zero(t, stub.writes.Load())
		})
	}
}

func TestSealedRecordedSettlementUnknownRequiresNewOriginalLookup(t *testing.T) {
	owner, quote, stub := recordedSettlementFixture(t, "lane_observed_v1")
	settle := stub.settle
	stub.settle = func(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
		r, _ := settle(ctx, ref)
		if stub.writes.Load() == 1 {
			return r, context.DeadlineExceeded
		}
		return r, nil
	}
	recovered, err := lookupPaidLaneRecordedSettlement(t.Context(), stub, owner, quote)
	require.NoError(t, err)
	got, err := recovered.settleRecorded(t.Context())
	require.ErrorIs(t, err, errPaidLaneAdapter)
	require.False(t, got.AccountingCommitted)
	require.Empty(t, got.AccountingEventID)
	require.True(t, got.RequiresReconciliation)
	copied := *recovered
	_, err = copied.settleRecorded(t.Context())
	require.Error(t, err)
	require.EqualValues(t, 1, stub.writes.Load(), "no hidden retry")
	lookup := stub.lookup
	stub.lookup = func(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
		r, err := lookup(ctx, ref)
		r.State = "lane_settled_v1"
		return r, err
	}
	reread, err := lookupPaidLaneRecordedSettlement(t.Context(), stub, owner, quote)
	require.NoError(t, err)
	require.False(t, reread.state.confirmed)
	final, err := reread.settleRecorded(t.Context())
	require.NoError(t, err)
	require.True(t, final.AccountingCommitted)
	require.EqualValues(t, 2, stub.reads.Load())
	require.EqualValues(t, 2, stub.writes.Load(), "explicit same-owner event validation only")
}

func TestSealedRecordedSettlementRejectsUnprovedCommit(t *testing.T) {
	for _, kind := range []string{"uncommitted", "wrong_owner", "wrong_actual", "wrong_quote", "wrong_event", "no_event", "observed", "error", "canceled"} {
		t.Run(kind, func(t *testing.T) {
			owner, quote, stub := recordedSettlementFixture(t, "lane_settled_v1")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			recovered, err := lookupPaidLaneRecordedSettlement(ctx, stub, owner, quote)
			require.NoError(t, err)
			settle := stub.settle
			stub.settle = func(ctx context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
				r, err := settle(ctx, ref)
				switch kind {
				case "uncommitted":
					r.Committed = false
				case "wrong_owner":
					r.Owner.TokenID++
				case "wrong_actual":
					r.Actual++
				case "wrong_quote":
					r.Quote = nil
				case "wrong_event":
					r.AccountingEventID += "x"
				case "no_event":
					r.AccountingEventID = ""
				case "observed":
					r.State = "lane_observed_v1"
				case "error":
					err = errors.New("sensitive SQL detail")
				case "canceled":
					cancel()
				}
				return r, err
			}
			got, err := recovered.settleRecorded(ctx)
			require.ErrorIs(t, err, errPaidLaneAdapter)
			require.False(t, got.AccountingCommitted)
			require.Empty(t, got.AccountingEventID)
			require.True(t, got.RequiresReconciliation)
			_, err = recovered.settleRecorded(t.Context())
			require.Error(t, err)
			require.EqualValues(t, 1, stub.writes.Load())
		})
	}
}

func TestSealedRecordedSettlementCopiesShareConcurrentAttempt(t *testing.T) {
	owner, quote, stub := recordedSettlementFixture(t, "lane_observed_v1")
	recovered, err := lookupPaidLaneRecordedSettlement(t.Context(), stub, owner, quote)
	require.NoError(t, err)
	copied := *recovered
	var group sync.WaitGroup
	for i := range 16 {
		run := recovered
		if i%2 == 0 {
			run = &copied
		}
		group.Go(func() {
			got, err := run.settleRecorded(t.Context())
			if err != nil || !got.AccountingCommitted {
				t.Error("expected one acknowledged original settlement")
			}
		})
	}
	group.Wait()
	require.EqualValues(t, 1, stub.writes.Load())
}

func TestSealedRecordedSettlementFactoriesStaySealed(t *testing.T) {
	owner, quote, stub := recordedSettlementFixture(t, "lane_observed_v1")
	_, err := lookupPaidLaneRecordedSettlement(nil, stub, owner, quote)
	require.Error(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = lookupPaidLaneRecordedSettlement(ctx, stub, owner, quote)
	require.Error(t, err)
	_, err = lookupPaidLaneRecordedSettlement(t.Context(), nil, owner, quote)
	require.Error(t, err)
	changed := quote
	changed.ModelRatio++
	_, err = lookupPaidLaneRecordedSettlement(t.Context(), stub, owner, changed)
	require.Error(t, err)
	require.Zero(t, stub.reads.Load())
	_, err = newPaidLaneModelRecordedSettlement(t.Context(), nil, owner, quote)
	require.Error(t, err)
	_, err = newPaidLaneModelRecordedSettlement(t.Context(), &model.PaidLaneV1Store{}, owner, quote)
	require.ErrorIs(t, err, errPaidLaneAdapter)
	var none *paidLaneRecordedSettlement
	got, err := none.settleRecorded(t.Context())
	require.Error(t, err)
	require.False(t, got.AccountingCommitted)
}
