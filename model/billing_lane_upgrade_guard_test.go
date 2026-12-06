package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLaneUpgradePreflightPreservesFreshAndEmptyPreparedSchema(t *testing.T) {
	db := nonAgentPreflightFixture(t)
	for range 2 {
		require.NoError(t, CheckUnsupportedBillingLaneState(db))
	}
	require.NoError(t, db.Exec("CREATE TABLE billing_lane_grants_v1 (id integer); CREATE TABLE billing_finalizations (source text, state text)").Error)
	require.NoError(t, db.Exec("INSERT INTO billing_finalizations VALUES ('wallet', 'held_v2')").Error)
	for range 2 {
		require.NoError(t, CheckUnsupportedBillingLaneState(db))
	}
	var count int64
	require.NoError(t, db.Table("billing_finalizations").Count(&count).Error)
	assert.EqualValues(t, 1, count)
}

func TestLaneUpgradePreflightRejectsRetainedAndOrphanedAccounting(t *testing.T) {
	for _, tc := range []struct{ name, table, ddl string }{
		{"grant", "billing_lane_grants_v1", "CREATE TABLE billing_lane_grants_v1 (id integer); INSERT INTO billing_lane_grants_v1 VALUES (1)"},
		{"unknown lane version", "billing_lane_future_v2", "CREATE TABLE billing_lane_future_v2 (id integer); INSERT INTO billing_lane_future_v2 VALUES (1)"},
		{"orphan owner", "billing_finalizations", "CREATE TABLE billing_finalizations (source text, state text); INSERT INTO billing_finalizations VALUES ('lane_paid_v1','lane_held_v1')"},
		{"inconsistent source", "billing_finalizations", "CREATE TABLE billing_finalizations (source text, state text); INSERT INTO billing_finalizations VALUES ('wallet','lane_unknown_v1')"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := nonAgentPreflightFixture(t)
			require.NoError(t, db.Exec(tc.ddl).Error)
			for range 2 {
				_, err := AgentSimpleCutoverPreflight(db)
				require.ErrorIs(t, err, ErrUnsupportedBillingLaneState)
			}
			var count int64
			require.NoError(t, db.Table(tc.table).Count(&count).Error)
			assert.EqualValues(t, 1, count, "upgrade refusal must preserve the original accounting")
		})
	}
}

func TestLaneUpgradePreflightRejectsFilteredAccounting(t *testing.T) {
	for _, ddl := range []string{
		`CREATE TABLE billing_lane_hidden_v1 (id integer);
INSERT INTO billing_lane_hidden_v1 VALUES (1);
ALTER TABLE billing_lane_hidden_v1 ENABLE ROW LEVEL SECURITY;
ALTER TABLE billing_lane_hidden_v1 FORCE ROW LEVEL SECURITY;
CREATE POLICY hidden ON billing_lane_hidden_v1 USING (false)`,
		`CREATE TABLE fixture_records (id integer);
INSERT INTO fixture_records VALUES (1);
CREATE VIEW billing_lane_hidden_v1 AS SELECT * FROM fixture_records WHERE false`,
	} {
		db := nonAgentPreflightFixture(t)
		require.NoError(t, db.Exec(ddl).Error)
		var visible int64
		require.NoError(t, db.Table("billing_lane_hidden_v1").Count(&visible).Error)
		require.Zero(t, visible, "fixture must actually hide its retained row")
		require.ErrorIs(t, CheckUnsupportedBillingLaneState(db), ErrUnsupportedBillingLaneState)
	}
}

func TestLaneUpgradePreflightCannotHidePublicGrantWithSearchPath(t *testing.T) {
	db := nonAgentPreflightFixture(t)
	require.NoError(t, db.Exec("CREATE TABLE public.billing_lane_search_path_v1 (id integer); INSERT INTO public.billing_lane_search_path_v1 VALUES (1)").Error)
	t.Cleanup(func() { require.NoError(t, db.Exec("DROP TABLE public.billing_lane_search_path_v1").Error) })
	require.ErrorIs(t, CheckUnsupportedBillingLaneState(db), ErrUnsupportedBillingLaneState)
}
