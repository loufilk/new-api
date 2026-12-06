package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/internal/paidlanequote"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// SOURCE ONLY, UNRUN. These are isolated fixtures, not production acceptance,
// a benchmark, or proof of actual driver/host COMMIT-loss recovery.
func laneV1SettlementPureFixture(t *testing.T) (PaidLaneV1OwnerRef, paidlanequote.Quote, billingLaneV1UsageEvidence, billingLaneV1SettlementEvent) {
	t.Helper()
	_, owner := laneV1PlanFixture()
	q := paidlanequote.Quote{Version: 1, Model: "fixture-model", Group: "fixture-group", GroupConfigVersion: 17,
		ChannelID: 1, ModelRatio: 1.25, CompletionRatio: 2, GroupRatio: 1, OutputLimit: 10,
		OutboundDigest: sha256.Sum256([]byte("fixture-outbound"))}
	_, digest, err := paidlanequote.Canonical(q)
	require.NoError(t, err)
	r := PaidLaneV1OwnerRef{RequestID: owner.RequestID, LaneID: owner.LaneID, Epoch: owner.Epoch, Generation: owner.Generation,
		UserID: owner.UserID, TokenID: owner.TokenID, TokenFingerprint: owner.TokenFingerprint, TokenRevision: owner.TokenRevision,
		UserAuthVersion: owner.UserAuthVersion, UserRevision: owner.UserRevision, QuoteDigest: digest, Reserved: 20}
	usage, actual, err := planBillingLaneV1UsageEvidence(r, q, billingLaneV1TerminalUsageProof{OutboundDigest: q.OutboundDigest,
		TerminalResponseDigest: sha256.Sum256([]byte("fixture-native-terminal")), PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3})
	require.NoError(t, err)
	require.Equal(t, 5, actual)
	event := billingLaneV1SettlementEvent{RequestID: r.RequestID, LaneID: r.LaneID, FundingEpoch: r.Epoch, HolderGeneration: r.Generation,
		UserID: r.UserID, TokenID: r.TokenID, ChannelID: q.ChannelID, QuoteDigest: hex.EncodeToString(digest[:]),
		ReservedQuota: 20, ActualQuota: 5, PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3,
		PaidAvailableBefore: 60, PaidAvailableAfter: 75, KeyAvailableBefore: 60, KeyAvailableAfter: 75,
		HeldBefore: 40, HeldAfter: 20, SpentBefore: 0, SpentAfter: 5, OpenBefore: 2, OpenAfter: 1}
	return r, q, usage, event
}

func TestBillingLaneV1SettlementEventExactOriginalBinding(t *testing.T) {
	ref, quote, usage, event := laneV1SettlementPureFixture(t)
	require.True(t, event.matches(ref, quote, usage, 5))
	for _, tc := range []struct {
		name string
		edit func(*billingLaneV1SettlementEvent)
	}{
		{"lane", func(e *billingLaneV1SettlementEvent) { e.LaneID += "-other" }},
		{"epoch", func(e *billingLaneV1SettlementEvent) { e.FundingEpoch++ }},
		{"generation", func(e *billingLaneV1SettlementEvent) { e.HolderGeneration++ }},
		{"original_key", func(e *billingLaneV1SettlementEvent) { e.TokenID++ }},
		{"zero_charge", func(e *billingLaneV1SettlementEvent) { e.ActualQuota = 0 }},
		{"spent_offset", func(e *billingLaneV1SettlementEvent) { e.SpentBefore++ }},
		{"usage", func(e *billingLaneV1SettlementEvent) { e.CompletionTokens++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := event
			tc.edit(&bad)
			require.False(t, bad.matches(ref, quote, usage, bad.ActualQuota))
		})
	}
	actual, err := settleBillingLaneV1Evidence(ref, quote, usage)
	require.NoError(t, err)
	require.Equal(t, 5, actual)
	for _, edit := range []func(*billingLaneV1UsageEvidence){
		func(u *billingLaneV1UsageEvidence) { u.ReviewReason = "reserved_quota_exceeded" },
		func(u *billingLaneV1UsageEvidence) { u.RoundedQuotaDecimal = "0" },
		func(u *billingLaneV1UsageEvidence) { u.RoundedQuotaDecimal = "6" },
		func(u *billingLaneV1UsageEvidence) { u.QuoteDigest = strings.Repeat("a", 64) },
	} {
		bad := usage
		edit(&bad)
		_, err := settleBillingLaneV1Evidence(ref, quote, bad)
		require.Error(t, err)
	}
	quote.GroupRatio = 2
	_, err = settleBillingLaneV1Evidence(ref, quote, usage)
	require.Error(t, err, "a later current quote may not replace the original frozen one")
}

