package model

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm/clause"
)

func TestBillingLaneV1OwnerReserveIsSealedByDefault(t *testing.T) {
	_, _, err := reserveBillingLaneV1OwnerTx(nil, billingLaneV1LabCapability{}, billingLaneV1Binding{}, "", 0, nil, [sha256.Size]byte{}, "")
	require.ErrorIs(t, err, errBillingLaneV1Sealed)
}

// Unrun source fixture. No committed rows, upstream requests, Redis or schema
// changes. This exercises a savepoint, not actual process-crash/COMMIT ACKs.
func TestBillingLaneV1OwnerReservePostgresSharedOwnerAndAtomicHold(t *testing.T) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires dedicated PostgreSQL lane fixture")
	}
	require.Equal(t, "postgres", DB.Dialector.Name())
	require.False(t, common.RedisEnabled)
	var name string
	require.NoError(t, DB.Raw("SELECT current_database()").Scan(&name).Error)
	require.True(t, strings.HasPrefix(name, "newapi_lane_fixture_"), "never run against a normal database")
	tx := DB.Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })
	require.NoError(t, tx.Exec("SET LOCAL lane_v1.fixture_mode='isolated'").Error)
	require.NoError(t, tx.AutoMigrate(&BillingFinalization{}, &Option{}))
	for _, file := range []string{"01-sealed-schema.sql", "02-sealed-lifecycle.sql", "05-sealed-funding.sql", "06-sealed-unused-return.sql", "08-sealed-fresh-owner-gate.sql"} {
		source, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", file))
		require.NoError(t, err)
		lines := strings.Split(string(source), "\n")
		var kept []string
		for _, line := range lines {
			if line != "BEGIN;" && line != "COMMIT;" {
				kept = append(kept, line)
			}
		}
		require.NoError(t, tx.Exec(strings.Join(kept, "\n")).Error)
	}
	for _, table := range []string{"controls", "grants", "transfers"} {
		require.NoError(t, tx.Exec("ALTER TABLE public.billing_lane_"+table+"_v1 DROP CONSTRAINT billing_lane_"+table+"_v1_sealed").Error)
	}
	require.NoError(t, tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&Option{Key: groupConfigVersionOptionKey, Value: "17"}).Error)
	user := User{Username: "lane-reserve-fixture", AffCode: "lane-reserve-fixture", Status: common.UserStatusEnabled,
		Role: common.RoleCommonUser, Quota: 100, QuotaPaid: 100, AuthVersion: 1, CacheRevision: 1}
	require.NoError(t, tx.Create(&user).Error)
	token := Token{UserId: user.Id, Key: "fixture-lane-reserve-no-usable-key", Name: "lane-reserve", Group: "fixture-group",
		Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 120, UsedQuota: 7, CacheRevision: 1}
	require.NoError(t, tx.Create(&token).Error)
	b := billingLaneV1Binding{LaneID: "fixture-reserve", Epoch: 1, Generation: 1, UserID: user.Id, TokenID: token.Id,
		TokenFingerprint: BillingTokenFingerprint(token.Key), TokenRevision: 1, UserAuthVersion: 1, UserRevision: 1}
	var now int64
	require.NoError(t, tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error)
	cap := billingLaneV1LabCapability{isolatedFixture: true}
	_, replayed, err := fundPaidLaneGrantV1Tx(tx, cap, b, "fixture-reserve-fund", 30, now+3600)
	require.NoError(t, err)
	require.False(t, replayed)
	quote := paidlanequote.Quote{Version: 1, Model: "fixture-model", Group: "fixture-group", ChannelID: 1, GroupConfigVersion: 17,
		ModelRatio: 1.25, CompletionRatio: 2, GroupRatio: 1, OutputLimit: 10, OutboundDigest: sha256.Sum256([]byte("synthetic-boundary"))}
	raw, digest, err := paidlanequote.Canonical(quote)
	require.NoError(t, err)
	nested := &PaidLaneV1Store{db: tx, cap: cap}
	ref := PaidLaneV1OwnerRef{RequestID: "fixture-reject-nested", LaneID: b.LaneID, Epoch: b.Epoch,
		Generation: b.Generation, UserID: b.UserID, TokenID: b.TokenID, TokenFingerprint: b.TokenFingerprint,
		TokenRevision: b.TokenRevision, UserAuthVersion: b.UserAuthVersion, UserRevision: b.UserRevision,
		Reserved: 12, QuoteDigest: digest}
	nestedReceipt, err := nested.Reserve(context.Background(), ref, raw, "127.0.0.1")
	require.ErrorIs(t, err, errBillingLaneV1Sealed, "an existing transaction cannot supply a committed store receipt")
	require.False(t, nestedReceipt.Committed)
	nestedReceipt, err = nested.Lookup(context.Background(), ref)
	require.ErrorIs(t, err, errBillingLaneV1Sealed)
	require.False(t, nestedReceipt.Committed)
	reserve := func(id string, amount int) (billingLaneV1Owner, bool, error) {
		return reserveBillingLaneV1OwnerTx(tx, cap, b, id, amount, raw, digest, "127.0.0.1")
	}
	assertGrant := func(available, held, n int) {
		t.Helper()
		g, err := lockBillingLaneV1GrantTx(tx, b)
		require.NoError(t, err)
		require.Equal(t, available, g.PaidAvailable)
		require.Equal(t, available, g.KeyAvailable)
		require.Equal(t, held, g.Held)
		require.Equal(t, n, g.OpenRequests)
		require.Zero(t, g.Spent)
	}
	assertMissing := func(id string) {
		t.Helper()
		var n int64
		require.NoError(t, tx.Table("public.billing_finalizations").Where("request_id = ?", id).Count(&n).Error)
		require.Zero(t, n)
	}
	_, _, err = reserve("fixture-sealed-reserve", 12)
	require.Error(t, err, "the normal schema must keep the common owner insert sealed")
	assertMissing("fixture-sealed-reserve")
	assertGrant(30, 0, 0)
	// Rollback-only local override; no production migration changes any seal.
	require.NoError(t, tx.Exec("ALTER TABLE public.billing_finalizations DROP CONSTRAINT billing_finalizations_lane_v1_sealed").Error)
	ordinary := BillingFinalization{RequestID: "fixture-ordinary-owner", UserID: b.UserID, TokenID: b.TokenID,
		TokenFingerprint: b.TokenFingerprint, Source: "wallet", State: BillingHeld, SourceHeld: 1, TokenHeld: 1, PreConsumed: 1, Paid: 1}
	require.NoError(t, tx.Create(&ordinary).Error)
	_, _, err = reserve(ordinary.RequestID, 12)
	require.ErrorIs(t, err, errBillingLaneV1Owner)
	var kept BillingFinalization
	require.NoError(t, tx.Where("request_id = ?", ordinary.RequestID).Take(&kept).Error)
	require.Equal(t, "wallet", kept.Source)
	assertGrant(30, 0, 0)

	owner, replayed, err := reserve("fixture-reserve-owner", 12)
	require.NoError(t, err)
	require.False(t, replayed)
	require.Equal(t, "lane_held_v1", owner.State)
	require.Equal(t, 12, owner.SourceHeld)
	assertGrant(18, 12, 1)
	again, replayed, err := reserve(owner.RequestID, 12)
	require.NoError(t, err, "canonical quote equality must survive JSONB round trip")
	require.True(t, replayed)
	require.Equal(t, owner.RequestID, again.RequestID)
	_, _, err = reserve(owner.RequestID, 13)
	require.ErrorIs(t, err, errBillingLaneV1Owner)
	quote.OutputLimit++
	mutated, newDigest, err := paidlanequote.Canonical(quote)
	require.NoError(t, err)
	_, _, err = reserveBillingLaneV1OwnerTx(tx, cap, b, owner.RequestID, 12, mutated, newDigest, "127.0.0.1")
	require.ErrorIs(t, err, errBillingLaneV1Owner)
	_, _, err = reserve("fixture-excessive-reserve", 19)
	require.ErrorContains(t, err, "fresh lane owner requires live original grant with available cap",
		"the PostgreSQL fresh-owner guard rejects excess admission before the adapter's counter update")
	assertMissing("fixture-excessive-reserve")
	assertGrant(18, 12, 1)

	// Forcibly fail the financial UPDATE after successful owner INSERT; a
	// caller that catches the error still cannot retain an unbacked owner.
	require.NoError(t, tx.Exec(`CREATE FUNCTION pg_temp.reject_lane_reserve_update() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture reserve write failure'; END $$; CREATE TRIGGER fixture_reserve_update_failure BEFORE UPDATE ON public.billing_lane_grants_v1 FOR EACH ROW WHEN (NEW.held > OLD.held) EXECUTE FUNCTION pg_temp.reject_lane_reserve_update()`).Error)
	_, _, err = reserve("fixture-write-failure", 5)
	require.ErrorContains(t, err, "fixture reserve write failure")
	assertMissing("fixture-write-failure")
	assertGrant(18, 12, 1)
	require.NoError(t, tx.Exec("DROP TRIGGER fixture_reserve_update_failure ON public.billing_lane_grants_v1").Error)
	ref.RequestID = owner.RequestID
	// The future API must not take a nested savepoint success as a COMMIT ACK.
	_, freshlyRecorded, err := nested.markDispatch(context.Background(), ref, quote.OutboundDigest, "127.0.0.1")
	require.ErrorIs(t, err, errBillingLaneV1Sealed)
	require.False(t, freshlyRecorded)
	_, prepared, err := markBillingLaneV1DispatchTx(tx, cap, ref, sha256.Sum256([]byte("wrong outgoing body")), "127.0.0.1")
	require.ErrorIs(t, err, errBillingLaneV1Owner)
	require.False(t, prepared)
	// Change only authoritative group version, not the original owner quote.
	require.NoError(t, tx.Model(&Option{}).Where("key = ?", groupConfigVersionOptionKey).Update("value", "18").Error)
	_, prepared, err = markBillingLaneV1DispatchTx(tx, cap, ref, quote.OutboundDigest, "127.0.0.1")
	require.Error(t, err)
	require.False(t, prepared)
	require.NoError(t, tx.Model(&Option{}).Where("key = ?", groupConfigVersionOptionKey).Update("value", "17").Error)
	require.NoError(t, tx.Model(&Token{}).Where("id = ?", b.TokenID).Update("cache_revision", 2).Error)
	_, prepared, err = markBillingLaneV1DispatchTx(tx, cap, ref, quote.OutboundDigest, "127.0.0.1")
	require.Error(t, err)
	require.False(t, prepared)
	require.NoError(t, tx.Model(&Token{}).Where("id = ?", b.TokenID).Update("cache_revision", 1).Error)
	second, replayed, err := reserve("fixture-reserve-to-cap", 18)
	require.NoError(t, err)
	require.False(t, replayed)
	assertGrant(0, 30, 2)
	marked, prepared, err := markBillingLaneV1DispatchTx(tx, cap, ref, quote.OutboundDigest, "127.0.0.1")
	require.NoError(t, err, "already-held requests must not require residual spendable quota")
	require.True(t, prepared)
	require.Equal(t, "lane_dispatched_v1", marked.State)
	require.False(t, marked.Committed, "the caller transaction is still open and will roll back")
	assertGrant(0, 30, 2)
	_, err = stopBillingLaneV1GrantTx(tx, b)
	require.NoError(t, err)
	_, replayed, err = reserve(owner.RequestID, 12)
	require.NoError(t, err, "exact replay cannot re-admit or re-dispatch stopped owners")
	require.True(t, replayed)
	_, _, err = reserve("fixture-stopped-reserve", 5)
	require.Error(t, err)
	assertMissing("fixture-stopped-reserve")
	marked, prepared, err = markBillingLaneV1DispatchTx(tx, cap, ref, quote.OutboundDigest, "127.0.0.1")
	require.NoError(t, err)
	require.False(t, prepared, "a persisted dispatch mark never grants a second attempt")
	require.True(t, marked.Replayed)
	ref.RequestID, ref.Reserved = second.RequestID, second.SourceHeld
	_, prepared, err = markBillingLaneV1DispatchTx(tx, cap, ref, quote.OutboundDigest, "127.0.0.1")
	require.Error(t, err)
	require.False(t, prepared, "stop wins before a fresh dispatch mark")
	assertGrant(0, 30, 2)
	var observedUser User
	var observedToken Token
	require.NoError(t, tx.First(&observedUser, b.UserID).Error)
	require.NoError(t, tx.First(&observedToken, b.TokenID).Error)
	require.Equal(t, 70, observedUser.QuotaPaid, "no additional root debit after grant funding")
	require.Equal(t, 90, observedToken.RemainQuota)
	require.Equal(t, 7, observedToken.UsedQuota)
}
