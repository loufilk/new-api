package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

const testSnapshotUnix = 1800000000

func fixtureHistoryRow(id, state, source string, ageDays int64) inventoryRow {
	updated := int64(testSnapshotUnix) - ageDays*secondsInDay
	created, next, logs := updated-60, int64(0), int64(0)
	binding, recovery := false, false
	return inventoryRow{requestID: &id, state: &state, source: &source, created: &created, updated: &updated,
		next: &next, logRetry: &logs, taskBinding: &binding, recovery: &recovery}
}

func TestInventoryAnonymousTerminalAgeAndBlockers(t *testing.T) {
	s, err := newInventoryScanner(testSnapshotUnix)
	require.NoError(t, err)
	old := fixtureHistoryRow("private-wallet-id", "settled", "wallet", 400)
	*old.logRetry = testSnapshotUnix + 60
	sub := fixtureHistoryRow("private-subscription-id", "settled", "subscription", 60)
	refund := fixtureHistoryRow("private-refund-id", "refunded", "wallet", 95)
	future := fixtureHistoryRow("future-fixture", "settled", "wallet", -1)
	unknownAge := fixtureHistoryRow("missing-time-fixture", "settled", "wallet", 0)
	unknownAge.updated = nil
	active := fixtureHistoryRow("private-active-id", "task_owned", "subscription", 450)
	*active.taskBinding = true
	*active.recovery = true
	other := fixtureHistoryRow("", "internal-future-state", "private-unrecognised-source", 0)
	lane := fixtureHistoryRow("lane-owner", "lane_settled_v1", "wallet", 500)
	require.NoError(t, s.applyPage([]inventoryRow{old, sub, refund, active, other, lane, future, unknownAge}))
	r := s.report
	require.Equal(t, 8, r.Rows)
	require.True(t, r.SnapshotExhausted)
	require.False(t, r.BoundedPrefixOnly)
	require.Equal(t, inventoryStates{Settled: 4, Refunded: 1, TaskOwned: 1, LaneOwner: 1, OtherOrUnknown: 1}, r.States)
	require.Equal(t, inventoryAges{Days30To89: 1, Days90To364: 1, AtLeast365: 1, Unknown: 2}, r.TerminalLastUpdateAgeProxy)
	require.Equal(t, inventoryBlockers{OpenOrUnknownOwner: 3, SubscriptionOwnerIncluded: 2, TaskBinding: 1, LogRetry: 1, RecoveryPayloadPresent: 1, NullFields: 1, InvalidID: 1, InvalidTime: 1}, r.Blockers)
	require.False(t, r.ArchiveAuthorized)
	require.False(t, r.DeletionAuthorized)
	raw, err := common.Marshal(r)
	require.NoError(t, err)
	for _, private := range []string{"private-wallet-id", "private-subscription-id", "private-refund-id", "private-active-id", "internal-future-state", "private-unrecognised-source", "future-fixture", "missing-time-fixture"} {
		require.NotContains(t, string(raw), private)
	}
	require.Contains(t, string(raw), `"archive_authorized":false`)
	require.Contains(t, string(raw), `"deletion_authorized":false`)
	require.Contains(t, string(raw), `"settled_refunded_last_update_age_proxy"`)
}

func TestInventoryKeysetLookaheadAndMaximumPrefix(t *testing.T) {
	for _, extra := range []int{0, 1} {
		s, err := newInventoryScanner(testSnapshotUnix)
		require.NoError(t, err)
		rows := make([]inventoryRow, inventoryRowLimit+extra)
		for i := range rows {
			rows[i] = fixtureHistoryRow(fmt.Sprintf("fx-%04d", i), "held_v2", "wallet", 0)
		}
		for !s.finished {
			before := s.report.Rows
			page := rows[before:min(before+s.nextLimit(), len(rows))]
			require.NoError(t, s.applyPage(page))
			require.True(t, s.hasCursor)
			require.Equal(t, fmt.Sprintf("fx-%04d", s.report.Rows-1), s.cursor, "lookahead is never the cursor")
		}
		require.Equal(t, inventoryRowLimit, s.report.Rows)
		require.Equal(t, inventoryRowLimit/inventoryPageLimit, s.report.Pages)
		require.Equal(t, inventoryRowLimit, s.report.States.Held)
		require.Equal(t, extra == 0, s.report.SnapshotExhausted)
		require.Equal(t, extra == 1, s.report.BoundedPrefixOnly)
		require.Zero(t, s.nextLimit())
	}
	// A legacy empty ID is part of the first page, not a start sentinel.
	s, err := newInventoryScanner(testSnapshotUnix)
	require.NoError(t, err)
	require.NoError(t, s.applyPage([]inventoryRow{fixtureHistoryRow("", "held_v2", "wallet", 0)}))
	require.True(t, s.hasCursor)
	require.Equal(t, "", s.cursor)
	require.Equal(t, 1, s.report.Blockers.InvalidID)
}

func TestInventoryRejectsInvalidPagingEvidence(t *testing.T) {
	good := fixtureHistoryRow("fixture", "held_v2", "wallet", 0)
	null := good
	null.requestID = nil
	for _, page := range [][]inventoryRow{{good, good}, {null}, make([]inventoryRow, inventoryPageLimit+2)} {
		s, err := newInventoryScanner(testSnapshotUnix)
		require.NoError(t, err)
		require.ErrorIs(t, s.applyPage(page), errInventory)
		require.False(t, s.report.SnapshotExhausted)
	}
}

