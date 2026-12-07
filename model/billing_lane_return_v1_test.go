package model

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// SOURCE ONLY, NOT RUN. Dedicated PG fixture, all schema/seal changes and
// synthetic money are in one rollback-only transaction, never a live database.
func laneV1ReturnFixture(t *testing.T) (*gorm.DB, billingLaneV1Binding, billingLaneV1LabCapability, int64) {
	t.Helper()
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires dedicated PostgreSQL lane fixture")
	}
	require.Equal(t, "postgres", DB.Dialector.Name())
	require.False(t, common.RedisEnabled)
	var database string
	require.NoError(t, DB.Raw("SELECT current_database()").Scan(&database).Error)
	require.True(t, strings.HasPrefix(database, "newapi_lane_fixture_"))
	tx := DB.Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })
	require.NoError(t, tx.Exec("SET LOCAL lane_v1.fixture_mode='isolated'").Error)
	require.NoError(t, tx.AutoMigrate(&BillingFinalization{}))
	for _, file := range []string{"01-sealed-schema.sql", "02-sealed-lifecycle.sql", "05-sealed-funding.sql", "06-sealed-unused-return.sql", "08-sealed-fresh-owner-gate.sql"} {
		data, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", file))
		require.NoError(t, err)
		var lines []string
		for _, line := range strings.Split(string(data), "\n") {
			if line != "BEGIN;" && line != "COMMIT;" {
				lines = append(lines, line)
			}
		}
		require.NoError(t, tx.Exec(strings.Join(lines, "\n")).Error)
	}
	for _, table := range []string{"controls", "grants", "transfers"} {
		require.NoError(t, tx.Exec("ALTER TABLE public.billing_lane_"+table+"_v1 DROP CONSTRAINT billing_lane_"+table+"_v1_sealed").Error)
	}
	user := User{Username: "lane-return-fixture", AffCode: "lane-return-fixture", Status: common.UserStatusEnabled, Role: common.RoleCommonUser, Quota: 100, QuotaPaid: 100, AuthVersion: 1, CacheRevision: 1}
	require.NoError(t, tx.Create(&user).Error)
	token := Token{UserId: user.Id, Key: "fixture-return-not-a-usable-credential", Name: "return-fixture", Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 120, UsedQuota: 7, CacheRevision: 1}
	require.NoError(t, tx.Create(&token).Error)
	b := billingLaneV1Binding{LaneID: "return-fixture", Epoch: 1, Generation: 1, UserID: user.Id, TokenID: token.Id, TokenFingerprint: BillingTokenFingerprint(token.Key), TokenRevision: 1, UserAuthVersion: 1, UserRevision: 1}
	var now int64
	require.NoError(t, tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error)
	return tx, b, billingLaneV1LabCapability{isolatedFixture: true}, now + 3600
}

