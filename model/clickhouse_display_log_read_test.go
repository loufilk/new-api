package model

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// This is a metadata fixture; it never opens or queries a database.
type displayLogPageReadTestDialect struct {
	gorm.Dialector
	name string
}

func (d displayLogPageReadTestDialect) Name() string { return d.name }

func TestClickHouseDisplayLogPageReadEpoch(t *testing.T) {
	oldDB, oldLogDB, oldType, oldEpoch := DB, LOG_DB, common.LogDatabaseType(), displayLogPageReads.Load()
	t.Cleanup(func() {
		DB, LOG_DB = oldDB, oldLogDB
		common.SetLogDatabaseType(oldType)
		displayLogPageReads.Store(oldEpoch)
	})

	pool := &sql.DB{}
	db := &gorm.DB{
		Config: &gorm.Config{
			ConnPool:  pool,
			Dialector: displayLogPageReadTestDialect{name: string(common.DatabaseTypeClickHouse)},
		},
		Statement: &gorm.Statement{ConnPool: pool},
	}
	DB, LOG_DB = &gorm.DB{}, db
	common.SetLogDatabaseType(common.DatabaseTypeClickHouse)
	at := time.Date(2026, time.December, 10, 17, 0, 0, 0, time.UTC)
	now := at.Add(time.Second)
	ctx := context.Background()
	epoch := &displayLogPageReadEpoch{db: db, pool: pool}

	displayLogPageReads.Store(nil)
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	displayLogPageReads.Store(epoch)
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	epoch.observe(canceled, at)
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))

	epoch.observe(ctx, at)
	result := LastSuccessfulClickHouseDisplayLogPageRead(now)
	require.NotNil(t, result)
	require.Equal(t, at, *result)
	*result = time.Time{}
	epoch.observe(ctx, at.Add(-time.Second))
	require.Equal(t, &at, LastSuccessfulClickHouseDisplayLogPageRead(now))
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(at.Add(-time.Second)))
	require.NotNil(t, LastSuccessfulClickHouseDisplayLogPageRead(at.Add(displayLogPageReadMaxAge-time.Nanosecond)))
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(at.Add(displayLogPageReadMaxAge)))

	common.SetLogDatabaseType(common.DatabaseTypePostgreSQL)
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	common.SetLogDatabaseType(common.DatabaseTypeClickHouse)
	db.Config.DryRun = true
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	db.Config.DryRun = false
	db.Dialector = displayLogPageReadTestDialect{name: "postgres"}
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	db.Dialector = displayLogPageReadTestDialect{name: string(common.DatabaseTypeClickHouse)}
	db.Statement.ConnPool = &sql.DB{}
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	db.Statement.ConnPool = pool
	LOG_DB = DB
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	LOG_DB = db

	// A new initialization creates a different epoch even for the same pool.
	reloaded := &displayLogPageReadEpoch{db: db, pool: pool}
	displayLogPageReads.Store(reloaded)
	epoch.observe(ctx, now)
	require.Nil(t, LastSuccessfulClickHouseDisplayLogPageRead(now))
	reloaded.observe(ctx, now)
	require.Equal(t, &now, LastSuccessfulClickHouseDisplayLogPageRead(now))

	first, latest := now.Add(time.Second), now.Add(2*time.Second)
	var reads sync.WaitGroup
	reads.Go(func() { reloaded.observe(ctx, latest) })
	reads.Go(func() { reloaded.observe(ctx, first) })
	reads.Wait()
	require.Equal(t, &latest, LastSuccessfulClickHouseDisplayLogPageRead(latest))
}