func TestInventoryEmptySnapshotAndReceiptByteLimit(t *testing.T) {
	s, err := newInventoryScanner(testSnapshotUnix)
	require.NoError(t, err)
	require.NoError(t, s.applyPage(nil))
	require.True(t, s.report.SnapshotExhausted)
	require.Zero(t, s.report.Rows)
	require.False(t, s.report.ArchiveAuthorized)
	require.False(t, s.report.DeletionAuthorized)
	require.ErrorIs(t, s.applyPage(nil), errInventory)

	s, err = newInventoryScanner(testSnapshotUnix)
	require.NoError(t, err)
	require.NoError(t, s.applyPage([]inventoryRow{
		fixtureHistoryRow(strings.Repeat("a", 64), "settled", "wallet", 1),
		fixtureHistoryRow(strings.Repeat("界", 22), "settled", "wallet", 1),
		fixtureHistoryRow(" surrounding ", "settled", "wallet", 1),
	}))
	require.Equal(t, 2, s.report.Blockers.InvalidID)
}

func TestInventoryAgeBucketsAreOnlyLastUpdateProxies(t *testing.T) {
	for _, tc := range []struct {
		age  int64
		want inventoryAges
	}{
		{0, inventoryAges{Under30: 1}},
		{29, inventoryAges{Under30: 1}},
		{30, inventoryAges{Days30To89: 1}},
		{89, inventoryAges{Days30To89: 1}},
		{90, inventoryAges{Days90To364: 1}},
		{364, inventoryAges{Days90To364: 1}},
		{365, inventoryAges{AtLeast365: 1}},
	} {
		t.Run(fmt.Sprint(tc.age), func(t *testing.T) {
			s, err := newInventoryScanner(testSnapshotUnix)
			require.NoError(t, err)
			require.NoError(t, s.applyPage([]inventoryRow{fixtureHistoryRow("fixture", "settled", "wallet", tc.age)}))
			require.Equal(t, tc.want, s.report.TerminalLastUpdateAgeProxy)
			require.False(t, s.report.ArchiveAuthorized)
		})
	}
	s, err := newInventoryScanner(testSnapshotUnix)
	require.NoError(t, err)
	invalid := fixtureHistoryRow("bad-chronology", "refunded", "wallet", 60)
	*invalid.created = *invalid.updated + 1
	require.NoError(t, s.applyPage([]inventoryRow{invalid}))
	require.Equal(t, inventoryAges{Unknown: 1}, s.report.TerminalLastUpdateAgeProxy)
	require.Equal(t, 1, s.report.Blockers.InvalidTime)
}

func TestInventoryPlanOnlyAcceptsForwardCanonicalPrimaryIndex(t *testing.T) {
	const first = `[{"Plan":{"Node Type":"Limit","Plans":[{"Node Type":"Index Scan","Schema":"public","Relation Name":"billing_finalizations","Index Name":"billing_finalizations_pkey","Scan Direction":"Forward"}]}}]`
	const index = "billing_finalizations_pkey"
	require.True(t, planMatchesInventoryIndex([]byte(first), index, false))
	next := strings.Replace(first, `"Scan Direction":"Forward"`, `"Scan Direction":"Forward","Index Cond":"fixed fixture condition"`, 1)
	require.True(t, planMatchesInventoryIndex([]byte(next), index, true))
	require.False(t, planMatchesInventoryIndex([]byte(first), index, true))
	require.False(t, planMatchesInventoryIndex([]byte(next), index, false))
	for _, altered := range []string{
		strings.Replace(first, "Index Scan", "Seq Scan", 1),
		strings.Replace(first, "Index Scan", "Bitmap Heap Scan", 1),
		strings.Replace(first, `"Node Type":"Limit"`, `"Node Type":"Sort"`, 1),
		strings.Replace(first, `"public"`, `"different_schema"`, 1),
		strings.Replace(first, index, "unverified_idx", 1),
		strings.Replace(first, "Forward", "Backward", 1),
		strings.Replace(first, `"Scan Direction":"Forward"`, `"Scan Direction":"Forward","Filter":"other"`, 1),
		strings.Replace(first, `"Scan Direction":"Forward"`, `"Scan Direction":"Forward","Plans":[{}]`, 1),
		strings.Replace(first, `"Node Type":"Limit"`, `"Node Type":"Limit","InitPlan":[]`, 1),
		strings.Replace(first, `"Scan Direction":"Forward"`, `"Scan Direction":"Forward","Recheck Cond":"other"`, 1),
		`{"Plan":{}}`,
		strings.Repeat(" ", 16385),
	} {
		require.False(t, planMatchesInventoryIndex([]byte(altered), index, false))
	}
}

func TestInventoryConfigRejectsExternalProcessConfigurationWithoutDial(t *testing.T) {
	for _, env := range [][]string{{"PGHOST=fixture"}, {"PGSERVICE=fixture"}, {"PGPASSFILE=fixture"}, {"PGOPTIONS=fixture"}, {"PGHOST="}, {"pgservicefile=fixture"}, {"SQL_DSN=fixture"}} {
		cfg, err := inventoryPGConfig(env, "fixture-only", "non-certificate", strings.Repeat("1", 64))
		require.Nil(t, cfg)
		require.ErrorIs(t, err, errInventory)
	}
	cfg, err := inventoryPGConfig(nil, "fixture-only", "non-certificate", strings.Repeat("1", 64))
	require.Nil(t, cfg)
	require.ErrorIs(t, err, errInventory)
}
