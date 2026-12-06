package model

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// SOURCE ONLY / UNRUN. The PG cases share only a rollback-only empty dedicated
// schema; they do not execute real transport, commit, crash or race acceptance.
func TestBillingLaneV1CancellationOriginalIdentityAndZeroConsumption(t *testing.T) {
	ref, _, _, _ := laneV1SettlementPureFixture(t)
	e := billingLaneV1CancellationEvent{RequestID: ref.RequestID, LaneID: ref.LaneID, FundingEpoch: ref.Epoch, HolderGeneration: ref.Generation,
		UserID: ref.UserID, TokenID: ref.TokenID, ReservedQuota: ref.Reserved,
		PaidAvailableBefore: 60, PaidAvailableAfter: 80, KeyAvailableBefore: 60, KeyAvailableAfter: 80,
		HeldBefore: 40, HeldAfter: 20, SpentBefore: 3, SpentAfter: 3, OpenBefore: 2, OpenAfter: 1}
	_, _, _, settlement := laneV1SettlementPureFixture(t)
	e.QuoteDigest = settlement.QuoteDigest
	require.True(t, e.matches(ref))
	for _, edit := range []func(*billingLaneV1CancellationEvent){
		func(e *billingLaneV1CancellationEvent) { e.LaneID += "other" },
		func(e *billingLaneV1CancellationEvent) { e.FundingEpoch++ },
		func(e *billingLaneV1CancellationEvent) { e.HolderGeneration++ },
		func(e *billingLaneV1CancellationEvent) { e.TokenID++ },
		func(e *billingLaneV1CancellationEvent) { e.ReservedQuota++ },
		func(e *billingLaneV1CancellationEvent) { e.SpentAfter++ },
		func(e *billingLaneV1CancellationEvent) { e.PaidAvailableAfter++ },
	} {
		bad := e
		edit(&bad)
		require.False(t, bad.matches(ref))
	}
}

func TestBillingLaneV1CancellationRejectsSealedAndNested(t *testing.T) {
	ref, _, _, _ := laneV1SettlementPureFixture(t)
	for _, store := range []*PaidLaneV1Store{nil, {}, {cap: billingLaneV1LabCapability{isolatedFixture: true}}} {
		r, err := store.CancelBeforeDispatch(context.Background(), ref)
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.Equal(t, PaidLaneV1CancellationReceipt{}, r)
	}
	f := &laneV1FaultTx{}
	store := &PaidLaneV1Store{db: laneV1FaultHandle(t, f, context.Background()), cap: billingLaneV1LabCapability{isolatedFixture: true}}
	r, err := store.CancelBeforeDispatch(context.Background(), ref)
	require.ErrorIs(t, err, errBillingLaneV1Sealed)
	require.Equal(t, PaidLaneV1CancellationReceipt{}, r)
	require.Empty(t, f.commands)
	require.False(t, f.committed)
}

func TestBillingLaneV1CancellationPostgresExactReplayAndNoRedistribution(t *testing.T) {
	f := laneV1TerminalPostgresFixture(t, false)
	_, err := stopBillingLaneV1GrantTx(f.tx, f.refs[0].binding())
	require.NoError(t, err, "stop removes new sends but must not destroy held-only cancellation")
	r, err := cancelBillingLaneV1HeldTx(f.tx, f.cap, f.refs[0])
	require.NoError(t, err)
	require.Equal(t, "lane_refunded_v1", r.State)
	require.Equal(t, f.refs[0].RequestID, r.CancellationReceiptID)
	require.False(t, r.Committed)
	require.False(t, r.Replayed)
	f.assertMoney(t, 80, 20, 0, 1)
	again, err := cancelBillingLaneV1HeldTx(f.tx, f.cap, f.refs[0])
	require.NoError(t, err)
	require.True(t, again.Replayed)
	require.False(t, again.Committed)
	f.assertMoney(t, 80, 20, 0, 1)
	_, prepared, err := markBillingLaneV1DispatchTx(f.tx, f.cap, f.refs[0], f.quote.OutboundDigest, "127.0.0.1")
	require.Error(t, err)
	require.False(t, prepared, "cancelled original request can never become a send")
	_, err = cancelBillingLaneV1HeldTx(f.tx, f.cap, f.refs[1])
	require.ErrorContains(t, err, "one original request per outer transaction")
	_, err = settleBillingLaneV1ObservedTx(f.tx, f.cap, f.refs[1])
	require.ErrorContains(t, err, "one original request per outer transaction", "mixed terminal operations retain the same latch")
	var n int64
	require.NoError(t, f.tx.Table("public.billing_lane_cancellation_events_v1").Count(&n).Error)
	require.EqualValues(t, 1, n)
	require.NoError(t, f.tx.Table("public.billing_lane_settlement_events_v1").Count(&n).Error)
	require.Zero(t, n, "cancellation must not produce a consumption event")
	require.NoError(t, f.tx.Exec("SET CONSTRAINTS ALL IMMEDIATE").Error)
}

