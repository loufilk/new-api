package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBillingLaneV1AllocatorRetainsOriginalScopeAndBound(t *testing.T) {
	owner, _, _, _ := laneV1SettlementPureFixture(t)
	grant := laneV1GrantRefFromOwner(owner)
	cap := billingLaneV1LabCapability{isolatedFixture: true}
	transport, err := newPaidLaneV1LoopbackSSETransport(cap, "http://127.0.0.1:1/v1/chat/completions", 1)
	require.NoError(t, err)
	t.Cleanup(transport.client.CloseIdleConnections)
	store := &PaidLaneV1Store{cap: cap}
	for _, tc := range []struct {
		name string
		refs []PaidLaneV1GrantRef
	}{
		{"empty", nil},
		{"over_bound", make([]PaidLaneV1GrantRef, billingLaneV1AllocatorMax+1)},
		{"same_lane_twice", []PaidLaneV1GrantRef{grant, grant}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allocator, err := newPaidLaneV1LoopbackAllocator(store, tc.refs, transport)
			require.Error(t, err)
			require.Nil(t, allocator)
		})
	}
	for _, edit := range []func(*PaidLaneV1GrantRef){
		func(r *PaidLaneV1GrantRef) { r.UserID++ },
		func(r *PaidLaneV1GrantRef) { r.TokenID++ },
		func(r *PaidLaneV1GrantRef) { r.TokenRevision++ },
		func(r *PaidLaneV1GrantRef) { r.UserRevision++ },
		func(r *PaidLaneV1GrantRef) { r.UserAuthVersion++ },
	} {
		other := grant
		other.LaneID += "-other"
		edit(&other)
		allocator, err := newPaidLaneV1LoopbackAllocator(store, []PaidLaneV1GrantRef{grant, other}, transport)
		require.ErrorIs(t, err, errBillingLaneV1Owner)
		require.Nil(t, allocator)
	}
	allocator, err := newPaidLaneV1LoopbackAllocator(&PaidLaneV1Store{}, []PaidLaneV1GrantRef{grant}, transport)
	require.ErrorIs(t, err, errBillingLaneV1Sealed)
	require.Nil(t, allocator)
}

