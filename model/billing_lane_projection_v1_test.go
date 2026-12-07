package model

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// SOURCE ONLY, UNRUN. Pure and rollback-only checks are not a committed
// concurrency, durability or performance claim. See 15-projection-validation.
func TestBillingLaneV1ProjectionExactEventIdentity(t *testing.T) {
	_, _, _, event := laneV1SettlementPureFixture(t)
	p, err := laneV1ProjectionFromEvent(event)
	require.NoError(t, err)
	require.Equal(t, event.RequestID, p.RequestID)
	require.EqualValues(t, 5, p.ActualQuota)
	again, err := laneV1ProjectionFromEvent(event)
	require.NoError(t, err)
	require.Equal(t, p, again)
	for _, edit := range []func(*billingLaneV1SettlementEvent){
		func(e *billingLaneV1SettlementEvent) { e.RequestID += "-other" },
		func(e *billingLaneV1SettlementEvent) { e.LaneID += "-other" },
		func(e *billingLaneV1SettlementEvent) { e.HolderGeneration++ },
		func(e *billingLaneV1SettlementEvent) { e.UserID++ },
		func(e *billingLaneV1SettlementEvent) { e.TokenID++ },
		func(e *billingLaneV1SettlementEvent) { e.ChannelID++ },
		func(e *billingLaneV1SettlementEvent) { e.QuoteDigest = strings.Repeat("a", 64) },
		func(e *billingLaneV1SettlementEvent) { e.SpentBefore++; e.SpentAfter++ },
	} {
		changed := event
		edit(&changed)
		other, err := laneV1ProjectionFromEvent(changed)
		require.NoError(t, err)
		require.NotEqual(t, p.EventHash, other.EventHash, "same amount is not the same accounting event")
	}
	for _, edit := range []func(*billingLaneV1SettlementEvent){
		func(e *billingLaneV1SettlementEvent) { e.RequestID = "" },
		func(e *billingLaneV1SettlementEvent) { e.ActualQuota = 0 },
		func(e *billingLaneV1SettlementEvent) { e.TotalTokens++ },
		func(e *billingLaneV1SettlementEvent) { e.SpentAfter++ },
		func(e *billingLaneV1SettlementEvent) { e.PaidAvailableBefore = -1 },
	} {
		bad := event
		edit(&bad)
		got, err := laneV1ProjectionFromEvent(bad)
		require.Error(t, err)
		require.Equal(t, billingLaneV1ProjectionApplied{}, got)
	}
}

func TestBillingLaneV1ProjectionSealedNestedCancelledAndBoundedBeforeSQL(t *testing.T) {
	for _, store := range []*billingLaneV1ProjectionStore{nil, {}, {cap: billingLaneV1LabCapability{isolatedFixture: true}}} {
		page, err := store.discover(context.Background(), 1)
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.Equal(t, billingLaneV1DiscoveryPage{}, page)
		n, err := store.project(context.Background(), 1)
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.Zero(t, n)
	}
	f := &laneV1FaultTx{}
	db := laneV1FaultHandle(t, f, context.Background())
	s := &billingLaneV1ProjectionStore{db: db, cap: billingLaneV1LabCapability{isolatedFixture: true}}
	n, err := s.project(context.Background(), 1)
	require.ErrorIs(t, err, errBillingLaneV1Sealed)
	require.Zero(t, n)
	require.Empty(t, f.commands)
	pool := &laneV1SettlementNoTxPool{ConnPool: f}
	db, err = gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	s.db = db
	for _, limit := range []int{-1, 0, billingLaneV1ProjectionBatchMax + 1} {
		n, err = s.project(context.Background(), limit)
		require.ErrorIs(t, err, errBillingLaneV1Projection)
		require.Zero(t, n)
		page, err := s.discover(context.Background(), limit)
		require.ErrorIs(t, err, errBillingLaneV1Projection)
		require.Equal(t, billingLaneV1DiscoveryPage{}, page)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n, err = s.project(ctx, 1)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, n)
	page, err := s.discover(ctx, 1)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, billingLaneV1DiscoveryPage{}, page)
	require.Empty(t, f.commands, "no begin, SELECT, mutation, or source row lock before guard")
}