// Hides the embedded fault transaction's Commit/Rollback methods so validate
// sees a non-transactional pool. No SQL may be reached in the cancellation case.
type laneV1SettlementNoTxPool struct{ gorm.ConnPool }

func TestBillingLaneV1SettleRejectsSealedNestedAndCancelledBeforeSQL(t *testing.T) {
	ref, _, _, _ := laneV1SettlementPureFixture(t)
	for _, store := range []*PaidLaneV1Store{nil, {}, {cap: billingLaneV1LabCapability{isolatedFixture: true}}} {
		r, err := store.Settle(context.Background(), ref)
		require.ErrorIs(t, err, errBillingLaneV1Sealed)
		require.Equal(t, PaidLaneV1Receipt{}, r)
	}
	f := &laneV1FaultTx{}
	db := laneV1FaultHandle(t, f, context.Background())
	store := &PaidLaneV1Store{db: db, cap: billingLaneV1LabCapability{isolatedFixture: true}}
	r, err := store.Settle(context.Background(), ref)
	require.ErrorIs(t, err, errBillingLaneV1Sealed)
	require.Empty(t, f.commands, "reject caller outer transaction before any SQL/lock")
	require.Equal(t, PaidLaneV1Receipt{}, r)
	require.False(t, f.committed)
	pool := &laneV1SettlementNoTxPool{ConnPool: f}
	db, err = gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	store.db = db
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, err = store.Settle(ctx, ref)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, PaidLaneV1Receipt{}, r)
	require.Empty(t, f.commands)
}

type laneV1SettlementPGFixture struct {
	tx    *gorm.DB
	cap   billingLaneV1LabCapability
	refs  [2]PaidLaneV1OwnerRef
	quote paidlanequote.Quote
}

// All schema edits, unseals and synthetic rows roll back. The suite's global
// connection must point at a dedicated empty lane fixture, never a live DB.
func laneV1SettlementPostgresFixture(t *testing.T) laneV1SettlementPGFixture {
	return laneV1TerminalPostgresFixture(t, true)
}

func laneV1TerminalPostgresFixture(t *testing.T, dispatch bool) laneV1SettlementPGFixture {
	t.Helper()
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires dedicated PostgreSQL lane fixture")
	}
	require.NotNil(t, DB)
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
	for _, file := range []string{"01-sealed-schema.sql", "02-sealed-lifecycle.sql", "05-sealed-funding.sql", "06-sealed-unused-return.sql", "08-sealed-fresh-owner-gate.sql", "09-sealed-terminal-usage-evidence.sql", "10-sealed-settlement-event.sql", "12-sealed-never-dispatched-cancellation.sql"} {
		source, err := os.ReadFile(filepath.Join("..", "ops", "upgrade", "lane-v1", file))
		require.NoError(t, err)
		var kept []string
		for _, line := range strings.Split(string(source), "\n") {
			if line != "BEGIN;" && line != "COMMIT;" {
				kept = append(kept, line)
			}
		}
		require.NoError(t, tx.Exec(strings.Join(kept, "\n")).Error)
	}
	for _, table := range []string{"controls", "grants", "transfers", "usage_evidence", "settlement_events", "cancellation_events"} {
		require.NoError(t, tx.Exec("ALTER TABLE public.billing_lane_"+table+"_v1 DROP CONSTRAINT billing_lane_"+table+"_v1_sealed").Error)
	}
	require.NoError(t, tx.Exec("ALTER TABLE public.billing_finalizations DROP CONSTRAINT billing_finalizations_lane_v1_sealed").Error)
	require.NoError(t, tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&Option{Key: groupConfigVersionOptionKey, Value: "17"}).Error)
	user := User{Username: "lane-settlement-fixture", AffCode: "lane-settlement-fixture", Status: common.UserStatusEnabled,
		Role: common.RoleCommonUser, Quota: 1000, QuotaPaid: 1000, AuthVersion: 1, CacheRevision: 1}
	require.NoError(t, tx.Create(&user).Error)
	token := Token{UserId: user.Id, Key: "fixture-settlement-not-usable-key", Name: "lane-settlement", Group: "fixture-group",
		Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 1000, UsedQuota: 7, CacheRevision: 1}
	require.NoError(t, tx.Create(&token).Error)
	b := billingLaneV1Binding{LaneID: "fixture-settlement", Epoch: 1, Generation: 1, UserID: user.Id, TokenID: token.Id,
		TokenFingerprint: BillingTokenFingerprint(token.Key), TokenRevision: 1, UserAuthVersion: 1, UserRevision: 1}
	var now int64
	require.NoError(t, tx.Raw("SELECT floor(extract(epoch FROM clock_timestamp()))::bigint").Scan(&now).Error)
	cap := billingLaneV1LabCapability{isolatedFixture: true}
	_, _, err := fundPaidLaneGrantV1Tx(tx, cap, b, "fixture-settlement-fund", 100, now+3600)
	require.NoError(t, err)
	_, q, _, _ := laneV1SettlementPureFixture(t)
	raw, digest, err := paidlanequote.Canonical(q)
	require.NoError(t, err)
	f := laneV1SettlementPGFixture{tx: tx, cap: cap, quote: q}
	for i, id := range []string{"fixture-settlement-one", "fixture-settlement-two"} {
		_, _, err := reserveBillingLaneV1OwnerTx(tx, cap, b, id, 20, raw, digest, "127.0.0.1")
		require.NoError(t, err)
		ref := PaidLaneV1OwnerRef{RequestID: id, LaneID: b.LaneID, Epoch: b.Epoch, Generation: b.Generation,
			UserID: b.UserID, TokenID: b.TokenID, TokenFingerprint: b.TokenFingerprint, TokenRevision: b.TokenRevision,
			UserAuthVersion: b.UserAuthVersion, UserRevision: b.UserRevision, QuoteDigest: digest, Reserved: 20}
		if dispatch {
			_, prepared, err := markBillingLaneV1DispatchTx(tx, cap, ref, q.OutboundDigest, "127.0.0.1")
			require.NoError(t, err)
			require.True(t, prepared)
		}
		f.refs[i] = ref
	}
	return f
}