func TestBillingLaneV1AllocatorPostgres(t *testing.T) {
	f := laneCommittedPostgresFixture(t)
	for _, file := range []string{"18-sealed-dispatch-control-fence.sql", "19-sealed-native-sse-evidence.sql"} {
		raw, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", file))
		require.NoError(t, err)
		require.NoError(t, f.write.Exec(string(raw)).Error)
	}
	seed := func(t *testing.T, id string, unresolved bool) (PaidLaneV1OwnerRef, []PaidLaneV1GrantRef, paidlanequote.Quote) {
		t.Helper()
		ref := f.seed(t, id, false)
		_, quote, _, _ := laneV1SettlementPureFixture(t)
		if unresolved {
			require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
				_, _, err := markBillingLaneV1DispatchTx(tx, f.store.cap, ref, quote.OutboundDigest, "127.0.0.1")
				return err
			}))
			require.NoError(t, f.write.Table("public.billing_finalizations").Where("request_id=?", ref.RequestID).Update("state", "lane_unknown_v1").Error)
			require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
				_, err := stopBillingLaneV1GrantTx(tx, ref.binding())
				return err
			}))
		} else {
			_, err := f.store.CancelBeforeDispatch(t.Context(), ref)
			require.NoError(t, err)
		}
		peer := ref.binding()
		peer.LaneID += "-peer"
		require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
			var now int64
			if err := tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
				return err
			}
			_, _, err := fundPaidLaneGrantV1Tx(tx, f.store.cap, peer, peer.LaneID+"-fund", 100, now+3600)
			return err
		}))
		peerRef := laneV1GrantRefFromOwner(ref)
		peerRef.LaneID = peer.LaneID
		quote.OutboundDigest = sha256.Sum256([]byte(laneSSERequest))
		return ref, []PaidLaneV1GrantRef{laneV1GrantRefFromOwner(ref), peerRef}, quote
	}
	assertRoot := func(t *testing.T, ref PaidLaneV1OwnerRef) {
		t.Helper()
		var user User
		var token Token
		require.NoError(t, f.read.First(&user, ref.UserID).Error)
		require.NoError(t, f.read.First(&token, ref.TokenID).Error)
		require.Equal(t, 800, user.QuotaPaid)
		require.Equal(t, 800, user.Quota)
		require.Equal(t, 800, token.RemainQuota)
		require.Equal(t, 7, token.UsedQuota)
		var count int64
		require.NoError(t, f.read.Model(&BalanceLedger{}).Where("user_id=?", ref.UserID).Count(&count).Error)
		require.EqualValues(t, 2, count, "only the two already-committed funding operations touch root money")
	}

	t.Run("stopped_unknown_lane_selects_existing_peer_without_releasing_old_hold", func(t *testing.T) {
		ref, grants, quote := seed(t, "allocator-stopped", true)
		probe := newLaneSSEProbe(t, f.store.cap, false, false, 0, laneSSEFinish+laneSSEUsage+laneSSEDone)
		allocator, err := newPaidLaneV1LoopbackAllocator(f.store, grants, probe.transport)
		require.NoError(t, err)
		receipt, err := allocator.reserveSSE(t.Context(), "allocator-peer-request", quote, []byte(laneSSERequest), 30, "127.0.0.1")
		require.NoError(t, err)
		require.Equal(t, grants[1].LaneID, receipt.Owner.LaneID)
		require.True(t, receipt.Committed)
		_, attempt, err := f.store.PrepareFencedDispatch(t.Context(), receipt.Owner, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		custody, err := attempt.startNativeSSE(t.Context(), []byte(laneSSERequest), probe.transport)
		require.NoError(t, err)
		t.Cleanup(custody.Close)
		observed, err := custody.Observe(t.Context())
		require.NoError(t, err)
		require.Equal(t, 5, observed.Actual)
		settled, err := f.lookup.Settle(t.Context(), receipt.Owner)
		require.NoError(t, err)
		require.Equal(t, "lane_settled_v1", settled.State)
		require.EqualValues(t, 1, probe.requests.Load())
		var original billingLaneV1Grant
		require.NoError(t, f.read.Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=1", ref.LaneID).Take(&original).Error)
		require.Equal(t, "stopped", original.Phase)
		require.Equal(t, 20, original.Held)
		require.Equal(t, 1, original.OpenRequests)
		require.Zero(t, original.PaidReturned)
		again, err := allocator.reserveSSE(t.Context(), receipt.Owner.RequestID, quote, []byte(laneSSERequest), 30, "127.0.0.1")
		require.NoError(t, err)
		require.True(t, again.Replayed)
		require.Equal(t, receipt.Owner, again.Owner)
		require.Equal(t, "lane_settled_v1", again.State)
		assertRoot(t, ref)
	})

	t.Run("unknown_reserve_commit_keeps_original_lane_even_when_order_changes", func(t *testing.T) {
		ref, grants, quote := seed(t, "allocator-ack", false)
		probe := newLaneSSEProbe(t, f.store.cap, false, false, 0, laneSSEFinish+laneSSEUsage+laneSSEDone)
		allocator, err := newPaidLaneV1LoopbackAllocator(f.store, grants, probe.transport)
		require.NoError(t, err)
		hits := laneRotationLoseStageACK(t, f, "billing_finalizations")
		receipt, err := allocator.reserveSSE(t.Context(), "allocator-ack-request", quote, []byte(laneSSERequest), 30, "127.0.0.1")
		require.ErrorIs(t, err, errLaneFixtureCommitACK)
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
		require.True(t, f.pool.lastCommitApplied)
		require.Equal(t, 1, *hits)
		var owner billingLaneV1Owner
		require.NoError(t, f.read.Table("public.billing_finalizations").Where("request_id='allocator-ack-request'").Take(&owner).Error)
		require.Equal(t, ref.LaneID, owner.LaneID)
		require.Equal(t, "lane_held_v1", owner.State)
		require.Equal(t, 30, owner.SourceHeld)
		restarted, err := newPaidLaneV1LoopbackAllocator(f.lookup, []PaidLaneV1GrantRef{grants[1], grants[0]}, probe.transport)
		require.NoError(t, err)
		again, err := restarted.reserveSSE(t.Context(), owner.RequestID, quote, []byte(laneSSERequest), 30, "127.0.0.1")
		require.NoError(t, err)
		require.True(t, again.Replayed)
		require.Equal(t, ref.LaneID, again.Owner.LaneID)
		var peer billingLaneV1Grant
		require.NoError(t, f.read.Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=1", grants[1].LaneID).Take(&peer).Error)
		require.Zero(t, peer.Held)
		require.Equal(t, 100, peer.PaidAvailable)
		require.Zero(t, probe.requests.Load(), "unknown reserve acknowledgement never creates dispatch authority")
		assertRoot(t, ref)
	})

	t.Run("reserve_failure_does_not_retry_on_another_lane", func(t *testing.T) {
		ref, grants, quote := seed(t, "allocator-reject", false)
		probe := newLaneSSEProbe(t, f.store.cap, false, false, 0, laneSSEFinish+laneSSEUsage+laneSSEDone)
		allocator, err := newPaidLaneV1LoopbackAllocator(f.store, grants, probe.transport)
		require.NoError(t, err)
		require.NoError(t, f.write.Exec(`CREATE SEQUENCE public.allocator_fixture_attempts;
 CREATE FUNCTION public.allocator_fixture_reject_owner() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN PERFORM nextval('public.allocator_fixture_attempts');
 RAISE EXCEPTION 'synthetic allocator owner rejected' USING ERRCODE='23514'; END $$;
 CREATE TRIGGER allocator_fixture_reject_owner BEFORE INSERT ON public.billing_finalizations FOR EACH ROW
 WHEN (NEW.request_id='allocator-rejected-request') EXECUTE FUNCTION public.allocator_fixture_reject_owner()`).Error)
		t.Cleanup(func() {
			require.NoError(t, f.write.Exec("DROP TRIGGER allocator_fixture_reject_owner ON public.billing_finalizations; DROP FUNCTION public.allocator_fixture_reject_owner(); DROP SEQUENCE public.allocator_fixture_attempts").Error)
		})
		receipt, err := allocator.reserveSSE(t.Context(), "allocator-rejected-request", quote, []byte(laneSSERequest), 30, "127.0.0.1")
		require.ErrorContains(t, err, "synthetic allocator owner rejected")
		require.Equal(t, PaidLaneV1Receipt{}, receipt)
		var attempts struct {
			LastValue int64 `gorm:"column:last_value"`
			IsCalled  bool  `gorm:"column:is_called"`
		}
		require.NoError(t, f.read.Raw("SELECT last_value,is_called FROM public.allocator_fixture_attempts").Scan(&attempts).Error)
		require.True(t, attempts.IsCalled)
		require.EqualValues(t, 1, attempts.LastValue, "nontransactional sequence records every real INSERT attempt, including failed peer retries")
		var count int64
		require.NoError(t, f.read.Table("public.billing_finalizations").Where("request_id='allocator-rejected-request'").Count(&count).Error)
		require.Zero(t, count)
		for _, grant := range grants {
			var current billingLaneV1Grant
			require.NoError(t, f.read.Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=1", grant.LaneID).Take(&current).Error)
			require.Zero(t, current.Held)
			require.Equal(t, 100, current.PaidAvailable)
		}
		require.Zero(t, probe.requests.Load())
		assertRoot(t, ref)
	})

	t.Run("opposite_candidates_race_one_original_id_and_one_native_dispatch", func(t *testing.T) {
		ref, grants, quote := seed(t, "allocator-race", false)
		probe := newLaneSSEProbe(t, f.store.cap, false, false, 0, laneSSEFinish+laneSSEUsage+laneSSEDone)
		first, firstConn := laneFenceSeparateStore(t, f.store.cap)
		second, secondConn := laneFenceSeparateStore(t, f.store.cap)
		left, err := newPaidLaneV1LoopbackAllocator(first, grants, probe.transport)
		require.NoError(t, err)
		right, err := newPaidLaneV1LoopbackAllocator(second, []PaidLaneV1GrantRef{grants[1], grants[0]}, probe.transport)
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		var pids [2]int
		for i, conn := range []*sql.Conn{firstConn, secondConn} {
			_, err := conn.ExecContext(ctx, "SET lock_timeout='5s'")
			require.NoError(t, err)
			require.NoError(t, conn.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pids[i]))
		}
		// Both actual INSERTs reach this barrier after their own absence read
		// and opposite candidate selection. Database global uniqueness then
		// decides the original owner after the barrier is released.
		require.NoError(t, f.write.Exec(`CREATE FUNCTION public.allocator_fixture_original_race() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN PERFORM pg_advisory_xact_lock(35551077802::bigint); RETURN NEW; END $$;
 CREATE TRIGGER allocator_fixture_original_race BEFORE INSERT ON public.billing_finalizations FOR EACH ROW
 WHEN (NEW.request_id='allocator-shared-original') EXECUTE FUNCTION public.allocator_fixture_original_race()`).Error)
		blocker := f.read.WithContext(ctx).Begin()
		require.NoError(t, blocker.Error)
		require.NoError(t, blocker.Exec("SELECT pg_advisory_xact_lock(35551077802::bigint)").Error)
		type result struct {
			receipt PaidLaneV1Receipt
			err     error
		}
		done := make(chan result, 2)
		var workers sync.WaitGroup
		t.Cleanup(func() {
			cancel()
			_ = blocker.Rollback().Error
			workers.Wait()
			require.NoError(t, f.write.Exec("DROP TRIGGER allocator_fixture_original_race ON public.billing_finalizations; DROP FUNCTION public.allocator_fixture_original_race()").Error)
		})
		for _, allocator := range []*paidLaneV1LoopbackAllocator{left, right} {
			workers.Go(func() {
				r, err := allocator.reserveSSE(ctx, "allocator-shared-original", quote, []byte(laneSSERequest), 30, "127.0.0.1")
				done <- result{r, err}
			})
		}
		require.Eventually(t, func() bool {
			var waiting int64
			return f.write.Raw("SELECT count(*) FROM pg_stat_activity WHERE pid IN (?,?) AND wait_event_type='Lock' AND wait_event='advisory'", pids[0], pids[1]).Scan(&waiting).Error == nil && waiting == 2
		}, time.Second, 5*time.Millisecond)
		t.Logf("allocator opposite candidates original_id=allocator-shared-original backend_pids=%d,%d both_before_insert_wait=true", pids[0], pids[1])
		require.NoError(t, blocker.Rollback().Error)
		workers.Wait()
		a, b := <-done, <-done
		if a.err != nil {
			a, b = b, a
		}
		require.NoError(t, a.err)
		require.True(t, a.receipt.Committed)
		require.False(t, a.receipt.Replayed)
		require.ErrorIs(t, b.err, errBillingLaneV1Owner)
		require.Equal(t, PaidLaneV1Receipt{}, b.receipt)
		var count int64
		require.NoError(t, f.read.Table("public.billing_finalizations").Where("request_id='allocator-shared-original'").Count(&count).Error)
		require.EqualValues(t, 1, count)
		var totals struct{ Held, PaidAvailable, OpenRequests int }
		require.NoError(t, f.read.Raw("SELECT sum(held)::bigint AS held,sum(paid_available)::bigint AS paid_available,sum(open_requests)::bigint AS open_requests FROM public.billing_lane_grants_v1 WHERE user_id=?", ref.UserID).Scan(&totals).Error)
		require.Equal(t, 30, totals.Held)
		require.Equal(t, 170, totals.PaidAvailable)
		require.Equal(t, 1, totals.OpenRequests)
		for _, allocator := range []*paidLaneV1LoopbackAllocator{left, right} {
			again, err := allocator.reserveSSE(ctx, a.receipt.Owner.RequestID, quote, []byte(laneSSERequest), 30, "127.0.0.1")
			require.NoError(t, err)
			require.True(t, again.Replayed)
			require.Equal(t, a.receipt.Owner, again.Owner)
		}
		_, attempt, err := first.PrepareFencedDispatch(ctx, a.receipt.Owner, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		custody, err := attempt.startNativeSSE(ctx, []byte(laneSSERequest), probe.transport)
		require.NoError(t, err)
		t.Cleanup(custody.Close)
		_, err = custody.Observe(ctx)
		require.NoError(t, err)
		_, err = second.Settle(ctx, a.receipt.Owner)
		require.NoError(t, err)
		_, duplicate, err := second.PrepareFencedDispatch(ctx, a.receipt.Owner, quote.OutboundDigest, "127.0.0.1")
		require.ErrorIs(t, err, errBillingLaneV1Owner)
		require.Nil(t, duplicate)
		require.EqualValues(t, 1, probe.requests.Load())
		require.EqualValues(t, 1, probe.complete.Load())
		assertRoot(t, ref)
	})
}
