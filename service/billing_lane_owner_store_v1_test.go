package service

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

// Interface fixture only; not a substitute for model PG/COMMIT regressions.
type paidLaneModelStoreStub struct {
	reserve func(context.Context, model.PaidLaneV1OwnerRef, []byte, string) (model.PaidLaneV1Receipt, error)
	lookup  func(context.Context, model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error)
}

func (s *paidLaneModelStoreStub) Reserve(ctx context.Context, r model.PaidLaneV1OwnerRef, q []byte, ip string) (model.PaidLaneV1Receipt, error) {
	return s.reserve(ctx, r, q, ip)
}

func (s *paidLaneModelStoreStub) Lookup(ctx context.Context, r model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
	return s.lookup(ctx, r)
}

func TestPaidLaneModelReserveNeverGrantsDispatch(t *testing.T) {
	for _, replay := range []bool{false, true} {
		s, _, _, _, _ := paidLaneAdapterFixture(t)
		calls := 0
		store := &paidLaneModelStoreStub{
			reserve: func(_ context.Context, owner model.PaidLaneV1OwnerRef, quote []byte, ip string) (model.PaidLaneV1Receipt, error) {
				calls++
				require.Equal(t, paidLaneModelOwnerRef(s.owner), owner)
				require.Equal(t, "192.0.2.1", ip)
				return model.PaidLaneV1Receipt{Owner: owner, Quote: quote, State: "lane_held_v1", Committed: true, Replayed: replay}, nil
			},
		}
		r, err := reservePaidLaneOwnerModel(t.Context(), store, s.owner, s.quote, "192.0.2.1", []byte(paidLaneTestBody), paidLaneBoundAdmissionFixture(t, s.owner, s.quote, []byte(paidLaneTestBody)))
		require.NoError(t, err)
		allowed, err := r.adapter.dispatch(t.Context(), []byte(paidLaneTestBody))
		require.False(t, allowed)
		require.Error(t, err)
		require.Error(t, r.adapter.releaseNeverDispatched(t.Context()))
		owned, err := r.settleRecorded(t.Context())
		require.True(t, owned)
		require.Error(t, err)
		require.Equal(t, 1, calls)
	}
}

func TestPaidLaneModelReceiptFailsClosed(t *testing.T) {
	changes := map[string]func(*model.PaidLaneV1Receipt){
		"uncommitted":            func(r *model.PaidLaneV1Receipt) { r.Committed = false },
		"wrong_owner":            func(r *model.PaidLaneV1Receipt) { r.Owner.TokenID++ },
		"wrong_amount":           func(r *model.PaidLaneV1Receipt) { r.Owner.Reserved++ },
		"wrong_quote":            func(r *model.PaidLaneV1Receipt) { r.Quote = []byte(`{"version":1}`) },
		"settled_without_proof":  func(r *model.PaidLaneV1Receipt) { r.State = "lane_settled_v1" },
		"invented_counter_proof": func(r *model.PaidLaneV1Receipt) { r.AccountingEventID = r.Owner.RequestID },
		"unexpected_actual":      func(r *model.PaidLaneV1Receipt) { r.Actual = 1 },
	}
	for name, mutate := range changes {
		t.Run(name, func(t *testing.T) {
			s, _, _, _, _ := paidLaneAdapterFixture(t)
			calls := 0
			store := &paidLaneModelStoreStub{reserve: func(_ context.Context, owner model.PaidLaneV1OwnerRef, quote []byte, _ string) (model.PaidLaneV1Receipt, error) {
				calls++
				r := model.PaidLaneV1Receipt{Owner: owner, Quote: quote, State: "lane_held_v1", Committed: true}
				mutate(&r)
				return r, nil
			}}
			r, err := reservePaidLaneOwnerModel(t.Context(), store, s.owner, s.quote, "192.0.2.1", []byte(paidLaneTestBody), paidLaneBoundAdmissionFixture(t, s.owner, s.quote, []byte(paidLaneTestBody)))
			require.Nil(t, r)
			require.Error(t, err)
			require.Equal(t, 1, calls, "no fallback reserve or refund after bad ACK")
		})
	}
}

func TestPaidLaneModelPortRejectsEveryWriteAction(t *testing.T) {
	s, _, _, _, _ := paidLaneAdapterFixture(t)
	p := &paidLaneOwnerModelPort{store: &paidLaneModelStoreStub{
		lookup: func(context.Context, model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
			t.Fatal("unsupported action reached the model")
			return model.PaidLaneV1Receipt{}, nil
		},
	}}
	for _, action := range []string{"dispatch", "unknown", "observe", "settle", "never_dispatched_refund", "reserve", ""} {
		_, err := p.apply(t.Context(), paidLaneOwnerEvent{Owner: s.owner, Action: action})
		require.Error(t, err)
	}
}

