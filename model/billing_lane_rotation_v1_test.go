package model

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func laneRotationPlan(ref PaidLaneV1OwnerRef) billingLaneV1RotationIntent {
	return billingLaneV1RotationIntent{RotationID: ref.LaneID + "-rotation", Binding: ref.binding(),
		OriginalFundingTransferID: ref.LaneID + "-fund", ReturnID: ref.LaneID + "-return",
		NextTransferID: ref.LaneID + "-next", NextAmount: 100, LeaseSeconds: 3600}
}

func laneRotationInstall(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, file := range []string{"17-sealed-used-return.sql", "18-sealed-dispatch-control-fence.sql", "19-sealed-native-sse-evidence.sql", "20-sealed-rotation-intent.sql"} {
		raw, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", file))
		require.NoError(t, err)
		require.NoError(t, db.Exec(string(raw)).Error)
	}
}

// Change only the result of the real outer COMMIT whose Create wrote this
// exact stage. Earlier independent progress transactions remain ordinary.
func laneRotationLoseStageACK(t *testing.T, f laneCommittedPGFixture, table string) *int {
	t.Helper()
	hits := new(int)
	name := "fixture:rotation_ack:" + table
	require.NoError(t, f.write.Callback().Create().After("gorm:create").Register(name, func(tx *gorm.DB) {
		if tx.Error != nil || strings.TrimPrefix(tx.Statement.Table, "public.") != table {
			return
		}
		outer, ok := tx.Statement.ConnPool.(*laneCommitFaultTx)
		if !ok {
			tx.AddError(fmt.Errorf("rotation fixture did not reach its real outer transaction"))
			return
		}
		(*hits)++
		outer.mode = "lose_ack_after_commit"
	}))
	t.Cleanup(func() { require.NoError(t, f.write.Callback().Create().Remove(name)) })
	return hits
}

func TestBillingLaneV1RotationIntentIsClosedAndBounded(t *testing.T) {
	ref, _, _, _ := laneV1SettlementPureFixture(t)
	plan := laneRotationPlan(ref)
	signature, err := plan.signature()
	require.NoError(t, err)
	require.Len(t, signature, 64)
	for _, tc := range []struct {
		name string
		edit func(*billingLaneV1RotationIntent)
	}{
		{"epoch_overflow", func(p *billingLaneV1RotationIntent) { p.Binding.Epoch = math.MaxInt64 }},
		{"generation_overflow", func(p *billingLaneV1RotationIntent) { p.Binding.Generation = math.MaxInt64 }},
		{"invalid_operation", func(p *billingLaneV1RotationIntent) { p.NextTransferID = "invalid id" }},
		{"reused_funding_id", func(p *billingLaneV1RotationIntent) { p.NextTransferID = p.OriginalFundingTransferID }},
		{"unbounded_quota", func(p *billingLaneV1RotationIntent) { p.NextAmount = math.MaxInt32 + 1 }},
		{"nonpositive_quota", func(p *billingLaneV1RotationIntent) { p.NextAmount = 0 }},
		{"nonpositive_lease", func(p *billingLaneV1RotationIntent) { p.LeaseSeconds = 0 }},
		{"unbounded_lease", func(p *billingLaneV1RotationIntent) { p.LeaseSeconds = 86401 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := plan
			tc.edit(&bad)
			_, err := bad.signature()
			require.Error(t, err)
		})
	}
	for _, store := range []*PaidLaneV1Store{nil, {}, {cap: billingLaneV1LabCapability{isolatedFixture: true}}} {
		fresh, err := store.beginRotation(t.Context(), plan)
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.False(t, fresh)
		receipt, err := store.resumeRotation(t.Context(), plan.RotationID)
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.Equal(t, paidLaneV1RotationReceipt{}, receipt)
	}
}

