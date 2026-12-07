package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBillingLaneV1OwnerCapacityErrorRequiresExactDatabaseIdentity(t *testing.T) {
	original := &pgconn.PgError{Code: "23514", SchemaName: "public", TableName: "billing_finalizations", ConstraintName: "billing_lane_owner_capacity_v1"}
	err := classifyBillingLaneV1OwnerCapacityError(fmt.Errorf("wrapped: %w", original))
	require.ErrorIs(t, err, ErrBillingLaneV1GrantFull)
	require.ErrorIs(t, err, original)
	for _, change := range []func(*pgconn.PgError){
		func(e *pgconn.PgError) { e.Code = "40001" },
		func(e *pgconn.PgError) { e.SchemaName = "other" },
		func(e *pgconn.PgError) { e.TableName = "other" },
		func(e *pgconn.PgError) { e.ConstraintName = "other" },
	} {
		other := *original
		change(&other)
		require.NotErrorIs(t, classifyBillingLaneV1OwnerCapacityError(&other), ErrBillingLaneV1GrantFull)
	}
	require.NotErrorIs(t, classifyBillingLaneV1OwnerCapacityError(errors.New(ErrBillingLaneV1GrantFull.Error())), ErrBillingLaneV1GrantFull)
}

func TestBillingLaneV1OwnerCapacityPostgres(t *testing.T) {
	f := laneCommittedPostgresFixture(t)
	// Every history item really reserves and cancels in its own committed
	// transaction. This fixture needs a larger setup budget than the small
	// commit-fault cases; no guard, durability setting or seal is relaxed here.
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	t.Cleanup(cancel)
	f.write, f.read = f.write.WithContext(ctx), f.read.WithContext(ctx)
	f.store.db, f.lookup.db = f.write, f.read
	base := f.seed(t, "capacity-history", true)
	_, err := f.store.Settle(ctx, base)
	require.NoError(t, err)
	baseReceipt, err := f.lookup.Lookup(ctx, base)
	require.NoError(t, err)
	raw := baseReceipt.Quote
	refFor := func(id string) PaidLaneV1OwnerRef {
		ref := base
		ref.RequestID = id
		return ref
	}
	countOwners := func(t *testing.T) int64 {
		t.Helper()
		var n int64
		require.NoError(t, f.read.Model(&BillingFinalization{}).Where("lane_id_v1=? AND lane_epoch_v1=?", base.LaneID, base.Epoch).Count(&n).Error)
		return n
	}
	assertAbsent := func(t *testing.T, ref PaidLaneV1OwnerRef) {
		t.Helper()
		var n int64
		require.NoError(t, f.read.Model(&BillingFinalization{}).Where("request_id=?", ref.RequestID).Count(&n).Error)
		require.Zero(t, n)
	}
	assertOriginalGrant := func(t *testing.T) {
		t.Helper()
		f.assertState(t, base, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
		var cancellations int64
		require.NoError(t, f.read.Table("public.billing_lane_cancellation_events_v1").Where("lane_id=? AND funding_epoch=?", base.LaneID, base.Epoch).Count(&cancellations).Error)
		require.EqualValues(t, billingLaneV1OwnerCapacity-2, cancellations)
	}
	// 1 settled owner plus 4094 cancelled owners leaves precisely one slot.
	for i := 1; i < billingLaneV1OwnerCapacity-1; i++ {
		ref := refFor(fmt.Sprintf("capacity-cancel-%04d", i))
		err := f.write.Transaction(func(tx *gorm.DB) error {
			_, replayed, err := reserveBillingLaneV1OwnerTx(tx, f.store.cap, ref.binding(), ref.RequestID, ref.Reserved, raw, ref.QuoteDigest, "127.0.0.1")
			if err != nil {
				return err
			}
			if replayed {
				return errors.New("fresh capacity setup owner unexpectedly replayed")
			}
			_, err = cancelBillingLaneV1HeldTx(tx, f.store.cap, ref)
			return err
		})
		require.NoError(t, err, "committed original history item %d", i)
		if i%1024 == 0 {
			t.Logf("committed %d original cancellation histories", i)
		}
	}
	require.EqualValues(t, billingLaneV1OwnerCapacity-1, countOwners(t))
	assertOriginalGrant(t)

	t.Run("reapply_gate_preserves_committed_history", func(t *testing.T) {
		ddl, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", "08-sealed-fresh-owner-gate.sql"))
		require.NoError(t, err)
		for range 2 {
			require.NoError(t, f.write.Exec(string(ddl)).Error)
			require.EqualValues(t, billingLaneV1OwnerCapacity-1, countOwners(t))
			assertOriginalGrant(t)
		}
	})

	t.Run("outer_rollback_does_not_consume_last_slot", func(t *testing.T) {
		ref := refFor("capacity-rolled-back")
		rollback := errors.New("synthetic capacity outer rollback")
		err := f.write.Transaction(func(tx *gorm.DB) error {
			_, replayed, err := reserveBillingLaneV1OwnerTx(tx, f.store.cap, ref.binding(), ref.RequestID, ref.Reserved, raw, ref.QuoteDigest, "127.0.0.1")
			if err != nil {
				return err
			}
			require.False(t, replayed)
			return rollback
		})
		require.ErrorIs(t, err, rollback)
		assertAbsent(t, ref)
		require.EqualValues(t, billingLaneV1OwnerCapacity-1, countOwners(t))
		assertOriginalGrant(t)
	})

	t.Run("deferred_commit_failure_does_not_consume_last_slot", func(t *testing.T) {
		ref := refFor("capacity-commit-rejected")
		require.NoError(t, f.write.Exec(`CREATE FUNCTION public.capacity_fixture_reject_commit() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'synthetic capacity deferred commit rejection' USING ERRCODE='23514'; END $$;
 CREATE CONSTRAINT TRIGGER capacity_fixture_reject_commit AFTER INSERT ON public.billing_finalizations
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.request_id='capacity-commit-rejected') EXECUTE FUNCTION public.capacity_fixture_reject_commit()`).Error)
		receipt, err := f.store.Reserve(ctx, ref, raw, "127.0.0.1")
		require.ErrorContains(t, err, "synthetic capacity deferred commit rejection")
		require.NotErrorIs(t, err, ErrBillingLaneV1GrantFull)
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
		assertAbsent(t, ref)
		require.EqualValues(t, billingLaneV1OwnerCapacity-1, countOwners(t))
		assertOriginalGrant(t)
		require.NoError(t, f.write.Exec("DROP TRIGGER capacity_fixture_reject_commit ON public.billing_finalizations; DROP FUNCTION public.capacity_fixture_reject_commit()").Error)
	})

	t.Run("multirow_insert_cannot_bypass_last_slot", func(t *testing.T) {
		err := f.write.Exec(`INSERT INTO public.billing_finalizations
 SELECT (jsonb_populate_record(NULL::public.billing_finalizations,to_jsonb(o)||jsonb_build_object('request_id',x.request_id,'state','lane_held_v1','actual_quota',0))).*
 FROM public.billing_finalizations o CROSS JOIN (VALUES ('capacity-bulk-a'),('capacity-bulk-b')) x(request_id)
 WHERE o.request_id=?`, base.RequestID).Error
		require.ErrorIs(t, classifyBillingLaneV1OwnerCapacityError(err), ErrBillingLaneV1GrantFull)
		assertAbsent(t, refFor("capacity-bulk-a"))
		assertAbsent(t, refFor("capacity-bulk-b"))
		require.EqualValues(t, billingLaneV1OwnerCapacity-1, countOwners(t))
		assertOriginalGrant(t)
	})

	t.Run("repeatable_read_cannot_supply_stale_capacity", func(t *testing.T) {
		ref := refFor("capacity-stale-snapshot")
		err := f.write.Transaction(func(tx *gorm.DB) error {
			_, _, err := reserveBillingLaneV1OwnerTx(tx, f.store.cap, ref.binding(), ref.RequestID, ref.Reserved, raw, ref.QuoteDigest, "127.0.0.1")
			return err
		}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		require.ErrorContains(t, err, "lane owner capacity requires read committed inventory")
		require.NotErrorIs(t, err, ErrBillingLaneV1GrantFull)
		assertAbsent(t, ref)
		assertOriginalGrant(t)
	})

	t.Run("rls_cannot_hide_retained_owners", func(t *testing.T) {
		ref := refFor("capacity-rls")
		require.NoError(t, f.write.Exec(`ALTER TABLE public.billing_finalizations ENABLE ROW LEVEL SECURITY;
 ALTER TABLE public.billing_finalizations FORCE ROW LEVEL SECURITY;
 CREATE POLICY capacity_fixture_visibility ON public.billing_finalizations USING (request_id='capacity-rls') WITH CHECK (true)`).Error)
		_, err := f.store.Reserve(ctx, ref, raw, "127.0.0.1")
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrBillingLaneV1GrantFull)
		require.NoError(t, f.write.Exec(`ALTER TABLE public.billing_finalizations NO FORCE ROW LEVEL SECURITY;
 ALTER TABLE public.billing_finalizations DISABLE ROW LEVEL SECURITY;
 DROP POLICY capacity_fixture_visibility ON public.billing_finalizations`).Error)
		assertAbsent(t, ref)
		require.EqualValues(t, billingLaneV1OwnerCapacity-1, countOwners(t))
		assertOriginalGrant(t)
	})

	winner := refFor("capacity-rolled-back")
	loser := refFor("capacity-commit-rejected")
	t.Run("concurrent_last_slot_observes_preceding_commit", func(t *testing.T) {
		first, firstConn := laneFenceSeparateStore(t, f.store.cap)
		second, secondConn := laneFenceSeparateStore(t, f.store.cap)
		var firstPID, secondPID int
		require.NoError(t, firstConn.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&firstPID))
		require.NoError(t, secondConn.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&secondPID))
		tx := first.db.WithContext(ctx).Begin()
		require.NoError(t, tx.Error)
		t.Cleanup(func() { _ = tx.Rollback().Error })
		_, replayed, err := reserveBillingLaneV1OwnerTx(tx, f.store.cap, winner.binding(), winner.RequestID, winner.Reserved, raw, winner.QuoteDigest, "127.0.0.1")
		require.NoError(t, err)
		require.False(t, replayed, "the rolled-back ID remains available for a fresh original owner")
		done := make(chan error, 1)
		go func() { _, err := second.Reserve(ctx, loser, raw, "127.0.0.1"); done <- err }()
		require.Eventually(t, func() bool {
			var blocked bool
			return f.read.Raw("SELECT ? = ANY(pg_blocking_pids(?))", firstPID, secondPID).Scan(&blocked).Error == nil && blocked
		}, 800*time.Millisecond, 5*time.Millisecond, "the second INSERT must wait for the first grant owner")
		require.NoError(t, tx.Commit().Error)
		select {
		case err := <-done:
			require.ErrorIs(t, err, ErrBillingLaneV1GrantFull)
		case <-time.After(3 * time.Second):
			t.Fatal("second last-slot contender did not finish")
		}
		require.EqualValues(t, billingLaneV1OwnerCapacity, countOwners(t))
		assertAbsent(t, loser)
		f.assertState(t, winner, "lane_held_v1", 75, 20, 5, 1, 0, 0)
	})

	t.Run("full_history_replays_without_consuming_capacity", func(t *testing.T) {
		for _, ref := range []PaidLaneV1OwnerRef{base, winner, refFor("capacity-cancel-0001")} {
			receipt, err := f.store.Reserve(ctx, ref, raw, "127.0.0.1")
			require.NoError(t, err)
			require.True(t, receipt.Committed)
			require.True(t, receipt.Replayed)
		}
		require.EqualValues(t, billingLaneV1OwnerCapacity, countOwners(t))
		f.assertState(t, winner, "lane_held_v1", 75, 20, 5, 1, 0, 0)
	})

	t.Run("cancellation_releases_money_but_not_history_capacity", func(t *testing.T) {
		_, err := f.store.CancelBeforeDispatch(ctx, winner)
		require.NoError(t, err)
		rejected := refFor("capacity-overflow")
		receipt, err := f.store.Reserve(ctx, rejected, raw, "127.0.0.1")
		require.ErrorIs(t, err, ErrBillingLaneV1GrantFull)
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
		assertAbsent(t, rejected)
		require.EqualValues(t, billingLaneV1OwnerCapacity, countOwners(t))
		f.assertState(t, winner, "lane_refunded_v1", 95, 0, 5, 0, 0, 1)
	})

	t.Run("full_history_can_close_and_return_exact_remainder_once", func(t *testing.T) {
		ddl, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", "17-sealed-used-return.sql"))
		require.NoError(t, err)
		require.NoError(t, f.write.Exec(string(ddl)).Error)
		require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
			_, err := stopBillingLaneV1GrantTx(tx, base.binding())
			return err
		}))
		returnID, fundingID := base.LaneID+"-return", base.LaneID+"-fund"
		_, err = f.store.CloseUsedGrant(ctx, laneV1GrantRefFromOwner(base), returnID, fundingID)
		require.ErrorContains(t, err, "billing_lane_used_returns_v1_sealed", "the shipped close seal remains in force")
		require.NoError(t, f.write.Exec("ALTER TABLE public.billing_lane_used_returns_v1 DROP CONSTRAINT billing_lane_used_returns_v1_sealed").Error)
		for i := range 2 {
			receipt, err := f.store.CloseUsedGrant(ctx, laneV1GrantRefFromOwner(base), returnID, fundingID)
			require.NoError(t, err)
			require.True(t, receipt.Committed)
			require.Equal(t, i > 0, receipt.Replayed)
			require.Equal(t, 95, receipt.ReturnedQuota)
			require.Equal(t, 5, receipt.SpentQuota)
		}
		var user User
		var token Token
		require.NoError(t, f.read.First(&user, base.UserID).Error)
		require.NoError(t, f.read.First(&token, base.TokenID).Error)
		require.Equal(t, 995, user.QuotaPaid)
		require.Equal(t, user.QuotaPaid, user.Quota)
		require.Equal(t, 995, token.RemainQuota)
		require.Equal(t, 7, token.UsedQuota)
		var ledgerRows, returns int64
		require.NoError(t, f.read.Model(&BalanceLedger{}).Where("user_id=?", base.UserID).Count(&ledgerRows).Error)
		require.EqualValues(t, 2, ledgerRows, "one original allocation debit and one exact return credit")
		require.NoError(t, f.read.Table("public.billing_lane_used_returns_v1").Where("lane_id=? AND funding_epoch=?", base.LaneID, base.Epoch).Count(&returns).Error)
		require.EqualValues(t, 1, returns)
		require.EqualValues(t, billingLaneV1OwnerCapacity, countOwners(t), "terminal history is retained after closure")
		var grant billingLaneV1Grant
		require.NoError(t, f.read.Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=?", base.LaneID, base.Epoch).Take(&grant).Error)
		require.True(t, grant.valid())
		require.Equal(t, "drained", grant.Phase)
		require.Equal(t, 95, grant.PaidReturned)
		require.Equal(t, 95, grant.KeyReturned)
		require.Zero(t, grant.Held)
		require.Zero(t, grant.OpenRequests)
	})

	t.Run("closed_full_generation_rotates_without_erasing_lifetime_history", func(t *testing.T) {
		// Reuse the actual 4096 committed owners above. A new epoch creates a
		// new bounded inventory; none of the old owners or receipts disappear.
		laneRotationInstall(t, f.write)
		for _, table := range []string{"rotation_intents", "rotation_fundings"} {
			require.NoError(t, f.write.Exec("ALTER TABLE public.billing_lane_"+table+"_v1 DROP CONSTRAINT billing_lane_"+table+"_v1_sealed").Error)
		}
		p := laneRotationPlan(base)
		_, err := f.store.beginRotation(ctx, p)
		require.NoError(t, err)
		receipt, err := f.lookup.resumeRotation(ctx, p.RotationID)
		require.NoError(t, err)
		require.True(t, receipt.Committed)
		require.EqualValues(t, 2, receipt.Next.Epoch)
		require.EqualValues(t, billingLaneV1OwnerCapacity, countOwners(t))
		next := base
		next.Epoch, next.Generation, next.RequestID = receipt.Next.Epoch, receipt.Next.Generation, "capacity-first-next-generation"
		owner, err := f.store.Reserve(ctx, next, raw, "127.0.0.1")
		require.NoError(t, err)
		require.True(t, owner.Committed)
		require.False(t, owner.Replayed)
		var allOwners int64
		require.NoError(t, f.read.Model(&BillingFinalization{}).Where("lane_id_v1=?", base.LaneID).Count(&allOwners).Error)
		require.EqualValues(t, billingLaneV1OwnerCapacity+1, allOwners)
		require.EqualValues(t, billingLaneV1OwnerCapacity, countOwners(t), "the original generation remains exactly full")
		var user User
		var token Token
		require.NoError(t, f.read.First(&user, base.UserID).Error)
		require.NoError(t, f.read.First(&token, base.TokenID).Error)
		require.Equal(t, 895, user.QuotaPaid)
		require.Equal(t, 895, token.RemainQuota)
		var rows []BalanceLedger
		require.NoError(t, f.read.Where("user_id=?", base.UserID).Order("id").Find(&rows).Error)
		require.Len(t, rows, 3)
		again, err := f.lookup.resumeRotation(ctx, p.RotationID)
		require.NoError(t, err)
		require.True(t, again.Replayed)
		require.Equal(t, receipt.InitialLeaseExpiresAt, again.InitialLeaseExpiresAt)
		var after []BalanceLedger
		require.NoError(t, f.read.Where("user_id=?", base.UserID).Order("id").Find(&after).Error)
		require.Equal(t, rows, after)
	})
}