func (f laneV1SettlementPGFixture) observe(t *testing.T, ref PaidLaneV1OwnerRef, tokens int) {
	t.Helper()
	r, err := observeBillingLaneV1TerminalUsageTx(f.tx, f.cap, ref, billingLaneV1TerminalUsageProof{OutboundDigest: f.quote.OutboundDigest,
		TerminalResponseDigest: sha256.Sum256([]byte("fixture-terminal-" + ref.RequestID)), PromptTokens: tokens, CompletionTokens: 1, TotalTokens: tokens + 1})
	require.NoError(t, err)
	require.False(t, r.Committed)
}

func (f laneV1SettlementPGFixture) assertMoney(t *testing.T, available, held, spent, open int) {
	t.Helper()
	g, err := lockBillingLaneV1GrantTx(f.tx, f.refs[0].binding())
	require.NoError(t, err)
	require.Equal(t, available, g.PaidAvailable)
	require.Equal(t, available, g.KeyAvailable)
	require.Equal(t, held, g.Held)
	require.Equal(t, spent, g.Spent)
	require.Equal(t, open, g.OpenRequests)
	var u User
	var key Token
	require.NoError(t, f.tx.First(&u, f.refs[0].UserID).Error)
	require.NoError(t, f.tx.First(&key, f.refs[0].TokenID).Error)
	require.Equal(t, 900, u.QuotaPaid)
	require.Equal(t, 900, key.RemainQuota)
	require.Equal(t, 7, key.UsedQuota, "settlement events are not live counter projection")
}

func TestBillingLaneV1SettlementPostgresSingleRequestAndExactReplay(t *testing.T) {
	f := laneV1SettlementPostgresFixture(t)
	for _, r := range f.refs {
		f.observe(t, r, 2)
	}
	// Later policy and revoked credentials cannot reprice already-dispatched work.
	require.NoError(t, f.tx.Model(&Option{}).Where("key=?", groupConfigVersionOptionKey).Update("value", "18").Error)
	require.NoError(t, f.tx.Model(&Token{}).Where("id=?", f.refs[0].TokenID).Update("status", common.TokenStatusDisabled).Error)
	r, err := settleBillingLaneV1ObservedTx(f.tx, f.cap, f.refs[0])
	require.NoError(t, err)
	require.False(t, r.Committed)
	require.False(t, r.Replayed)
	require.Equal(t, 5, r.Actual)
	require.Equal(t, f.refs[0].RequestID, r.AccountingEventID)
	f.assertMoney(t, 75, 20, 5, 1)
	again, err := settleBillingLaneV1ObservedTx(f.tx, f.cap, f.refs[0])
	require.NoError(t, err)
	require.True(t, again.Replayed)
	require.False(t, again.Committed)
	require.Equal(t, r.AccountingEventID, again.AccountingEventID)
	// A successful inner savepoint retains the latch in its outer transaction.
	_, err = settleBillingLaneV1ObservedTx(f.tx, f.cap, f.refs[1])
	require.ErrorContains(t, err, "one original request per outer transaction")
	f.assertMoney(t, 75, 20, 5, 1)
	var count int64
	require.NoError(t, f.tx.Table("public.billing_lane_settlement_events_v1").Count(&count).Error)
	require.EqualValues(t, 1, count)
	// Deferred checks are forced now; this fixture still does NOT commit.
	require.NoError(t, f.tx.Exec("SET CONSTRAINTS ALL IMMEDIATE").Error)
}

