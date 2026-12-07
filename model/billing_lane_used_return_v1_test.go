package model

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func laneV1GrantRefFromOwner(r PaidLaneV1OwnerRef) PaidLaneV1GrantRef {
	return PaidLaneV1GrantRef{LaneID: r.LaneID, Epoch: r.Epoch, Generation: r.Generation, UserID: r.UserID,
		TokenID: r.TokenID, TokenFingerprint: r.TokenFingerprint, TokenRevision: r.TokenRevision,
		UserAuthVersion: r.UserAuthVersion, UserRevision: r.UserRevision}
}

func TestBillingLaneV1UsedCloseRemainsSealedWithoutStoreCapability(t *testing.T) {
	ref, _, _, _ := laneV1SettlementPureFixture(t)
	for _, store := range []*PaidLaneV1Store{nil, {}, {cap: billingLaneV1LabCapability{isolatedFixture: true}}} {
		receipt, err := store.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(ref), "close-one", "fund-one")
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.Equal(t, PaidLaneV1UsedReturnReceipt{}, receipt)
	}
}

func TestBillingLaneV1UsedClosurePostgres(t *testing.T) {
	f := laneCommittedPostgresFixture(t)
	// Upgrade an allocation with already-committed terminal history. Reapplying
	// the additive schema must preserve its owner, evidence, grant and money.
	old := f.seed(t, "used-close-upgrade", true)
	_, err := f.store.Settle(t.Context(), old)
	require.NoError(t, err)
	ddl, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", "17-sealed-used-return.sql"))
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, f.write.Exec(string(ddl)).Error)
		f.assertState(t, old, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
	}
	stop := func(ref PaidLaneV1OwnerRef) {
		t.Helper()
		require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
			_, err := stopBillingLaneV1GrantTx(tx, ref.binding())
			return err
		}))
	}
	stop(old)
	sealed, err := f.store.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(old), old.LaneID+"-return", old.LaneID+"-fund")
	require.ErrorContains(t, err, "billing_lane_used_returns_v1_sealed")
	require.Equal(t, PaidLaneV1UsedReturnReceipt{}, sealed)
	f.assertState(t, old, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
	// Explicit fixture-only unsealing. The shipped schema retains CHECK(false).
	require.NoError(t, f.write.Exec("ALTER TABLE public.billing_lane_used_returns_v1 DROP CONSTRAINT billing_lane_used_returns_v1_sealed").Error)

	assertClosed := func(t *testing.T, ref PaidLaneV1OwnerRef, spent, remainder, owners int) {
		t.Helper()
		var grant billingLaneV1Grant
		require.NoError(t, f.read.Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=?", ref.LaneID, ref.Epoch).Take(&grant).Error)
		require.True(t, grant.valid())
		require.Equal(t, "drained", grant.Phase)
		require.Zero(t, grant.Held)
		require.Zero(t, grant.OpenRequests)
		require.Equal(t, spent, grant.Spent)
		require.Equal(t, remainder, grant.PaidReturned)
		require.Equal(t, remainder, grant.KeyReturned)
		var user User
		var key Token
		require.NoError(t, f.read.First(&user, ref.UserID).Error)
		require.NoError(t, f.read.First(&key, ref.TokenID).Error)
		require.Equal(t, 1000-spent, user.QuotaPaid)
		require.Equal(t, user.QuotaPaid, user.Quota)
		require.Equal(t, 1000-spent, key.RemainQuota)
		require.Equal(t, 7, key.UsedQuota, "closure must not project usage a second time")
		var retained int64
		require.NoError(t, f.read.Model(&BillingFinalization{}).Where("lane_id_v1=? AND lane_epoch_v1=?", ref.LaneID, ref.Epoch).Count(&retained).Error)
		require.EqualValues(t, owners, retained)
		var records int64
		require.NoError(t, f.read.Table("public.billing_lane_used_returns_v1").Where("lane_id=? AND funding_epoch=?", ref.LaneID, ref.Epoch).Count(&records).Error)
		require.EqualValues(t, 1, records)
		require.NoError(t, f.read.Model(&BalanceLedger{}).Where("user_id=?", ref.UserID).Count(&records).Error)
		wantRecords := 1
		if remainder > 0 {
			wantRecords++
		}
		require.EqualValues(t, wantRecords, records, "one funding debit plus at most one positive return credit")
	}

	t.Run("upgraded_existing_history", func(t *testing.T) {
		receipt, err := f.store.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(old), old.LaneID+"-return", old.LaneID+"-fund")
		require.NoError(t, err)
		require.True(t, receipt.Committed)
		require.False(t, receipt.Replayed)
		require.Equal(t, 95, receipt.ReturnedQuota)
		require.Equal(t, 5, receipt.SpentQuota)
		assertClosed(t, old, 5, 95, 1)
	})

	t.Run("bare_drained_transition_requires_receipt", func(t *testing.T) {
		ref := f.seed(t, "used-close-bare-drain", true)
		_, err := f.store.Settle(t.Context(), ref)
		require.NoError(t, err)
		stop(ref)
		err = f.write.Transaction(func(tx *gorm.DB) error {
			return tx.Table("public.billing_lane_grants_v1").Where("lane_id=? AND funding_epoch=?", ref.LaneID, ref.Epoch).
				Updates(map[string]any{"phase": "drained", "paid_available": 0, "key_available": 0, "paid_returned": 95, "key_returned": 95}).Error
		})
		require.Error(t, err, "a balanced counter edit without its wallet receipt cannot commit")
		f.assertState(t, ref, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
		_, err = f.store.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(ref), ref.LaneID+"-return", ref.LaneID+"-fund")
		require.NoError(t, err)
		assertClosed(t, ref, 5, 95, 1)
	})

	t.Run("same_transaction_terminal_evidence_cannot_close", func(t *testing.T) {
		ref := f.seed(t, "used-close-uncommitted-terminal", true)
		err := f.write.Transaction(func(tx *gorm.DB) error {
			if _, err := settleBillingLaneV1ObservedTx(tx, f.store.cap, ref); err != nil {
				return err
			}
			if _, err := stopBillingLaneV1GrantTx(tx, ref.binding()); err != nil {
				return err
			}
			_, _, err := closeUsedPaidLaneGrantV1Tx(tx, f.store.cap, ref.binding(), ref.LaneID+"-return", ref.LaneID+"-fund")
			return err
		})
		require.ErrorContains(t, err, "every committed original terminal owner")
		f.assertState(t, ref, "lane_observed_v1", 80, 20, 0, 1, 0, 0)
	})

	t.Run("unused_return_contract_survives_upgrade", func(t *testing.T) {
		user := User{Username: "used-close-unused", AffCode: "used-close-unused", Status: common.UserStatusEnabled,
			Role: common.RoleCommonUser, Quota: 100, QuotaPaid: 100, AuthVersion: 1, CacheRevision: 1}
		require.NoError(t, f.write.Create(&user).Error)
		token := Token{UserId: user.Id, Key: "fixture-unused-contract-after-used-upgrade", Name: "unused", Status: common.TokenStatusEnabled,
			ExpiredTime: -1, RemainQuota: 100, UsedQuota: 7, CacheRevision: 1}
		require.NoError(t, f.write.Create(&token).Error)
		b := billingLaneV1Binding{LaneID: "used-close-unused", Epoch: 1, Generation: 1, UserID: user.Id, TokenID: token.Id,
			TokenFingerprint: BillingTokenFingerprint(token.Key), TokenRevision: 1, UserAuthVersion: 1, UserRevision: 1}
		require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
			var now int64
			if err := tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
				return err
			}
			_, _, err := fundPaidLaneGrantV1Tx(tx, f.store.cap, b, "used-close-unused-fund", 30, now+3600)
			return err
		}))
		require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
			_, err := stopBillingLaneV1GrantTx(tx, b)
			return err
		}))
		require.NoError(t, f.write.Exec("ALTER TABLE public.billing_lane_returns_v1 DROP CONSTRAINT billing_lane_returns_v1_sealed").Error)
		for _, expectReplay := range []bool{false, true} {
			require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
				receipt, replayed, err := returnUnusedPaidLaneGrantV1Tx(tx, f.store.cap, b, "used-close-unused-return", "used-close-unused-fund")
				if err == nil {
					require.Equal(t, 30, receipt.Amount)
					require.Equal(t, expectReplay, replayed)
				}
				return err
			}))
		}
		require.NoError(t, f.read.First(&user, user.Id).Error)
		require.NoError(t, f.read.First(&token, token.Id).Error)
		require.Equal(t, 100, user.QuotaPaid)
		require.Equal(t, 100, token.RemainQuota)
		require.Equal(t, 7, token.UsedQuota)
		var n int64
		require.NoError(t, f.read.Table("public.billing_lane_used_returns_v1").Where("lane_id=?", b.LaneID).Count(&n).Error)
		require.Zero(t, n)
	})

	for _, mode := range []string{"normal", "lose_ack_after_commit", "cancel_after_commit", "reject_before_commit", "deferred_db_rejection"} {
		t.Run(mode, func(t *testing.T) {
			ref := f.seed(t, "used-close-"+mode, true)
			_, err := f.store.Settle(t.Context(), ref)
			require.NoError(t, err)
			stop(ref)
			if mode == "deferred_db_rejection" {
				require.NoError(t, f.write.Exec(`CREATE FUNCTION public.lane_fixture_reject_used_close() RETURNS trigger LANGUAGE plpgsql AS $$
				 BEGIN RAISE EXCEPTION 'fixture used close commit rejection' USING ERRCODE='23514'; END $$;
				 CREATE CONSTRAINT TRIGGER lane_fixture_close_reject AFTER INSERT ON public.billing_lane_used_returns_v1
				 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.lane_fixture_reject_used_close()`).Error)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f.pool.mode = mode
			if mode == "cancel_after_commit" {
				f.pool.cancelAfter = cancel
			}
			grantRef := laneV1GrantRefFromOwner(ref)
			returnID, fundingID := ref.LaneID+"-return", ref.LaneID+"-fund"
			receipt, err := f.store.CloseUsedGrant(ctx, grantRef, returnID, fundingID)
			rolledBack := mode == "reject_before_commit" || mode == "deferred_db_rejection"
			if mode == "normal" {
				require.NoError(t, err)
				require.True(t, receipt.Committed)
				require.False(t, receipt.Replayed)
			} else {
				require.Error(t, err)
				require.Equal(t, PaidLaneV1UsedReturnReceipt{}, receipt)
			}
			if rolledBack {
				f.assertState(t, ref, "lane_settled_v1", 95, 0, 5, 0, 1, 0)
			} else {
				assertClosed(t, ref, 5, 95, 1)
			}
			if mode == "deferred_db_rejection" {
				require.NoError(t, f.write.Exec("DROP TRIGGER lane_fixture_close_reject ON public.billing_lane_used_returns_v1; DROP FUNCTION public.lane_fixture_reject_used_close()").Error)
			}
			// A new store on an independent connection models reconstruction from
			// original persisted identity, not retained local success state.
			restarted := &PaidLaneV1Store{db: f.read, cap: f.store.cap}
			again, err := restarted.CloseUsedGrant(t.Context(), grantRef, returnID, fundingID)
			require.NoError(t, err)
			require.True(t, again.Committed)
			require.Equal(t, !rolledBack, again.Replayed)
			require.Equal(t, 95, again.ReturnedQuota)
			require.Equal(t, 5, again.SpentQuota)
			assertClosed(t, ref, 5, 95, 1)
			_, err = restarted.CloseUsedGrant(t.Context(), grantRef, returnID+"-other", fundingID)
			require.Error(t, err, "a competing close ID cannot return the same allocation twice")
			_, err = restarted.CloseUsedGrant(t.Context(), grantRef, returnID, fundingID+"-other")
			require.Error(t, err)
			assertClosed(t, ref, 5, 95, 1)
		})
	}

	t.Run("cancelled_only_history", func(t *testing.T) {
		ref := f.seed(t, "used-close-cancelled", false)
		_, err := f.store.CancelBeforeDispatch(t.Context(), ref)
		require.NoError(t, err)
		stop(ref)
		receipt, err := f.store.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(ref), ref.LaneID+"-return", ref.LaneID+"-fund")
		require.NoError(t, err)
		require.Equal(t, 100, receipt.ReturnedQuota)
		require.Zero(t, receipt.SettledRequests)
		require.Equal(t, 1, receipt.CancelledRequests)
		assertClosed(t, ref, 0, 100, 1)
	})

	t.Run("fully_spent_zero_remainder", func(t *testing.T) {
		ref := f.seed(t, "used-close-zero", false)
		_, quote, _, _ := laneV1SettlementPureFixture(t)
		raw, _, err := paidlanequote.Canonical(quote)
		require.NoError(t, err)
		for i := range 5 {
			owner := ref
			if i > 0 {
				owner.RequestID = fmt.Sprintf("%s-%d", ref.RequestID, i)
				_, err := f.store.Reserve(t.Context(), owner, raw, "127.0.0.1")
				require.NoError(t, err)
			}
			_, fresh, err := f.store.MarkDispatch(t.Context(), owner, quote.OutboundDigest, "127.0.0.1")
			require.NoError(t, err)
			require.True(t, fresh)
			_, _, err = f.store.Observe(t.Context(), owner, PaidLaneV1TerminalUsageProof{OutboundDigest: quote.OutboundDigest,
				TerminalResponseDigest: sha256.Sum256([]byte(owner.RequestID)), PromptTokens: 14, CompletionTokens: 1, TotalTokens: 15})
			require.NoError(t, err)
			settled, err := f.store.Settle(t.Context(), owner)
			require.NoError(t, err)
			require.Equal(t, 20, settled.Actual)
		}
		stop(ref)
		receipt, err := f.store.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(ref), ref.LaneID+"-return", ref.LaneID+"-fund")
		require.NoError(t, err)
		require.True(t, receipt.Committed)
		require.Zero(t, receipt.ReturnedQuota)
		require.Equal(t, 100, receipt.SpentQuota)
		require.Equal(t, 5, receipt.SettledRequests)
		assertClosed(t, ref, 100, 0, 5)
		again, err := f.store.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(ref), ref.LaneID+"-return", ref.LaneID+"-fund")
		require.NoError(t, err)
		require.True(t, again.Replayed)
		assertClosed(t, ref, 100, 0, 5)
	})

	for _, state := range []string{"held", "dispatched", "unknown", "review"} {
		t.Run("unresolved_"+state, func(t *testing.T) {
			ref := f.seed(t, "used-close-"+state, false)
			_, quote, _, _ := laneV1SettlementPureFixture(t)
			if state != "held" {
				_, fresh, err := f.store.MarkDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
				require.NoError(t, err)
				require.True(t, fresh)
			}
			if state == "unknown" {
				require.NoError(t, f.write.Table("public.billing_finalizations").Where("request_id=?", ref.RequestID).Update("state", "lane_unknown_v1").Error)
			}
			if state == "review" {
				_, _, err := f.store.Observe(t.Context(), ref, PaidLaneV1TerminalUsageProof{OutboundDigest: quote.OutboundDigest,
					TerminalResponseDigest: sha256.Sum256([]byte(ref.RequestID)), PromptTokens: 30, CompletionTokens: 1, TotalTokens: 31})
				require.NoError(t, err)
			}
			stop(ref)
			got, err := f.store.CloseUsedGrant(t.Context(), laneV1GrantRefFromOwner(ref), ref.LaneID+"-return", ref.LaneID+"-fund")
			require.Error(t, err)
			require.Equal(t, PaidLaneV1UsedReturnReceipt{}, got)
			f.assertState(t, ref, "lane_"+state+"_v1", 80, 20, 0, 1, 0, 0)
			_, fresh, err := f.store.MarkDispatch(t.Context(), ref, quote.OutboundDigest, "127.0.0.1")
			require.False(t, fresh, "stopped or already dispatched generation cannot grant another send")
			if state == "held" {
				require.Error(t, err)
			}
		})
	}

	t.Run("next_generation_preserves_original_close_replay", func(t *testing.T) {
		ref := f.seed(t, "used-close-generation", true)
		_, err := f.store.Settle(t.Context(), ref)
		require.NoError(t, err)
		stop(ref)
		grantRef := laneV1GrantRefFromOwner(ref)
		first, err := f.store.CloseUsedGrant(t.Context(), grantRef, ref.LaneID+"-return", ref.LaneID+"-fund")
		require.NoError(t, err)
		next := ref.binding()
		next.Epoch++
		next.Generation++
		require.NoError(t, f.write.Transaction(func(tx *gorm.DB) error {
			var now int64
			if err := tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error; err != nil {
				return err
			}
			_, _, err := fundPaidLaneGrantV1Tx(tx, f.store.cap, next, ref.LaneID+"-fund-next", 10, now+3600)
			return err
		}))
		again, err := f.store.CloseUsedGrant(t.Context(), grantRef, ref.LaneID+"-return", ref.LaneID+"-fund")
		require.NoError(t, err)
		require.True(t, again.Replayed)
		require.Equal(t, first.InventoryDigest, again.InventoryDigest)
		var user User
		var key Token
		require.NoError(t, f.read.First(&user, ref.UserID).Error)
		require.NoError(t, f.read.First(&key, ref.TokenID).Error)
		require.Equal(t, 985, user.QuotaPaid)
		require.Equal(t, 985, key.RemainQuota)
		_, quote, _, _ := laneV1SettlementPureFixture(t)
		raw, _, err := paidlanequote.Canonical(quote)
		require.NoError(t, err)
		stale := ref
		stale.RequestID += "-stale"
		_, err = f.store.Reserve(t.Context(), stale, raw, "127.0.0.1")
		require.Error(t, err)
		// Historical confirmation remains available after the original key is
		// disabled/rotated; it cannot restore capacity to its replacement.
		require.NoError(t, f.write.Model(&Token{}).Where("id=?", ref.TokenID).
			Updates(map[string]any{"key": "fixture-rotated-after-close", "status": common.TokenStatusDisabled}).Error)
		again, err = f.store.CloseUsedGrant(t.Context(), grantRef, ref.LaneID+"-return", ref.LaneID+"-fund")
		require.NoError(t, err)
		require.True(t, again.Replayed)
	})
}
