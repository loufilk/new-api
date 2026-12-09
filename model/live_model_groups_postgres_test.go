package model

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// All fixture data and schema changes stay in this transaction's temp schema.
func withLiveGroupFixture(t testing.TB) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires isolated TEST_POSTGRES_DSN")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	tx := db.Begin()
	require.NoError(t, tx.Error)
	prior := DB
	DB = tx
	t.Cleanup(func() {
		DB = prior
		assert.NoError(t, tx.Rollback().Error)
		assert.NoError(t, pool.Close())
	})
	for _, stmt := range []string{
		"SET LOCAL search_path = pg_temp",
		"CREATE TEMP TABLE channels(id integer PRIMARY KEY, type integer NOT NULL, status integer NOT NULL)",
		`CREATE TEMP TABLE abilities("group" varchar(64), model varchar(255), channel_id int, enabled boolean, priority bigint, weight bigint, tag varchar(255), PRIMARY KEY("group",model,channel_id))`,
		"INSERT INTO channels SELECT n,1,1 FROM generate_series(1,8) n",
		"INSERT INTO channels VALUES (9,1,2)",
	} {
		require.NoError(t, tx.Exec(stmt).Error)
	}
	return tx
}

func TestLiveGroupProjections(t *testing.T) {
	tx := withLiveGroupFixture(t)
	require.NoError(t, tx.Exec(`INSERT INTO abilities ("group",model,channel_id,enabled) VALUES
    ('A','z',1,true), ('A','z',2,true), ('A','Z',1,true), ('A','é',1,true), ('A',U&'e\0301',1,true),
    ('A','z ',1,true), ('a','z',1,true), ('a','disabled',1,false), ('a','offline',9,true),
    ('orphan','missing-channel',10,true), ('offline','hidden',9,true), ('outside','private',1,true)`).Error)
	groups := []string{"A", "a", "A", "empty", "offline", "orphan"}
	available, err := LiveChannelGroups(t.Context(), groups)
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"A": true, "a": true}, available)
	models, err := LiveModelNamesByGroup(t.Context(), groups)
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"A": {"Z", "e\u0301", "z", "z ", "é"}, "a": {"z"}, "empty": {}, "offline": {}, "orphan": {}}, models)
	// Changes inside the transaction are visible to the very next read.
	require.NoError(t, tx.Exec("UPDATE channels SET status=2 WHERE id IN (1,2)").Error)
	available, err = LiveChannelGroups(t.Context(), groups)
	require.NoError(t, err)
	assert.Empty(t, available)
	models, err = LiveModelNamesByGroup(t.Context(), groups)
	require.NoError(t, err)
	for _, group := range groups {
		assert.Equal(t, []string{}, models[group])
	}

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	available, err = LiveChannelGroups(cancelled, nil)
	require.NoError(t, err)
	assert.NotNil(t, available)
	assert.Empty(t, available)
	models, err = LiveModelNamesByGroup(cancelled, nil)
	require.NoError(t, err)
	assert.NotNil(t, models)
	assert.Empty(t, models)
	_, err = LiveChannelGroups(cancelled, groups)
	assert.ErrorIs(t, err, context.Canceled)
	_, err = LiveModelNamesByGroup(cancelled, groups)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestLivePublicLineMembershipUsesCurrentVisibility(t *testing.T) {
	tx := withLiveGroupFixture(t)
	require.NoError(t, tx.Exec("CREATE TEMP TABLE models(model_name text, name_rule int, status int, deleted_at timestamptz)").Error)
	require.NoError(t, tx.Exec(`INSERT INTO abilities ("group",model,channel_id,enabled) VALUES ('a','prefix-visible',1,true), ('a','prefix-hidden',2,true),('b','prefix-hidden',1,true),('private','only-private',1,true)`).Error)
	require.NoError(t, tx.Exec("INSERT INTO models VALUES ('prefix-',?,2,NULL),('prefix-visible',?,1,NULL)", NameRulePrefix, NameRuleExact).Error)
	groups := []string{"a", "b", "empty"}
	live, err := LivePublicLineModelMembership(t.Context(), groups)
	require.NoError(t, err)
	assert.Equal(t, map[string]map[string]bool{"a": {"prefix-visible": true}}, live)
	require.NoError(t, tx.Exec("UPDATE models SET status=2 WHERE name_rule=?", NameRuleExact).Error)
	live, err = LivePublicLineModelMembership(t.Context(), groups)
	require.NoError(t, err)
	assert.Empty(t, live)
}

func BenchmarkLiveGroupProjections(b *testing.B) {
	tx := withLiveGroupFixture(b)
	for _, size := range []int{8, 1024} {
		b.Run(fmt.Sprintf("models_%d", size), func(b *testing.B) {
			require.NoError(b, tx.Exec("TRUNCATE abilities").Error)
			require.NoError(b, tx.Exec(`INSERT INTO abilities ("group",model,channel_id,enabled)
        SELECT 'g'||g,'model-'||m,c,true FROM generate_series(1,4) g CROSS JOIN generate_series(1,?::int) m CROSS JOIN generate_series(1,8) c`, size).Error)
			require.NoError(b, tx.Exec("ANALYZE abilities").Error)
			require.NoError(b, tx.Exec("ANALYZE channels").Error)
			groups := []string{"g1", "g2", "g3", "g4", "empty"}
			b.Run("availability_before", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					rows, err := GetEnabledAbilitiesWithChannelsForGroups(groups)
					if err != nil {
						b.Fatal(err)
					}
					live := map[string]bool{}
					for _, r := range rows {
						live[r.Group] = true
					}
					if len(live) != 4 {
						b.Fatal("invalid availability")
					}
				}
			})
			b.Run("availability_after", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					live, err := LiveChannelGroups(b.Context(), groups)
					if err != nil || len(live) != 4 {
						b.Fatalf("availability: %v", err)
					}
				}
			})
			b.Run("catalogue_before", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					rows, err := GetEnabledAbilitiesWithChannelsForGroups(groups)
					if err != nil {
						b.Fatal(err)
					}
					unique := map[string]map[string]struct{}{}
					for _, r := range rows {
						if unique[r.Group] == nil {
							unique[r.Group] = map[string]struct{}{}
						}
						unique[r.Group][r.Model] = struct{}{}
					}
					names := map[string][]string{}
					for _, g := range groups {
						names[g] = slices.Sorted(maps.Keys(unique[g]))
					}
					if len(names["g1"]) != size {
						b.Fatal("invalid catalogue")
					}
				}
			})
			b.Run("catalogue_after", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					names, err := LiveModelNamesByGroup(b.Context(), groups)
					if err != nil || len(names["g1"]) != size {
						b.Fatalf("catalogue: %v", err)
					}
				}
			})
		})
	}
}