func TestBillingLaneV1SettlementPostgresUnknownReviewAndCancellationKeepHolds(t *testing.T) {
	f := laneV1SettlementPostgresFixture(t)
	require.NoError(t, f.tx.Table("public.billing_finalizations").Where("request_id=?", f.refs[0].RequestID).Update("state", "lane_unknown_v1").Error)
	f.observe(t, f.refs[1], 30) // over reserve cannot be settled
	_, err := settleBillingLaneV1ObservedTx(f.tx, f.cap, f.refs[0])
	require.Error(t, err)
	_, err = settleBillingLaneV1ObservedTx(f.tx, f.cap, f.refs[1])
	require.Error(t, err)
	f.assertMoney(t, 60, 40, 0, 2)
	// Cancelled queries have no authority to release unknown holds.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, err := settleBillingLaneV1ObservedTx(f.tx.WithContext(ctx), f.cap, f.refs[0])
	require.Error(t, err)
	require.Equal(t, PaidLaneV1Receipt{}, r)
	f.assertMoney(t, 60, 40, 0, 2)
	var n int64
	require.NoError(t, f.tx.Table("public.billing_lane_settlement_events_v1").Count(&n).Error)
	require.Zero(t, n)
}

func TestBillingLaneV1SettlementPostgresMonotoneOffsetConstraint(t *testing.T) {
	f := laneV1SettlementPostgresFixture(t)
	for _, r := range f.refs {
		f.observe(t, r, 2)
	}
	// Constraint-only probe. In this rollback-only isolated fixture, omit only
	// the BEFORE prepare trigger so UNIQUE is tested independently of the
	// one-request latch. No production schema or trusted-writer claim follows.
	require.NoError(t, f.tx.Exec("ALTER TABLE public.billing_lane_settlement_events_v1 DISABLE TRIGGER billing_lane_settlement_event_prepare_v1").Error)
	_, _, _, e := laneV1SettlementPureFixture(t)
	e.RequestID, e.LaneID, e.FundingEpoch, e.HolderGeneration = f.refs[0].RequestID, f.refs[0].LaneID, f.refs[0].Epoch, f.refs[0].Generation
	e.UserID, e.TokenID = f.refs[0].UserID, f.refs[0].TokenID
	e.QuoteDigest = hex.EncodeToString(f.refs[0].QuoteDigest[:])
	require.NoError(t, f.tx.Table("public.billing_lane_settlement_events_v1").Create(&e).Error)
	e.RequestID = f.refs[1].RequestID
	err := withBillingLaneV1Savepoint(f.tx, func(tx *gorm.DB) error { return tx.Table("public.billing_lane_settlement_events_v1").Create(&e).Error })
	require.ErrorContains(t, err, "23505", "two owners cannot claim one spent_before offset")
	// An adjacent strictly-positive offset is not spuriously banned by UNIQUE.
	e.PaidAvailableBefore, e.PaidAvailableAfter = 75, 90
	e.KeyAvailableBefore, e.KeyAvailableAfter = 75, 90
	e.HeldBefore, e.HeldAfter, e.OpenBefore, e.OpenAfter = 20, 0, 1, 0
	e.SpentBefore, e.SpentAfter = 5, 10
	require.NoError(t, f.tx.Table("public.billing_lane_settlement_events_v1").Create(&e).Error)
	// Prepared orphan events must still fail the deferred terminal proof.
	err = withBillingLaneV1Savepoint(f.tx, func(tx *gorm.DB) error { return tx.Exec("SET CONSTRAINTS ALL IMMEDIATE").Error })
	require.Error(t, err)
	// Cleanup rolls everything back; no fake terminal row is manufactured.
}

// A failed inner request releases both its locks and its new binding. Only a
// successful prepared settlement prevents a second owner in the same outer tx.
func TestBillingLaneV1SettlementPostgresFailedFirstAllowsSecond(t *testing.T) {
	f := laneV1SettlementPostgresFixture(t)
	f.observe(t, f.refs[1], 2)
	_, err := settleBillingLaneV1ObservedTx(f.tx, f.cap, f.refs[0])
	require.Error(t, err, "a dispatched owner without terminal evidence cannot settle")
	r, err := settleBillingLaneV1ObservedTx(f.tx, f.cap, f.refs[1])
	require.NoError(t, err, "rolled-back first request must not strand the transaction latch")
	require.False(t, r.Committed)
	f.assertMoney(t, 75, 20, 5, 1)
	require.NoError(t, f.tx.Exec("SET CONSTRAINTS ALL IMMEDIATE").Error)
}
