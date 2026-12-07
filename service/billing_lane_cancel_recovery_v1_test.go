package service

import (
	"context"
	"errors"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestSealedOriginalCancellationOnlyAcceptsExactPostCommitReceipt(t *testing.T) {
	for _, kind := range []string{"fresh", "same_receipt_replay", "uncommitted", "other_request", "other_key", "other_grant", "other_quote", "changed_reserve", "wrong_receipt", "held", "dispatched", "unknown", "observed", "review", "settled", "model_error", "cancel_after_callback"} {
		t.Run(kind, func(t *testing.T) {
			owner, _, _ := paidLaneDispatchProofFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			r := &paidLaneOriginalCancellation{owner: owner, cancel: func(got context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1CancellationReceipt, error) {
				calls++
				require.Equal(t, ctx, got)
				require.Equal(t, paidLaneModelOwnerRef(owner), ref)
				ack := model.PaidLaneV1CancellationReceipt{
					Owner: ref, State: "lane_refunded_v1", CancellationReceiptID: ref.RequestID, Committed: true,
				}
				switch kind {
				case "same_receipt_replay":
					ack.Replayed = true
				case "uncommitted":
					ack.Committed = false
				case "other_request":
					ack.Owner.RequestID = "other-request"
				case "other_key":
					ack.Owner.TokenID++
					ack.Owner.TokenRevision++
				case "other_grant":
					ack.Owner.Generation++
				case "other_quote":
					ack.Owner.QuoteDigest[0] ^= 1
				case "changed_reserve":
					ack.Owner.Reserved++
				case "wrong_receipt":
					ack.CancellationReceiptID = "other-request"
				case "held", "dispatched", "unknown", "observed", "review", "settled":
					ack.State = "lane_" + kind + "_v1"
				case "model_error":
					return ack, errors.New("synthetic private database detail")
				case "cancel_after_callback":
					cancel()
				}
				return ack, nil
			}}
			ack, err := r.attempt(ctx)
			require.Equal(t, 1, calls, "one explicit model call, no implicit retry")
			if kind == "fresh" || kind == "same_receipt_replay" {
				require.NoError(t, err)
				require.Equal(t, paidLaneCancellationAck{Owner: owner, CancellationReceiptID: owner.RequestID, Replayed: kind == "same_receipt_replay"}, ack)
				return
			}
			require.ErrorIs(t, err, errPaidLaneAdapter)
			require.Equal(t, paidLaneCancellationAck{}, ack)
		})
	}
}

func TestSealedOriginalCancellationLostAckDoesNotChooseAnotherOwner(t *testing.T) {
	owner, _, _ := paidLaneDispatchProofFixture(t)
	calls := 0
	r := &paidLaneOriginalCancellation{owner: owner, cancel: func(_ context.Context, ref model.PaidLaneV1OwnerRef) (model.PaidLaneV1CancellationReceipt, error) {
		calls++
		require.Equal(t, paidLaneModelOwnerRef(owner), ref)
		if calls == 1 {
			return model.PaidLaneV1CancellationReceipt{}, context.DeadlineExceeded
		}
		return model.PaidLaneV1CancellationReceipt{
			Owner: ref, State: "lane_refunded_v1", CancellationReceiptID: ref.RequestID, Committed: true, Replayed: true,
		}, nil
	}}
	ack, err := r.attempt(t.Context())
	require.ErrorIs(t, err, errPaidLaneAdapter)
	require.Equal(t, paidLaneCancellationAck{}, ack)
	require.Equal(t, 1, calls)
	ack, err = r.attempt(t.Context()) // explicit receipt replay only, not a send
	require.NoError(t, err)
	require.Equal(t, 2, calls)
	require.True(t, ack.Replayed)
	require.Equal(t, owner.RequestID, ack.CancellationReceiptID)
}

func TestSealedOriginalCancellationFailsClosedWithoutLiveContextOrStore(t *testing.T) {
	owner, _, _ := paidLaneDispatchProofFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	calls := 0
	r := &paidLaneOriginalCancellation{owner: owner, cancel: func(context.Context, model.PaidLaneV1OwnerRef) (model.PaidLaneV1CancellationReceipt, error) {
		calls++
		return model.PaidLaneV1CancellationReceipt{}, nil
	}}
	for _, input := range []context.Context{nil, ctx} {
		ack, err := r.attempt(input)
		require.ErrorIs(t, err, errPaidLaneAdapter)
		require.Equal(t, paidLaneCancellationAck{}, ack)
	}
	r.owner.QuoteDigest = [32]byte{}
	_, err := r.attempt(t.Context())
	require.ErrorIs(t, err, errPaidLaneAdapter)
	require.Zero(t, calls)
	invalid, err := newPaidLaneModelCancellation(nil, owner)
	require.ErrorIs(t, err, errPaidLaneAdapter)
	require.Nil(t, invalid)
	sealed, err := newPaidLaneModelCancellation(&model.PaidLaneV1Store{}, owner)
	require.NoError(t, err)
	ack, err := sealed.attempt(t.Context())
	require.ErrorIs(t, err, errPaidLaneAdapter)
	require.Equal(t, paidLaneCancellationAck{}, ack)
}