func TestPaidLaneModelAmbiguousCommitNeverRetries(t *testing.T) {
	s, _, _, _, _ := paidLaneAdapterFixture(t)
	calls := 0
	store := &paidLaneModelStoreStub{reserve: func(_ context.Context, owner model.PaidLaneV1OwnerRef, quote []byte, _ string) (model.PaidLaneV1Receipt, error) {
		calls++
		return model.PaidLaneV1Receipt{Owner: owner, Quote: quote, State: "lane_held_v1", Committed: true}, context.DeadlineExceeded
	}}
	r, err := reservePaidLaneOwnerModel(t.Context(), store, s.owner, s.quote, "192.0.2.1", []byte(paidLaneTestBody), paidLaneBoundAdmissionFixture(t, s.owner, s.quote, []byte(paidLaneTestBody)))
	require.Nil(t, r)
	require.Error(t, err)
	require.Equal(t, 1, calls)
}

func TestPaidLaneModelLookupNeverCreatesOrWritesOwner(t *testing.T) {
	s, _, _, _, _ := paidLaneAdapterFixture(t)
	quote, _, err := paidlanequote.Canonical(paidlanequote.Quote(s.quote))
	require.NoError(t, err)
	calls := 0
	store := &paidLaneModelStoreStub{
		reserve: func(context.Context, model.PaidLaneV1OwnerRef, []byte, string) (model.PaidLaneV1Receipt, error) {
			t.Fatal("read recovery attempted to create or reserve an owner")
			return model.PaidLaneV1Receipt{}, nil
		},
		lookup: func(_ context.Context, owner model.PaidLaneV1OwnerRef) (model.PaidLaneV1Receipt, error) {
			calls++
			require.Equal(t, paidLaneModelOwnerRef(s.owner), owner)
			return model.PaidLaneV1Receipt{Owner: owner, Quote: quote, State: "lane_observed_v1", Actual: 22, Committed: true, Replayed: true}, nil
		},
	}
	r, err := resumePaidLaneOwnerAdapter(t.Context(), &paidLaneOwnerModelPort{store: store}, s.owner, s.quote)
	require.NoError(t, err)
	owned, err := r.settleRecorded(t.Context())
	require.True(t, owned)
	require.Error(t, err, "this read-only model seam has no settlement/counter writer")
	allowed, err := r.adapter.dispatch(t.Context(), []byte(paidLaneTestBody))
	require.False(t, allowed)
	require.Error(t, err)
	require.Equal(t, 1, calls, "no repeated query, new reserve or unsupported write")
}

func TestPaidLaneModelRejectsInvalidInputsBeforeStore(t *testing.T) {
	s, _, _, _, _ := paidLaneAdapterFixture(t)
	store := &paidLaneModelStoreStub{reserve: func(context.Context, model.PaidLaneV1OwnerRef, []byte, string) (model.PaidLaneV1Receipt, error) {
		t.Fatal("invalid request reached store")
		return model.PaidLaneV1Receipt{}, nil
	}}
	admission := paidLaneBoundAdmissionFixture(t, s.owner, s.quote, []byte(paidLaneTestBody))
	r, err := reservePaidLaneOwnerModel(nil, store, s.owner, s.quote, "192.0.2.1", []byte(paidLaneTestBody), admission)
	require.Nil(t, r)
	require.Error(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r, err = reservePaidLaneOwnerModel(ctx, store, s.owner, s.quote, "192.0.2.1", []byte(paidLaneTestBody), admission)
	require.Nil(t, r)
	require.Error(t, err)
	q := s.quote
	q.ModelRatio++
	r, err = reservePaidLaneOwnerModel(t.Context(), store, s.owner, q, "192.0.2.1", []byte(paidLaneTestBody), admission)
	require.Nil(t, r)
	require.Error(t, err, "never reprice original owner before reserve/replay")
}

func TestPaidLaneOwnerReserveRejectsUnqualifiedBoundBeforeModel(t *testing.T) {
	s, _, _, _, _ := paidLaneAdapterFixture(t)
	calls := 0
	store := &paidLaneModelStoreStub{reserve: func(context.Context, model.PaidLaneV1OwnerRef, []byte, string) (model.PaidLaneV1Receipt, error) {
		calls++
		return model.PaidLaneV1Receipt{}, nil
	}}
	r, err := reservePaidLaneOwnerModel(t.Context(), store, s.owner, s.quote, "192.0.2.1", []byte(paidLaneTestBody), paidLaneBoundAdmission{})
	require.ErrorIs(t, err, errPaidLaneAdapter)
	require.Nil(t, r)
	require.Zero(t, calls)
}