func TestBillingLaneV1ProjectionPostgresRejectsSameTransactionEvent(t *testing.T) {
	f := laneV1SettlementPostgresFixture(t)
	f.observe(t, f.refs[0], 2)
	_, err := settleBillingLaneV1ObservedTx(f.tx, f.cap, f.refs[0])
	require.NoError(t, err)
	source, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", "14-sealed-projection.sql"))
	require.NoError(t, err)
	var kept []string
	for _, line := range strings.Split(string(source), "\n") {
		if line != "BEGIN;" && line != "COMMIT;" {
			kept = append(kept, line)
		}
	}
	require.NoError(t, f.tx.Exec(strings.Join(kept, "\n")).Error)
	for _, table := range []string{"pending", "applied", "totals", "sweep"} {
		require.NoError(t, f.tx.Exec("ALTER TABLE public.billing_lane_projection_"+table+"_v1 DROP CONSTRAINT billing_lane_projection_"+table+"_v1_sealed").Error)
	}
	var event billingLaneV1SettlementEvent
	require.NoError(t, f.tx.Table("public.billing_lane_settlement_events_v1").Where("request_id=?", f.refs[0].RequestID).Take(&event).Error)
	applied, err := laneV1ProjectionFromEvent(event)
	require.NoError(t, err)
	err = withBillingLaneV1Savepoint(f.tx, func(tx *gorm.DB) error {
		return tx.Table("public.billing_lane_projection_applied_v1").Create(&applied).Error
	})
	require.ErrorContains(t, err, "committed settlement event")
	var count int64
	require.NoError(t, f.tx.Table("public.billing_lane_projection_applied_v1").Count(&count).Error)
	require.Zero(t, count)
	f.assertMoney(t, 75, 20, 5, 1)
	// Fixture rolls back. This explicitly cannot demonstrate a successful
	// post-commit projection or an actual connection failure during COMMIT.
}