func TestBillingLaneV1CancellationPostgresRejectsSentUnknownObservedAndReview(t *testing.T) {
	for _, state := range []string{"lane_dispatched_v1", "lane_unknown_v1", "lane_observed_v1", "lane_review_v1"} {
		t.Run(state, func(t *testing.T) {
			f := laneV1TerminalPostgresFixture(t, true)
			switch state {
			case "lane_unknown_v1":
				require.NoError(t, f.tx.Table("public.billing_finalizations").Where("request_id=?", f.refs[0].RequestID).Update("state", state).Error)
			case "lane_observed_v1":
				f.observe(t, f.refs[0], 2)
			case "lane_review_v1":
				f.observe(t, f.refs[0], 30)
			}
			_, err := stopBillingLaneV1GrantTx(f.tx, f.refs[0].binding())
			require.NoError(t, err)
			r, err := cancelBillingLaneV1HeldTx(f.tx, f.cap, f.refs[0])
			require.Error(t, err, "neither stop nor caller desire to cancel proves non-delivery")
			require.Equal(t, PaidLaneV1CancellationReceipt{}, r)
			f.assertMoney(t, 60, 40, 0, 2)
			var n int64
			require.NoError(t, f.tx.Table("public.billing_lane_cancellation_events_v1").Count(&n).Error)
			require.Zero(t, n)
		})
	}
}

func TestBillingLaneV1CancellationPostgresOwnerFailureRollsBackGrantAndReceipt(t *testing.T) {
	f := laneV1TerminalPostgresFixture(t, false)
	require.NoError(t, f.tx.Exec(`CREATE FUNCTION pg_temp.reject_lane_cancel_owner() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
	 RAISE EXCEPTION 'fixture owner cancellation failure'; END $$;
	 CREATE TRIGGER fixture_owner_cancel_failure BEFORE UPDATE ON public.billing_finalizations FOR EACH ROW
	 WHEN (NEW.state='lane_refunded_v1') EXECUTE FUNCTION pg_temp.reject_lane_cancel_owner()`).Error)
	r, err := cancelBillingLaneV1HeldTx(f.tx, f.cap, f.refs[0])
	require.ErrorContains(t, err, "fixture owner cancellation failure")
	require.Equal(t, PaidLaneV1CancellationReceipt{}, r)
	f.assertMoney(t, 60, 40, 0, 2)
	var n int64
	require.NoError(t, f.tx.Table("public.billing_lane_cancellation_events_v1").Count(&n).Error)
	require.Zero(t, n)
	require.NoError(t, f.tx.Exec("DROP TRIGGER fixture_owner_cancel_failure ON public.billing_finalizations").Error)
	// Failed first request rolls back its latch and all held money; second may
	// now proceed, without treating the first error as an acknowledged refund.
	r, err = cancelBillingLaneV1HeldTx(f.tx, f.cap, f.refs[1])
	require.NoError(t, err)
	require.False(t, r.Committed)
	f.assertMoney(t, 80, 20, 0, 1)
	require.NoError(t, f.tx.Exec("SET CONSTRAINTS ALL IMMEDIATE").Error)
}

func TestBillingLaneV1CancellationPostgresDirectTerminalWithoutEventFails(t *testing.T) {
	f := laneV1TerminalPostgresFixture(t, false)
	err := withBillingLaneV1Savepoint(f.tx, func(tx *gorm.DB) error {
		return tx.Table("public.billing_finalizations").Where("request_id=?", f.refs[0].RequestID).Update("state", "lane_refunded_v1").Error
	})
	require.Error(t, err)
	f.assertMoney(t, 60, 40, 0, 2)
}
