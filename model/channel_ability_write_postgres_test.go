package model

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestChannelAbilityWritesPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	require.NoError(t, db.Connection(func(conn *gorm.DB) error {
		conn = conn.Session(&gorm.Session{NewDB: true})
		before, dialect := DB, common.MainDatabaseType()
		DB = conn
		common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
		initCol()
		defer func() { DB = before; common.SetMainDatabaseType(dialect); initCol() }()
		require.NoError(t, conn.Exec("SET search_path = pg_temp").Error)
		require.NoError(t, conn.Exec("CREATE TEMP TABLE options (key text PRIMARY KEY,value text)").Error)
		require.NoError(t, conn.Exec(`CREATE TEMP TABLE abilities ("group" text, model text CHECK (model <> 'reject-after-first-batch'),
            channel_id bigint,enabled boolean,priority bigint,weight bigint,tag text,PRIMARY KEY ("group",model,channel_id))`).Error)
		require.NoError(t, conn.Exec(`CREATE TEMP TABLE channels(id bigint PRIMARY KEY, type bigint DEFAULT 1,status bigint DEFAULT 1,"group" text,models text,priority bigint,weight bigint,tag text,model_mapping text)`).Error)
		require.NoError(t, conn.AutoMigrate(&SystemSyncTopic{}, &SystemTask{}))
		type pair struct{ Group, Model string }
		read := func(t *testing.T, id int) []pair {
			t.Helper()
			var rows []pair
			require.NoError(t, conn.Table("abilities").Select(`"group",model`).Where("channel_id=?", id).Scan(&rows).Error)
			return rows
		}
		t.Run("exact pairs and idempotent append", func(t *testing.T) {
			ch := &Channel{Id: 1, Status: common.ChannelStatusEnabled, Group: "A|B,A,A", Models: "C,B|C,C"}
			want := []pair{{"A|B", "C"}, {"A|B", "B|C"}, {"A", "C"}, {"A", "B|C"}}
			require.NoError(t, ch.AddAbilities(nil))
			require.NoError(t, ch.AddAbilities(nil))
			assert.ElementsMatch(t, want, read(t, 1))
			ch.Status = common.ChannelStatusManuallyDisabled
			require.NoError(t, ch.AddAbilities(nil))
			var count int64
			require.NoError(t, conn.Table("abilities").Where("channel_id=1 AND enabled").Count(&count).Error)
			assert.EqualValues(t, 4, count)
			require.NoError(t, ch.UpdateAbilities(nil))
			assert.ElementsMatch(t, want, read(t, 1))
			require.NoError(t, conn.Table("abilities").Where("channel_id=1 AND enabled").Count(&count).Error)
			assert.Zero(t, count)
		})
		t.Run("original splitting and empty replacement", func(t *testing.T) {
			ch := &Channel{Id: 2, Group: "default", Models: ",alpha,"}
			require.NoError(t, ch.AddAbilities(nil))
			assert.ElementsMatch(t, []pair{{"default", "alpha"}, {"default", ""}}, read(t, 2))
			require.NoError(t, ch.UpdateAbilities(nil))
			assert.Equal(t, []pair{{"default", "alpha"}}, read(t, 2))
			ch.Models = ""
			require.NoError(t, ch.UpdateAbilities(nil))
			assert.Empty(t, read(t, 2))
		})
		t.Run("failed second batch restores previous catalogue", func(t *testing.T) {
			ch := &Channel{Id: 3, Group: "default", Models: "original"}
			require.NoError(t, ch.AddAbilities(nil))
			var names []string
			for i := range 51 {
				names = append(names, fmt.Sprintf("model-%d", i))
			}
			ch.Models = strings.Join(names, ",") + ",reject-after-first-batch"
			require.Error(t, ch.UpdateAbilities(nil))
			assert.Equal(t, []pair{{"default", "original"}}, read(t, 3))
			ch.Models = strings.Join(names, ",")
			require.NoError(t, ch.UpdateAbilities(nil))
			assert.Len(t, read(t, 3), 51)
		})
		t.Run("insert panic rolls back and propagates", func(t *testing.T) {
			ch := &Channel{Id: 4, Group: "default", Models: "original"}
			require.NoError(t, ch.AddAbilities(nil))
			ch.Models = "replacement"
			name := "test:channel_ability_insert_abort"
			require.NoError(t, conn.Callback().Create().Before("gorm:create").Register(name, func(tx *gorm.DB) {
				if tx.Statement.Table == "abilities" {
					panic("synthetic interruption")
				}
			}))
			defer conn.Callback().Create().Remove(name)
			assert.PanicsWithValue(t, "synthetic interruption", func() { _ = ch.UpdateAbilities(nil) })
			assert.Equal(t, []pair{{"default", "original"}}, read(t, 4))
		})
		t.Run("repair preserves failed channel and removes orphan rows", func(t *testing.T) {
			routeBenchmarkCache(t)
			aliasView := taskAliasViewPtr.Load()
			t.Cleanup(func() { taskAliasViewPtr.Store(aliasView) })
			require.NoError(t, conn.Exec(`INSERT INTO channels(id,"group",models) VALUES (11,'default,default','keep,keep,extra,reject-after-first-batch'), (12,'default','fresh,fresh')`).Error)
			require.NoError(t, conn.Exec(`INSERT INTO abilities("group",model,channel_id,enabled) VALUES ('default','keep',11,true),('default','old',12,true),('default','orphan',999,true)`).Error)
			success, failed, err := FixAbility()
			require.NoError(t, err)
			assert.Equal(t, 1, success)
			assert.Equal(t, 1, failed)
			assert.Equal(t, []pair{{"default", "keep"}}, read(t, 11))
			assert.Equal(t, []pair{{"default", "fresh"}}, read(t, 12))
			assert.Empty(t, read(t, 999))
			assert.Equal(t, []int{11}, group2model2channels["default"]["keep"])
			assert.Empty(t, group2model2channels["default"]["extra"])
			assert.Empty(t, group2model2channels["default"]["old"])
			require.NoError(t, conn.Exec(`UPDATE channels SET models='keep,extra' WHERE id=11`).Error)
			success, failed, err = FixAbility()
			require.NoError(t, err)
			assert.Equal(t, 2, success)
			assert.Zero(t, failed)
			assert.ElementsMatch(t, []pair{{"default", "keep"}, {"default", "extra"}}, read(t, 11))
			require.NoError(t, conn.Exec(`UPDATE abilities SET enabled=false WHERE model='extra'`).Error)
			require.NoError(t, RefreshChannelCache(t.Context()))
			got, err := GetRandomSatisfiedChannel("default", "extra", 0, nil)
			require.NoError(t, err)
			assert.Nil(t, got)
			common.MemoryCacheEnabled = false
			require.True(t, IsChannelEnabledForGroupModel("default", "fresh", 12))
			require.NoError(t, conn.Exec(`UPDATE channels SET status=2 WHERE id=12`).Error)
			assert.False(t, IsChannelEnabledForGroupModel("default", "fresh", 12))
			common.MemoryCacheEnabled = true
			got, err = GetChannel("default", "fresh", 0, nil)
			require.NoError(t, err)
			assert.Nil(t, got)
			require.NoError(t, conn.Exec("DELETE FROM channels").Error)
			success, failed, err = FixAbility()
			require.NoError(t, err)
			assert.Zero(t, success)
			assert.Zero(t, failed)
			assert.Empty(t, group2model2channels)
			assert.Empty(t, read(t, 11))
		})

		t.Run("tag edits keep the original scope and commit atomically", func(t *testing.T) {
			require.NoError(t, conn.Exec(`INSERT INTO channels(id,"group",models,priority,weight,tag) VALUES (21,'g','original',1,5,'source'),(22,'g','existing',2,7,'destination')`).Error)
			require.NoError(t, conn.Exec(`INSERT INTO abilities(channel_id,"group",model,priority,weight,tag,enabled) VALUES (21,'g','original',1,5,'source',true),(22,'g','existing',2,7,'destination',false)`).Error)
			zero := uint(0)
			require.NoError(t, EditChannelByTag("source", nil, nil, nil, nil, nil, &zero, nil, nil))
			var stored Ability
			require.NoError(t, conn.Where("channel_id=21").Take(&stored).Error)
			assert.Zero(t, stored.Weight)
			destination, changed := "destination", "new-model"
			require.NoError(t, EditChannelByTag("source", &destination, nil, &changed, nil, nil, nil, nil, nil))
			assert.Equal(t, []pair{{"g", "new-model"}}, read(t, 21))
			var untouched Ability
			require.NoError(t, conn.Where("channel_id=22").Take(&untouched).Error)
			assert.False(t, untouched.Enabled)
			invalid := "reject-after-first-batch"
			require.Error(t, EditChannelByTag(destination, nil, nil, &invalid, nil, nil, nil, nil, nil))
			var models []string
			require.NoError(t, conn.Model(&Channel{}).Where("tag=?", destination).Order("id").Pluck("models", &models).Error)
			assert.Equal(t, []string{"new-model", "existing"}, models)
			assert.Equal(t, []pair{{"g", "new-model"}}, read(t, 21))
		})

		return nil
	}))
}