func TestBillingLaneV1RotationRecoveryPostgres(t *testing.T) {
	f := laneCommittedPostgresFixtureFor(t, 2*time.Minute)
	old := f.seed(t, "rotation-upgrade", true)
	_, err := f.store.Settle(t.Context(), old)
	require.NoError(t, err)
	for range 2 {
		laneRotationInstall(t, f.write)
		f.assertState(t, old, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
	}
	plan := laneRotationPlan(old)
	fresh, err := f.store.beginRotation(t.Context(), plan)
	require.ErrorContains(t, err, "billing_lane_rotation_intents_v1_sealed")
	require.False(t, fresh)
	var phase string
	require.NoError(t, f.read.Table("public.billing_lane_grants_v1").Select("phase").Where("lane_id=? AND funding_epoch=1", old.LaneID).Scan(&phase).Error)
	require.Equal(t, "open", phase, "rejected intent rolls back its preceding stop")
	for _, table := range []string{"rotation_intents", "rotation_fundings", "used_returns", "returns"} {
		require.NoError(t, f.write.Exec("ALTER TABLE public.billing_lane_"+table+"_v1 DROP CONSTRAINT billing_lane_"+table+"_v1_sealed").Error)
	}

	// A coherent retained source history, root ledger, original finite Key and
	// exactly one next funding must agree. No counter projection is implied.
	assertRotated := func(t *testing.T, ref PaidLaneV1OwnerRef, receipt paidLaneV1RotationReceipt, spent int) {
		t.Helper()
		require.True(t, receipt.Committed)
		require.Equal(t, ref.Epoch+1, receipt.Next.Epoch)
		require.Equal(t, ref.Generation+1, receipt.Next.Generation)
		require.Equal(t, ref.TokenID, receipt.Next.TokenID)
		var user User
		var token Token
		require.NoError(t, f.read.First(&user, ref.UserID).Error)
		require.NoError(t, f.read.First(&token, ref.TokenID).Error)
		require.Equal(t, 900-spent, user.QuotaPaid)
		require.Equal(t, user.QuotaPaid, user.Quota)
		require.Equal(t, user.QuotaPaid, token.RemainQuota)
		require.Equal(t, 7, token.UsedQuota)
		var grants []billingLaneV1Grant
		require.NoError(t, f.read.Table("public.billing_lane_grants_v1").Where("lane_id=?", ref.LaneID).Order("funding_epoch").Find(&grants).Error)
		require.Len(t, grants, 2)
		require.True(t, grants[0].valid())
		require.Equal(t, "drained", grants[0].Phase)
		require.Equal(t, spent, grants[0].Spent)
		require.Equal(t, 100-spent, grants[0].PaidReturned)
		require.True(t, grants[1].valid())
		require.Equal(t, "open", grants[1].Phase)
		require.Equal(t, 100, grants[1].PaidAvailable)
		require.Equal(t, receipt.InitialLeaseExpiresAt, grants[1].LeaseExpiresAt)
		for table, want := range map[string]int64{"transfers": 2, "used_returns": 1, "rotation_intents": 1, "rotation_fundings": 1} {
			var count int64
			require.NoError(t, f.read.Table("public.billing_lane_"+table+"_v1").Where("lane_id=?", ref.LaneID).Count(&count).Error)
			require.Equal(t, want, count, table)
		}
		var ledger []BalanceLedger
		require.NoError(t, f.read.Where("user_id=?", ref.UserID).Order("id").Find(&ledger).Error)
		require.Len(t, ledger, 3)
		require.Equal(t, []int{-100, 100 - spent, -100}, []int{ledger[0].Delta, ledger[1].Delta, ledger[2].Delta})
	}

	t.Run("immutable_intent_and_exact_replay", func(t *testing.T) {
		fresh, err := f.store.beginRotation(t.Context(), plan)
		require.NoError(t, err)
		require.True(t, fresh)
		fresh, err = f.lookup.beginRotation(t.Context(), plan)
		require.NoError(t, err)
		require.False(t, fresh)
		for _, edit := range []func(*billingLaneV1RotationIntent){
			func(p *billingLaneV1RotationIntent) { p.NextAmount++ },
			func(p *billingLaneV1RotationIntent) { p.LeaseSeconds++ },
			func(p *billingLaneV1RotationIntent) { p.NextTransferID += "-other" },
			func(p *billingLaneV1RotationIntent) { p.ReturnID += "-other" },
			func(p *billingLaneV1RotationIntent) { p.Binding.TokenRevision++ },
		} {
			bad := plan
			edit(&bad)
			fresh, err := f.store.beginRotation(t.Context(), bad)
			require.Error(t, err)
			require.False(t, fresh)
		}
		other := plan
		other.RotationID += "-other"
		_, err = f.store.beginRotation(t.Context(), other)
		require.Error(t, err, "one immutable original cohort cannot acquire a second plan")
		require.Error(t, f.write.Exec("UPDATE public.billing_lane_rotation_intents_v1 SET lease_seconds=1 WHERE rotation_id=?", plan.RotationID).Error)
		require.Error(t, f.write.Exec("DELETE FROM public.billing_lane_rotation_intents_v1 WHERE rotation_id=?", plan.RotationID).Error)
		receipt, err := f.lookup.resumeRotation(t.Context(), plan.RotationID)
		require.NoError(t, err)
		require.False(t, receipt.Replayed)
		assertRotated(t, old, receipt, 5)
		var ledger []BalanceLedger
		require.NoError(t, f.read.Where("user_id=?", old.UserID).Order("id").Find(&ledger).Error)
		again, err := f.store.resumeRotation(t.Context(), plan.RotationID)
		require.NoError(t, err)
		require.True(t, again.Replayed)
		require.Equal(t, receipt.InitialLeaseExpiresAt, again.InitialLeaseExpiresAt)
		assertRotated(t, old, again, 5)
		var after []BalanceLedger
		require.NoError(t, f.read.Where("user_id=?", old.UserID).Order("id").Find(&after).Error)
		require.Equal(t, ledger, after, "reconstruction from immutable intent must not write money again")
	})

	for _, stage := range []string{"intent", "return", "fund"} {
		t.Run("lost_ack_at_"+stage, func(t *testing.T) {
			ref := f.seed(t, "rotation-ack-"+stage, true)
			p := laneRotationPlan(ref)
			table := "billing_lane_rotation_intents_v1"
			if stage != "intent" {
				_, err := f.store.beginRotation(t.Context(), p)
				require.NoError(t, err)
				table = "billing_lane_used_returns_v1"
			}
			if stage == "fund" {
				table = "billing_lane_rotation_fundings_v1"
			}
			hits := laneRotationLoseStageACK(t, f, table)
			var receipt paidLaneV1RotationReceipt
			var err error
			if stage == "intent" {
				fresh, err = f.store.beginRotation(t.Context(), p)
				require.False(t, fresh)
			} else {
				receipt, err = f.store.resumeRotation(t.Context(), p.RotationID)
			}
			require.ErrorIs(t, err, errLaneFixtureCommitACK)
			require.Equal(t, 1, *hits)
			require.True(t, f.pool.lastCommitApplied)
			require.Equal(t, paidLaneV1RotationReceipt{}, receipt, "ambiguous progress never fabricates an externally usable receipt")
			var stored billingLaneV1RotationIntent
			require.NoError(t, f.read.Table("public.billing_lane_rotation_intents_v1").Where("rotation_id=?", p.RotationID).Take(&stored).Error)
			require.Equal(t, p.NextTransferID, stored.NextTransferID)
			var completion billingLaneV1RotationFunding
			find := f.read.Table("public.billing_lane_rotation_fundings_v1").Where("rotation_id=?", p.RotationID).Take(&completion).Error
			if stage == "fund" {
				require.NoError(t, find)
			} else {
				require.ErrorIs(t, find, gorm.ErrRecordNotFound)
			}
			// A different pinned connection reconstructs only this durable intent.
			again, err := f.lookup.resumeRotation(t.Context(), p.RotationID)
			require.NoError(t, err)
			require.Equal(t, stage == "fund", again.Replayed)
			if stage == "fund" {
				require.Equal(t, completion.InitialLeaseExpiresAt, again.InitialLeaseExpiresAt)
			}
			assertRotated(t, ref, again, 5)
		})
	}

	t.Run("unknown_blocks_rotation_while_known_owners_recover", func(t *testing.T) {
		ref := f.seed(t, "rotation-pending", false)
		original, err := f.lookup.Lookup(t.Context(), ref)
		require.NoError(t, err)
		_, quote, _, _ := laneV1SettlementPureFixture(t)
		observed, unknown := ref, ref
		observed.RequestID, unknown.RequestID = "rotation-pending-observed", "rotation-pending-unknown"
		for _, next := range []PaidLaneV1OwnerRef{observed, unknown} {
			_, err := f.store.Reserve(t.Context(), next, original.Quote, "127.0.0.1")
			require.NoError(t, err)
			require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
				_, _, err := markBillingLaneV1DispatchTx(tx, f.store.cap, next, quote.OutboundDigest, "127.0.0.1")
				return err
			}))
		}
		require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
			_, err := observeBillingLaneV1TerminalUsageTx(tx, f.store.cap, observed, billingLaneV1TerminalUsageProof{
				OutboundDigest: quote.OutboundDigest, TerminalResponseDigest: sha256.Sum256([]byte("rotation-known-terminal")), PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3})
			return err
		}))
		require.NoError(t, f.write.Table("public.billing_finalizations").Where("request_id=?", unknown.RequestID).Update("state", "lane_unknown_v1").Error)
		p := laneRotationPlan(ref)
		_, err = f.store.beginRotation(t.Context(), p)
		require.NoError(t, err)
		for range 2 {
			receipt, err := f.lookup.resumeRotation(t.Context(), p.RotationID)
			require.ErrorIs(t, err, errBillingLaneV1RotationPending)
			require.Equal(t, paidLaneV1RotationReceipt{}, receipt)
		}
		for owner, state := range map[PaidLaneV1OwnerRef]string{ref: "lane_refunded_v1", observed: "lane_settled_v1", unknown: "lane_unknown_v1"} {
			current, err := f.lookup.Lookup(t.Context(), owner)
			require.NoError(t, err)
			require.Equal(t, state, current.State)
		}
		f.assertState(t, unknown, "lane_unknown_v1", 75, 20, 5, 1, 0, 0)
		for _, table := range []string{"used_returns", "returns", "rotation_fundings"} {
			var count int64
			require.NoError(t, f.read.Table("public.billing_lane_"+table+"_v1").Where("lane_id=?", ref.LaneID).Count(&count).Error)
			require.Zero(t, count, table)
		}
	})

	t.Run("deferred_next_funding_failure_rolls_back_only_that_stage", func(t *testing.T) {
		ref := f.seed(t, "rotation-reject-fund", true)
		p := laneRotationPlan(ref)
		_, err := f.store.beginRotation(t.Context(), p)
		require.NoError(t, err)
		require.NoError(t, f.write.Exec(`CREATE FUNCTION public.rotation_fixture_reject_completion() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'synthetic rotation completion rejected' USING ERRCODE='23514'; END $$;
 CREATE CONSTRAINT TRIGGER rotation_fixture_reject_completion AFTER INSERT ON public.billing_lane_rotation_fundings_v1
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.rotation_fixture_reject_completion()`).Error)
		t.Cleanup(func() {
			require.NoError(t, f.write.Exec("DROP TRIGGER IF EXISTS rotation_fixture_reject_completion ON public.billing_lane_rotation_fundings_v1; DROP FUNCTION IF EXISTS public.rotation_fixture_reject_completion()").Error)
		})
		receipt, err := f.store.resumeRotation(t.Context(), p.RotationID)
		require.ErrorContains(t, err, "synthetic rotation completion rejected")
		require.Equal(t, paidLaneV1RotationReceipt{}, receipt)
		var user User
		var token Token
		require.NoError(t, f.read.First(&user, ref.UserID).Error)
		require.NoError(t, f.read.First(&token, ref.TokenID).Error)
		require.Equal(t, 995, user.QuotaPaid)
		require.Equal(t, 995, token.RemainQuota)
		var count int64
		require.NoError(t, f.read.Table("public.billing_lane_used_returns_v1").Where("return_id=?", p.ReturnID).Count(&count).Error)
		require.EqualValues(t, 1, count, "the prior original closure really committed")
		require.NoError(t, f.read.Table("public.billing_lane_transfers_v1").Where("transfer_id=?", p.NextTransferID).Count(&count).Error)
		require.Zero(t, count)
		require.NoError(t, f.read.Model(&BalanceLedger{}).Where("user_id=?", ref.UserID).Count(&count).Error)
		require.EqualValues(t, 2, count, "rejected next funding leaves no ledger, root or finite-Key debit")
		require.NoError(t, f.write.Exec("DROP TRIGGER rotation_fixture_reject_completion ON public.billing_lane_rotation_fundings_v1; DROP FUNCTION public.rotation_fixture_reject_completion()").Error)
		again, err := f.lookup.resumeRotation(t.Context(), p.RotationID)
		require.NoError(t, err)
		assertRotated(t, ref, again, 5)
	})

	t.Run("lease_replay_never_renews_and_expired_unused_grant_rotates", func(t *testing.T) {
		ref := f.seed(t, "rotation-expiry", true)
		p := laneRotationPlan(ref)
		p.LeaseSeconds = 2
		_, err := f.store.beginRotation(t.Context(), p)
		require.NoError(t, err)
		first, err := f.store.resumeRotation(t.Context(), p.RotationID)
		require.NoError(t, err)
		assertRotated(t, ref, first, 5)
		require.Eventually(t, func() bool {
			var expired bool
			return f.read.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint >= ?", first.InitialLeaseExpiresAt).Scan(&expired).Error == nil && expired
		}, 4*time.Second, 25*time.Millisecond)
		again, err := f.lookup.resumeRotation(t.Context(), p.RotationID)
		require.NoError(t, err)
		require.True(t, again.Replayed)
		require.Equal(t, first.InitialLeaseExpiresAt, again.InitialLeaseExpiresAt)
		original, err := f.lookup.Lookup(t.Context(), ref)
		require.NoError(t, err)
		nextOwner := ref
		nextOwner.Epoch, nextOwner.Generation, nextOwner.RequestID = first.Next.Epoch, first.Next.Generation, "rotation-expired-owner"
		_, err = f.store.Reserve(t.Context(), nextOwner, original.Quote, "127.0.0.1")
		require.Error(t, err)
		nextPlan := billingLaneV1RotationIntent{RotationID: "rotation-expiry-second", Binding: first.Next.binding(),
			OriginalFundingTransferID: first.FundingTransferID, ReturnID: "rotation-expiry-next-return", NextTransferID: "rotation-expiry-third-fund", NextAmount: 100, LeaseSeconds: 3600}
		_, err = f.store.beginRotation(t.Context(), nextPlan)
		require.NoError(t, err)
		third, err := f.lookup.resumeRotation(t.Context(), nextPlan.RotationID)
		require.NoError(t, err)
		require.EqualValues(t, 3, third.Next.Epoch)
		var unused billingLaneV1Return
		require.NoError(t, f.read.Table("public.billing_lane_returns_v1").Where("return_id=?", nextPlan.ReturnID).Take(&unused).Error)
		require.Equal(t, 100, unused.Amount)
		var user User
		require.NoError(t, f.read.First(&user, ref.UserID).Error)
		require.Equal(t, 895, user.QuotaPaid)
		var count int64
		require.NoError(t, f.read.Model(&BillingFinalization{}).Where("request_id=?", nextOwner.RequestID).Count(&count).Error)
		require.Zero(t, count)
		oldReplay, err := f.store.resumeRotation(t.Context(), p.RotationID)
		require.NoError(t, err, "a later generation must not invalidate exact historical rotation replay")
		require.True(t, oldReplay.Replayed)
		require.Equal(t, first.Next, oldReplay.Next)
		require.Equal(t, first.InitialLeaseExpiresAt, oldReplay.InitialLeaseExpiresAt)
		require.NoError(t, f.read.First(&user, ref.UserID).Error)
		require.Equal(t, 895, user.QuotaPaid, "old replay cannot fund, return or renew again")
	})

	t.Run("revoked_original_key_recovers_debt_but_cannot_fund_next", func(t *testing.T) {
		ref := f.seed(t, "rotation-revoked", true)
		p := laneRotationPlan(ref)
		_, err := f.store.beginRotation(t.Context(), p)
		require.NoError(t, err)
		require.NoError(t, f.write.Model(&Token{}).Where("id=?", ref.TokenID).
			Updates(map[string]any{"status": common.TokenStatusDisabled, "cache_revision": 2}).Error)
		receipt, err := f.lookup.resumeRotation(t.Context(), p.RotationID)
		require.Error(t, err)
		require.Equal(t, paidLaneV1RotationReceipt{}, receipt)
		original, err := f.lookup.Lookup(t.Context(), ref)
		require.NoError(t, err)
		require.Equal(t, "lane_settled_v1", original.State)
		var user User
		var token Token
		require.NoError(t, f.read.First(&user, ref.UserID).Error)
		require.NoError(t, f.read.First(&token, ref.TokenID).Error)
		require.Equal(t, 995, user.QuotaPaid)
		require.Equal(t, 995, token.RemainQuota)
		require.EqualValues(t, 2, token.CacheRevision)
		var count int64
		require.NoError(t, f.read.Table("public.billing_lane_transfers_v1").Where("transfer_id=?", p.NextTransferID).Count(&count).Error)
		require.Zero(t, count)
	})

	t.Run("rls_cannot_hide_pending_original_history", func(t *testing.T) {
		ref := f.seed(t, "rotation-rls", false)
		p := laneRotationPlan(ref)
		_, err := f.store.beginRotation(t.Context(), p)
		require.NoError(t, err)
		require.NoError(t, f.write.Exec(`ALTER TABLE public.billing_finalizations ENABLE ROW LEVEL SECURITY;
 ALTER TABLE public.billing_finalizations FORCE ROW LEVEL SECURITY;
 CREATE POLICY rotation_fixture_hidden ON public.billing_finalizations USING (false) WITH CHECK (true)`).Error)
		t.Cleanup(func() {
			require.NoError(t, f.write.Exec(`ALTER TABLE public.billing_finalizations NO FORCE ROW LEVEL SECURITY;
 ALTER TABLE public.billing_finalizations DISABLE ROW LEVEL SECURITY;
 DROP POLICY IF EXISTS rotation_fixture_hidden ON public.billing_finalizations`).Error)
		})
		receipt, err := f.lookup.resumeRotation(t.Context(), p.RotationID)
		require.Error(t, err)
		require.Equal(t, paidLaneV1RotationReceipt{}, receipt)
		require.NoError(t, f.write.Exec(`ALTER TABLE public.billing_finalizations NO FORCE ROW LEVEL SECURITY;
 ALTER TABLE public.billing_finalizations DISABLE ROW LEVEL SECURITY;
 DROP POLICY rotation_fixture_hidden ON public.billing_finalizations`).Error)
		f.assertState(t, ref, "lane_held_v1", 80, 20, 0, 1, 0, 0)
		var count int64
		require.NoError(t, f.read.Table("public.billing_lane_used_returns_v1").Where("return_id=?", p.ReturnID).Count(&count).Error)
		require.Zero(t, count)
	})

	t.Run("concurrent_recovery_commits_one_exact_next_funding", func(t *testing.T) {
		ref := f.seed(t, "rotation-race", true)
		_, err := f.store.Settle(t.Context(), ref)
		require.NoError(t, err)
		p := laneRotationPlan(ref)
		_, err = f.store.beginRotation(t.Context(), p)
		require.NoError(t, err)
		first, firstConn := laneFenceSeparateStore(t, f.store.cap)
		second, secondConn := laneFenceSeparateStore(t, f.store.cap)
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		var pids [2]int
		for i, conn := range []*sql.Conn{firstConn, secondConn} {
			_, err := conn.ExecContext(ctx, "SET lock_timeout='5s'")
			require.NoError(t, err)
			require.NoError(t, conn.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pids[i]))
		}
		blocker := f.read.WithContext(ctx).Begin()
		require.NoError(t, blocker.Error)
		require.NoError(t, blocker.Exec("SELECT id FROM public.users WHERE id=? FOR UPDATE", ref.UserID).Error)
		type result struct {
			receipt paidLaneV1RotationReceipt
			err     error
		}
		done := make(chan result, 2)
		var workers sync.WaitGroup
		t.Cleanup(func() { cancel(); _ = blocker.Rollback().Error; workers.Wait() })
		for _, store := range []*PaidLaneV1Store{first, second} {
			workers.Go(func() { r, err := store.resumeRotation(ctx, p.RotationID); done <- result{r, err} })
		}
		require.Eventually(t, func() bool {
			var count int64
			return f.write.Raw("SELECT count(*) FROM pg_stat_activity WHERE pid IN (?,?) AND wait_event_type='Lock'", pids[0], pids[1]).Scan(&count).Error == nil && count == 2
		}, time.Second, 5*time.Millisecond, "both actual backend contenders must wait before the root row is released")
		t.Logf("rotation competing backend PIDs %d and %d both observed in Lock wait", pids[0], pids[1])
		require.NoError(t, blocker.Rollback().Error)
		workers.Wait()
		a, b := <-done, <-done
		require.NoError(t, a.err)
		require.NoError(t, b.err)
		require.NotEqual(t, a.receipt.Replayed, b.receipt.Replayed)
		require.Equal(t, a.receipt.InitialLeaseExpiresAt, b.receipt.InitialLeaseExpiresAt)
		assertRotated(t, ref, a.receipt, 5)
	})

	t.Run("process_death_after_immutable_intent_resumes_original_sse_once", func(t *testing.T) {
		probe := newLaneSSEProbe(t, f.store.cap, false, false, 0, laneSSEFinish+laneSSEUsage+laneSSEDone)
		ref, quote := laneSSEAdmit(t, f, probe, "rotation-process", 3600)
		_, attempt, err := f.store.PrepareFencedDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
		require.NoError(t, err)
		custody, err := attempt.startNativeSSE(t.Context(), []byte(laneSSERequest), probe.transport)
		require.NoError(t, err)
		t.Cleanup(custody.Close)
		_, err = custody.Observe(t.Context())
		require.NoError(t, err)
		p := laneRotationPlan(ref)
		input := laneSSEChildInput{Binding: ref.binding(), RequestID: ref.RequestID, QuoteDigest: ref.QuoteDigest, Reserved: ref.Reserved, RotationID: p.RotationID}
		old, acknowledged := startLaneSSEChild(t, "begin-rotation-and-wait", input)
		require.Equal(t, "lane_rotation_stopped", acknowledged.State)
		require.False(t, acknowledged.Replayed)
		var stored billingLaneV1RotationIntent
		require.NoError(t, f.read.Table("public.billing_lane_rotation_intents_v1").Where("rotation_id=?", p.RotationID).Take(&stored).Error)
		require.Equal(t, p.NextTransferID, stored.NextTransferID)
		var phase string
		require.NoError(t, f.read.Table("public.billing_lane_grants_v1").Select("phase").Where("lane_id=? AND funding_epoch=1", ref.LaneID).Scan(&phase).Error)
		require.Equal(t, "stopped", phase)
		f.assertState(t, ref, "lane_observed_v1", 70, 30, 0, 1, 0, 0)
		require.NoError(t, old.command.Process.Signal(syscall.SIGKILL))
		err = old.command.Wait()
		old.waited = true
		var exit *exec.ExitError
		require.ErrorAs(t, err, &exit)
		status, ok := exit.Sys().(syscall.WaitStatus)
		require.True(t, ok)
		require.True(t, status.Signaled())
		require.Equal(t, syscall.SIGKILL, status.Signal())
		var lease int64
		var replacementPID int
		for i := range 2 {
			next, result := startLaneSSEChild(t, "resume-rotation", input)
			require.NotEqual(t, acknowledged.PID, result.PID)
			require.NotEqual(t, acknowledged.Backend, result.Backend)
			require.Equal(t, "lane_rotation_funded", result.State)
			require.Equal(t, p.RotationID, result.RotationID)
			require.EqualValues(t, 2, result.NextEpoch)
			require.Equal(t, i > 0, result.Replayed)
			err := next.command.Wait()
			next.waited = true
			require.NoError(t, err, next.output.String())
			if i == 0 {
				lease, replacementPID = result.InitialLeaseExpiresAt, result.PID
			} else {
				require.Equal(t, lease, result.InitialLeaseExpiresAt)
			}
		}
		receipt, err := f.lookup.resumeRotation(t.Context(), p.RotationID)
		require.NoError(t, err)
		require.True(t, receipt.Replayed)
		require.Equal(t, lease, receipt.InitialLeaseExpiresAt)
		assertRotated(t, ref, receipt, 5)
		var events int64
		require.NoError(t, f.read.Table("public.billing_lane_settlement_events_v1").Where("request_id=?", ref.RequestID).Count(&events).Error)
		require.EqualValues(t, 1, events)
		require.EqualValues(t, 1, probe.requests.Load())
		require.EqualValues(t, 1, probe.complete.Load())
		t.Logf("rotation_process_recovery old_pid=%d old_backend=%d death=SIGKILL replacement_pid=%d original_request=%s upstream=1 settlement_events=1", acknowledged.PID, acknowledged.Backend, replacementPID, ref.RequestID)
	})
}