// Uses the independently supplied true-commit fixture (59cd680 or its reviewed
// successor). Run ONLY this top-level test in its own fresh database, separate
// from TestBillingLaneV1OuterCommitRecoveryPostgres: both preserve their rows.
func TestBillingLaneV1ProjectionCommittedPostgres(t *testing.T) {
	if os.Getenv("TEST_LANE_PROJECTION_COMMIT") != "isolated-real-commit" {
		t.Skip("requires an additional explicit projection opt-in and a fresh evidence database")
	}
	f := laneCommittedPostgresFixture(t)
	source, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", "14-sealed-projection.sql"))
	require.NoError(t, err)
	require.NoError(t, f.write.Exec(string(source)).Error)
	for _, table := range []string{"pending", "applied", "totals", "sweep"} {
		require.NoError(t, f.write.Exec("ALTER TABLE public.billing_lane_projection_"+table+"_v1 DROP CONSTRAINT billing_lane_projection_"+table+"_v1_sealed").Error)
	}
	s := &billingLaneV1ProjectionStore{db: f.write, cap: f.store.cap}
	recoverStore := &billingLaneV1ProjectionStore{db: f.read, cap: f.store.cap}
	for i, mode := range []string{"normal", "lose_ack_after_commit", "cancel_after_commit", "reject_before_commit"} {
		t.Run(mode, func(t *testing.T) {
			ref := f.seed(t, "proj-"+[]string{"n", "l", "c", "r"}[i], true)
			_, err := f.store.Settle(t.Context(), ref)
			require.NoError(t, err)
			page, err := s.discover(t.Context(), billingLaneV1ProjectionBatchMax)
			require.NoError(t, err)
			require.Equal(t, billingLaneV1DiscoveryPage{Scanned: i + 1, Enqueued: 1, SweepDone: true}, page)
			page, err = s.discover(t.Context(), billingLaneV1ProjectionBatchMax)
			require.NoError(t, err)
			require.Equal(t, billingLaneV1DiscoveryPage{Scanned: i + 1, SweepDone: true}, page)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if mode == "cancel_after_commit" {
				f.pool.cancelAfter = cancel
			} else {
				f.pool.mode = mode
			}
			n, err := s.project(ctx, 1)
			if mode == "normal" {
				require.NoError(t, err)
				require.Equal(t, 1, n)
			} else {
				require.Error(t, err)
				require.Zero(t, n)
			}
			// The second independent session sees committed results only.
			n, err = recoverStore.project(t.Context(), 1)
			require.NoError(t, err)
			if mode == "reject_before_commit" {
				require.Equal(t, 1, n)
			} else {
				require.Zero(t, n)
			}
			page, err = recoverStore.discover(t.Context(), billingLaneV1ProjectionBatchMax)
			require.NoError(t, err)
			require.Equal(t, billingLaneV1DiscoveryPage{Scanned: i + 1, SweepDone: true}, page)
			// Simulate a repair replay restoring the SAME pending request ID.
			require.NoError(t, f.read.Exec("INSERT INTO public.billing_lane_projection_pending_v1(request_id) VALUES (?)", ref.RequestID).Error)
			n, err = recoverStore.project(t.Context(), 1)
			require.NoError(t, err)
			require.Equal(t, 1, n)
			var applied billingLaneV1ProjectionApplied
			require.NoError(t, f.read.Table("public.billing_lane_projection_applied_v1").Where("request_id=?", ref.RequestID).Take(&applied).Error)
			require.EqualValues(t, 5, applied.ActualQuota)
			var totals billingLaneV1ProjectionBucket
			require.NoError(t, f.read.Table("public.billing_lane_projection_totals_v1").Where("lane_id=? AND funding_epoch=?", ref.LaneID, ref.Epoch).Take(&totals).Error)
			require.EqualValues(t, 1, totals.RequestCount)
			require.EqualValues(t, 5, totals.TotalQuota)
			require.EqualValues(t, 2, totals.PromptTokens)
			require.EqualValues(t, 1, totals.CompletionTokens)
			require.EqualValues(t, 3, totals.TotalTokens)
			f.assertState(t, ref, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
		})
	}
	t.Run("bounded_repeatable_sweep", func(t *testing.T) {
		anchor := f.seed(t, "b-proj", true)
		high := f.seed(t, "y-proj", true)
		for _, ref := range []PaidLaneV1OwnerRef{anchor, high} {
			_, err := f.store.Settle(t.Context(), ref)
			require.NoError(t, err)
		}
		assertCursor := func(high, after string) {
			t.Helper()
			var got struct{ RoundHighID, AfterRequestID string }
			require.NoError(t, f.read.Table("public.billing_lane_projection_sweep_v1").Where("slot=1").Take(&got).Error)
			require.Equal(t, high, got.RoundHighID)
			require.Equal(t, after, got.AfterRequestID)
		}
		assertQueue := func(want ...string) {
			t.Helper()
			var got []string
			require.NoError(t, f.read.Table("public.billing_lane_projection_pending_v1").Order("request_id").Pluck("request_id", &got).Error)
			require.ElementsMatch(t, want, got)
		}
		f.pool.mode = "reject_before_commit"
		page, err := s.discover(t.Context(), 1)
		require.ErrorIs(t, err, errLaneFixtureCommitRejected)
		require.Equal(t, billingLaneV1DiscoveryPage{}, page)
		assertCursor("", "")
		assertQueue()
		f.pool.mode = "lose_ack_after_commit"
		page, err = s.discover(t.Context(), 1)
		require.ErrorIs(t, err, errLaneFixtureCommitACK)
		require.Equal(t, billingLaneV1DiscoveryPage{}, page)
		assertCursor(high.RequestID, anchor.RequestID)
		assertQueue(anchor.RequestID)
		n, err := recoverStore.project(t.Context(), 1)
		require.NoError(t, err)
		require.Equal(t, 1, n)
		// Both commit AFTER the sweep's upper key and first page were saved.
		// Lower ID is already behind the active cursor; higher is above its bound.
		late := f.seed(t, "a-proj", true)
		above := f.seed(t, "z-proj", true)
		for _, ref := range []PaidLaneV1OwnerRef{late, above} {
			_, err := f.store.Settle(t.Context(), ref)
			require.NoError(t, err)
		}
		page, err = recoverStore.discover(t.Context(), 1)
		require.NoError(t, err)
		require.Equal(t, billingLaneV1DiscoveryPage{Scanned: 1}, page, "history-only page is not completion or drain proof")
		assertQueue()
		page, err = recoverStore.discover(t.Context(), billingLaneV1ProjectionBatchMax)
		require.NoError(t, err)
		require.Equal(t, billingLaneV1DiscoveryPage{Scanned: 4, Enqueued: 1, SweepDone: true}, page)
		assertCursor("", "")
		assertQueue(high.RequestID)
		n, err = recoverStore.project(t.Context(), 1)
		require.NoError(t, err)
		require.Equal(t, 1, n)
		page, err = recoverStore.discover(t.Context(), billingLaneV1ProjectionBatchMax)
		require.NoError(t, err)
		require.Equal(t, billingLaneV1DiscoveryPage{Scanned: 8, Enqueued: 2, SweepDone: true}, page)
		assertQueue(late.RequestID, above.RequestID)
		n, err = recoverStore.project(t.Context(), 2)
		require.NoError(t, err)
		require.Equal(t, 2, n)
		assertQueue()
		for _, ref := range []PaidLaneV1OwnerRef{anchor, high, late, above} {
			var receipts int64
			require.NoError(t, f.read.Table("public.billing_lane_projection_applied_v1").Where("request_id=?", ref.RequestID).Count(&receipts).Error)
			require.EqualValues(t, 1, receipts)
			f.assertState(t, ref, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
		}
	})
}
