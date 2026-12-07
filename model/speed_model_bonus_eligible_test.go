package model

import (
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSpeedModelBonusEligibilityNegativeCachePostgres(t *testing.T) {
	if os.Getenv("TEST_MODEL_POSTGRES_DSN") == "" {
		t.Skip("requires disposable loopback PostgreSQL 18.6/18.7")
	}
	require.True(t, common.UsingMainDatabase(common.DatabaseTypePostgreSQL))
	previousConfig := common.SpeedBillingConfigSnapshot()
	require.NoError(t, common.SetSpeedBillingConfig(common.DefaultSpeedBillingConfig()))
	modelBonusEligibleLock.Lock()
	oldMap, oldTime, oldGeneration := modelBonusEligibleMap, modelBonusEligibleTime, modelBonusEligibleGeneration
	modelBonusEligibleMap = make(map[string]bool)
	modelBonusEligibleTime = time.Now()
	modelBonusEligibleGeneration++
	modelBonusEligibleLock.Unlock()
	t.Cleanup(func() {
		require.NoError(t, common.SetSpeedBillingConfig(previousConfig))
		modelBonusEligibleLock.Lock()
		modelBonusEligibleMap, modelBonusEligibleTime, modelBonusEligibleGeneration = oldMap, oldTime, oldGeneration
		modelBonusEligibleLock.Unlock()
	})
	name := "synthetic-speed-bonus-" + common.NewRequestId()
	no := false
	row := Model{ModelName: name, Status: 1, BonusEligible: &no}
	require.NoError(t, DB.Create(&row).Error)
	t.Cleanup(func() { require.NoError(t, DB.Unscoped().Delete(&row).Error) })
	var queries atomic.Int64
	require.NoError(t, DB.Callback().Query().After("gorm:query").Register("speed-bonus-query-count", func(tx *gorm.DB) {
		if tx.Statement.Table == "models" {
			queries.Add(1)
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Query().Remove("speed-bonus-query-count") })
	for range 50 {
		require.False(t, IsModelBonusEligible(name))
		require.False(t, IsModelBonusEligible(name+"-missing"))
	}
	require.EqualValues(t, 2, queries.Load(), "false and missing results each need only one primary lookup")
	// Metadata invalidation must clear the negative result immediately.
	require.NoError(t, DB.Model(&Model{}).Where("id = ?", row.Id).Update("bonus_eligible", true).Error)
	InvalidateModelBonusEligibleCache()
	modelBonusEligibleLock.Lock()
	modelBonusEligibleTime = time.Now() // A current catalogue omits this exact-name-only fixture.
	modelBonusEligibleLock.Unlock()
	require.True(t, IsModelBonusEligible(name))
	require.EqualValues(t, 3, queries.Load())
	for range 50 {
		require.True(t, IsModelBonusEligible(name))
	}
	require.EqualValues(t, 3, queries.Load())
}