func TestBillingLaneV1UnusedReturnAtomicReplayAndIdentity(t *testing.T) {
	tx, b, cap, lease := laneV1ReturnFixture(t)
	_, _, err := fundPaidLaneGrantV1Tx(tx, cap, b, "unused-fund", 30, lease)
	require.NoError(t, err)
	counters := func(paid, remaining int, phase string) {
		t.Helper()
		var u User
		var key Token
		require.NoError(t, tx.First(&u, b.UserID).Error)
		require.NoError(t, tx.First(&key, b.TokenID).Error)
		require.Equal(t, paid, u.QuotaPaid)
		require.Equal(t, paid, u.Quota)
		require.Equal(t, remaining, key.RemainQuota)
		require.Equal(t, 7, key.UsedQuota)
		g, e := lockBillingLaneV1GrantTx(tx, b)
		require.NoError(t, e)
		require.Equal(t, phase, g.Phase)
	}
	_, _, err = returnUnusedPaidLaneGrantV1Tx(tx, cap, b, "unused-return", "unused-fund")
	require.Error(t, err, "open grant must stop first")
	_, err = stopBillingLaneV1GrantTx(tx, b)
	require.NoError(t, err)
	_, _, err = returnUnusedPaidLaneGrantV1Tx(tx, cap, b, "unused-return", "unused-fund")
	require.Error(t, err, "default return seal must roll back already-prepared credit and Key restoration")
	counters(70, 90, "stopped")
	var count int64
	require.NoError(t, tx.Model(&BalanceLedgerOperation{}).Where("idempotency_key=?", "lane:unused-return:v1:unused-return").Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, tx.Exec("ALTER TABLE public.billing_lane_returns_v1 DROP CONSTRAINT billing_lane_returns_v1_sealed").Error)
	// A replacement value in the same row is not the original Key authority.
	require.NoError(t, tx.Model(&Token{}).Where("id=?", b.TokenID).Update("key", "fixture-replacement-key").Error)
	_, _, err = returnUnusedPaidLaneGrantV1Tx(tx, cap, b, "unused-return", "unused-fund")
	require.Error(t, err)
	counters(70, 90, "stopped")
	require.NoError(t, tx.Model(&Token{}).Where("id=?", b.TokenID).Update("key", "fixture-return-not-a-usable-credential").Error)
	// A legacy edit may change quota mode without replacing the original
	// fingerprint. Neither an unlimited nor unknown mode may receive cash
	// and Key capacity; the change must be refused before any receipt is made.
	for _, mode := range []any{true, nil} {
		require.NoError(t, tx.Model(&Token{}).Where("id=?", b.TokenID).Update("unlimited_quota", mode).Error)
		blocked, replayed, err := returnUnusedPaidLaneGrantV1Tx(tx, cap, b, "unused-return", "unused-fund")
		require.ErrorIs(t, err, gorm.ErrRecordNotFound)
		require.False(t, replayed)
		require.Zero(t, blocked)
		counters(70, 90, "stopped")
		require.NoError(t, tx.Model(&BalanceLedgerOperation{}).Where("idempotency_key=?", "lane:unused-return:v1:unused-return").Count(&count).Error)
		require.Zero(t, count)
	}
	require.NoError(t, tx.Model(&Token{}).Where("id=?", b.TokenID).Update("unlimited_quota", false).Error)
	// Deferred reverse check prevents a bare drained counter update from
	// committing without the original unique financial return receipt.
	err = withBillingLaneV1Savepoint(tx, func(inner *gorm.DB) error {
		if e := inner.Exec("UPDATE public.billing_lane_grants_v1 SET phase='drained',paid_available=0,key_available=0,paid_returned=30,key_returned=30 WHERE lane_id=? AND funding_epoch=?", b.LaneID, b.Epoch).Error; e != nil {
			return e
		}
		return inner.Exec("SET CONSTRAINTS billing_lane_drained_receipt_v1_reconciled IMMEDIATE").Error
	})
	require.Error(t, err)
	counters(70, 90, "stopped")
	receipt, replayed, err := returnUnusedPaidLaneGrantV1Tx(tx, cap, b, "unused-return", "unused-fund")
	require.NoError(t, err)
	require.False(t, replayed)
	require.Equal(t, 30, receipt.Amount)
	counters(100, 120, "drained")
	require.NoError(t, tx.Exec("SET CONSTRAINTS billing_lane_unused_return_v1_reconciled IMMEDIATE").Error)
	again, replayed, err := returnUnusedPaidLaneGrantV1Tx(tx, cap, b, "unused-return", "unused-fund")
	require.NoError(t, err)
	require.True(t, replayed)
	require.Equal(t, receipt, again)
	counters(100, 120, "drained")
	_, _, err = returnUnusedPaidLaneGrantV1Tx(tx, cap, b, "another-return", "unused-fund")
	require.Error(t, err)
	counters(100, 120, "drained")
	_, _, err = returnUnusedPaidLaneGrantV1Tx(tx, cap, b, "unused-return", "wrong-funding")
	require.Error(t, err)
	counters(100, 120, "drained")
	// An already committed receipt reads original history only. Even changing
	// mode, rotating or deleting the former Key cannot cause another credit.
	require.NoError(t, tx.Model(&Token{}).Where("id=?", b.TokenID).Update("unlimited_quota", true).Error)
	again, replayed, err = returnUnusedPaidLaneGrantV1Tx(tx, cap, b, "unused-return", "unused-fund")
	require.NoError(t, err)
	require.True(t, replayed)
	require.Equal(t, receipt, again)
	counters(100, 120, "drained")
	require.NoError(t, tx.Model(&Token{}).Where("id=?", b.TokenID).Update("key", "rotated-after-return").Error)
	again, replayed, err = returnUnusedPaidLaneGrantV1Tx(tx, cap, b, "unused-return", "unused-fund")
	require.NoError(t, err)
	require.True(t, replayed)
	require.Equal(t, receipt, again)
	require.NoError(t, tx.Exec("DELETE FROM public.tokens WHERE id=?", b.TokenID).Error)
	again, replayed, err = returnUnusedPaidLaneGrantV1Tx(tx, cap, b, "unused-return", "unused-fund")
	require.NoError(t, err)
	require.True(t, replayed)
	require.Equal(t, receipt, again)
	var final User
	require.NoError(t, tx.First(&final, b.UserID).Error)
	require.Equal(t, 100, final.QuotaPaid)

}

func TestBillingLaneV1UnusedReturnRejectsAnyRetainedOwner(t *testing.T) {
	tx, b, cap, lease := laneV1ReturnFixture(t)
	_, _, err := fundPaidLaneGrantV1Tx(tx, cap, b, "used-fund", 30, lease)
	require.NoError(t, err)
	require.NoError(t, tx.Exec("ALTER TABLE public.billing_finalizations DROP CONSTRAINT billing_finalizations_lane_v1_sealed").Error)
	// Deliberately leave grant counters zero: owner existence must veto return,
	// even if a faulty historical writer failed to update aggregate counters.
	r := billingLaneV1Owner{BillingFinalization: BillingFinalization{RequestID: "prior-owner", UserID: b.UserID, TokenID: b.TokenID, TokenFingerprint: b.TokenFingerprint, Source: billingLaneV1Source, SourceHeld: 1, TokenHeld: 1, PreConsumed: 1, Paid: 1, State: "lane_held_v1"}, LaneID: b.LaneID, Epoch: b.Epoch, Generation: b.Generation, TokenRevision: b.TokenRevision, UserAuthVersion: b.UserAuthVersion, UserRevision: b.UserRevision, Quote: []byte(`{"version":1}`)}
	require.NoError(t, tx.Table("public.billing_finalizations").Create(&r).Error)
	_, err = stopBillingLaneV1GrantTx(tx, b)
	require.NoError(t, err)
	require.NoError(t, tx.Exec("ALTER TABLE public.billing_lane_returns_v1 DROP CONSTRAINT billing_lane_returns_v1_sealed").Error)
	_, _, err = returnUnusedPaidLaneGrantV1Tx(tx, cap, b, "used-return", "used-fund")
	require.Error(t, err)
	var u User
	var key Token
	require.NoError(t, tx.First(&u, b.UserID).Error)
	require.NoError(t, tx.First(&key, b.TokenID).Error)
	require.Equal(t, 70, u.QuotaPaid)
	require.Equal(t, 90, key.RemainQuota)
	require.Equal(t, 7, key.UsedQuota)
}