func TestRepairKeepsRoutesVisibleUntilCommitPostgres(t *testing.T) {
	if os.Getenv("TEST_TASK_DB_DIALECT") != "postgres" || os.Getenv("TEST_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	useScheduledChannelDatabase(t)
	ch := Channel{Name: "repair-visibility", Status: common.ChannelStatusEnabled, Group: "default", Models: "before"}
	require.NoError(t, ch.Insert())
	require.NoError(t, DB.Model(&Channel{}).Where("id=?", ch.Id).Update("models", "after").Error)
	var observed []string
	const name = "test:read-capabilities-before-repair-insert"
	require.NoError(t, DB.Callback().Create().Before("gorm:create").Register(name, func(writer *gorm.DB) {
		if writer.Statement.Table != DB.NamingStrategy.TableName("Ability") {
			return
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		// The writer has deleted the old rows inside its transaction. A separate
		// pooled connection should still read the last committed capabilities.
		if err := DB.WithContext(ctx).Model(&Ability{}).Where("channel_id=?", ch.Id).Pluck("model", &observed).Error; err != nil {
			writer.AddError(err)
		}
	}))
	defer DB.Callback().Create().Remove(name)
	succeeded, failed, err := FixAbility()
	require.NoError(t, err)
	require.Equal(t, 1, succeeded)
	require.Zero(t, failed)
	assert.Equal(t, []string{"before"}, observed)
	var after []string
	require.NoError(t, DB.Model(&Ability{}).Where("channel_id=?", ch.Id).Pluck("model", &after).Error)
	assert.Equal(t, []string{"after"}, after)
}

func BenchmarkRefreshPublishedAbilitiesPostgres(b *testing.B) {
	db := withLiveGroupFixture(b)
	routeBenchmarkCache(b)
	aliases := taskAliasViewPtr.Load()
	writer := gin.DefaultWriter
	gin.DefaultWriter = io.Discard
	b.Cleanup(func() { taskAliasViewPtr.Store(aliases); gin.DefaultWriter = writer })
	require.NoError(b, db.Exec(`ALTER TABLE channels ADD COLUMN "group" text, ADD COLUMN models text, ADD COLUMN model_mapping text`).Error)
	require.NoError(b, db.Exec(`UPDATE channels SET "group"='g1,g2,g3,g4',models=(SELECT string_agg('model-'||n,',' ORDER BY n) FROM generate_series(1,1024)n) WHERE status=1`).Error)
	require.NoError(b, db.Exec(`INSERT INTO abilities ("group",model,channel_id,enabled) SELECT 'g'||g,'model-'||m,c,true FROM generate_series(1,4)g,generate_series(1,1024)m,generate_series(1,8)c`).Error)
	b.ReportAllocs()
	for b.Loop() {
		if err := RefreshChannelCache(b.Context()); err != nil {
			b.Fatal(err)
		}
		if len(group2model2channels["g4"]["model-1024"]) != 8 {
			b.Fatal("snapshot lost a channel")
		}
	}
}

func TestBatchChannelFailuresPostgres(t *testing.T) {
	if os.Getenv("TEST_TASK_DB_DIALECT") != "postgres" || os.Getenv("TEST_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	useScheduledChannelDatabase(t)
	channels := make([]Channel, 51)
	for i := range channels {
		channels[i] = Channel{Name: fmt.Sprintf("batch-%d", i), Models: "m", Group: "default", Status: common.ChannelStatusEnabled}
	}
	failure := errors.New("synthetic batch interruption")
	const createHook = "test:fail-second-channel-chunk"
	var batches int
	require.NoError(t, DB.Callback().Create().Before("gorm:create").Register(createHook, func(tx *gorm.DB) {
		if tx.Statement.Table == DB.NamingStrategy.TableName("Channel") {
			batches++
			if batches == 2 {
				tx.AddError(failure)
			}
		}
	}))
	err := BatchInsertChannels(channels)
	require.NoError(t, DB.Callback().Create().Remove(createHook))
	require.ErrorIs(t, err, failure)
	for _, ch := range channels {
		assert.Zero(t, ch.Id)
	}
	var count int64
	require.NoError(t, DB.Model(&Channel{}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, DB.Model(&Ability{}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, BatchInsertChannels(channels))
	ids := make([]int, len(channels))
	for i, ch := range channels {
		require.Positive(t, ch.Id)
		ids[i] = ch.Id
	}
	const deleteHook = "test:fail-ability-delete"
	require.NoError(t, DB.Callback().Delete().Before("gorm:delete").Register(deleteHook, func(tx *gorm.DB) {
		if tx.Statement.Table == DB.NamingStrategy.TableName("Ability") {
			tx.AddError(failure)
		}
	}))
	deleted, err := BatchDeleteChannels(ids)
	assert.ErrorIs(t, err, failure)
	assert.Zero(t, deleted)
	assert.ErrorIs(t, channels[0].Delete(), failure)
	require.NoError(t, DB.Callback().Delete().Remove(deleteHook))
	require.NoError(t, DB.Model(&Channel{}).Count(&count).Error)
	assert.EqualValues(t, len(ids), count)
	require.NoError(t, DB.Model(&Ability{}).Count(&count).Error)
	assert.EqualValues(t, len(ids), count)
	deleted, err = BatchDeleteChannels(ids)
	require.NoError(t, err)
	assert.EqualValues(t, len(ids), deleted)
	require.NoError(t, DB.Model(&Ability{}).Count(&count).Error)
	assert.Zero(t, count)
}

// One operation disables 64 distinct cached channels in a published snapshot.
// Refresh/setup and the independent membership check are outside the timer.
func BenchmarkDisableRoutesPostgres(b *testing.B) {
	db := withLiveGroupFixture(b)
	routeBenchmarkCache(b)
	aliases, writer := taskAliasViewPtr.Load(), gin.DefaultWriter
	gin.DefaultWriter = io.Discard
	b.Cleanup(func() { taskAliasViewPtr.Store(aliases); gin.DefaultWriter = writer })
	require.NoError(b, db.Exec(`ALTER TABLE channels ADD COLUMN "group" text, ADD COLUMN models text, ADD COLUMN model_mapping text`).Error)
	for _, count := range []int{64, 4096} {
		b.Run(fmt.Sprintf("routes-%d", count), func(b *testing.B) {
			b.StopTimer()
			require.NoError(b, db.Exec("TRUNCATE channels, abilities").Error)
			require.NoError(b, db.Exec(`INSERT INTO channels (id,type,status,"group",models) SELECT n,1,1,'g','model-'||n FROM generate_series(1,?) n`, count).Error)
			require.NoError(b, db.Exec(`INSERT INTO abilities ("group",model,channel_id,enabled) SELECT 'g',models,id,true FROM channels`).Error)
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				require.NoError(b, RefreshChannelCache(b.Context()))
				b.StartTimer()
				for id := 1; id <= 64; id++ {
					CacheUpdateChannelStatus(id, common.ChannelStatusAutoDisabled)
				}
				b.StopTimer()
				for id := 1; id <= count; id++ {
					ids := group2model2channels["g"][fmt.Sprintf("model-%d", id)]
					if (id <= 64 && len(ids) != 0) || (id > 64 && (len(ids) != 1 || ids[0] != id)) {
						b.Fatal("wrong route membership", id)
					}
				}
			}
		})
	}
}

// Both channels declare 512 groups and 2,048 models, but each group has just
// one published model. Disabling one must preserve the other's 512 routes.
func BenchmarkDisableSparsePublishedRoutesPostgres(b *testing.B) {
	db := withLiveGroupFixture(b)
	routeBenchmarkCache(b)
	aliases, writer := taskAliasViewPtr.Load(), gin.DefaultWriter
	gin.DefaultWriter = io.Discard
	b.Cleanup(func() { taskAliasViewPtr.Store(aliases); gin.DefaultWriter = writer })
	require.NoError(b, db.Exec(`ALTER TABLE channels ADD COLUMN "group" text, ADD COLUMN models text, ADD COLUMN model_mapping text`).Error)
	require.NoError(b, db.Exec("DELETE FROM channels WHERE id>2").Error)
	require.NoError(b, db.Exec(`UPDATE channels SET "group"=(SELECT string_agg('g'||n,',') FROM generate_series(1,512)n), models=(SELECT string_agg('m'||n,',') FROM generate_series(1,2048)n)`).Error)
	require.NoError(b, db.Exec(`INSERT INTO abilities ("group",model,channel_id,enabled) SELECT 'g'||n,'m'||n,id,true FROM generate_series(1,512)n CROSS JOIN channels`).Error)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		require.NoError(b, RefreshChannelCache(b.Context()))
		b.StartTimer()
		CacheUpdateChannelStatus(1, common.ChannelStatusAutoDisabled)
		b.StopTimer()
		for n := 1; n <= 512; n++ {
			ids := group2model2channels[fmt.Sprintf("g%d", n)][fmt.Sprintf("m%d", n)]
			if len(ids) != 1 || ids[0] != 2 {
				b.Fatal("incorrect remaining route", n, ids)
			}
		}
	}
}
