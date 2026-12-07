package model

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func isolateRuntimeBatchWrites(t *testing.T) {
	t.Helper()
	resetBatchUpdateTestState(t)
	previous, export := runtimeBatchWrites, common.DataExportEnabled
	runtimeBatchWrites = newBatchWriterDrainWitness(1)
	common.BatchUpdateEnabled, common.DataExportEnabled = true, false
	t.Cleanup(func() { runtimeBatchWrites, common.DataExportEnabled = previous, export })
}

func TestRuntimeBatchFlushRejectsEarlierDatabaseFailureWithoutReplay(t *testing.T) {
	isolateRuntimeBatchWrites(t)
	user := createReserveTestUser(t, 100)
	const hook = "review:batch-update-failed"
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" {
			tx.AddError(errors.New("synthetic batch write failure"))
		}
	}))
	t.Cleanup(func() { _ = DB.Callback().Update().Remove(hook) })
	addNewRecord(BatchUpdateTypeUsedQuota, user.Id, 25)
	addNewRecord(BatchUpdateTypeRequestCount, user.Id, 1)
	batchUpdate()
	require.NoError(t, DB.Callback().Update().Remove(hook))
	for range 2 {
		require.ErrorContains(t, FlushRuntimeData(context.Background()), "incomplete or uncertain")
	}
	var after User
	require.NoError(t, DB.First(&after, user.Id).Error)
	assert.Zero(t, after.UsedQuota, "an ambiguous arithmetic update must not be retried")
	assert.Zero(t, after.RequestCount)
}

func TestRuntimeBatchFlushRejectsMissingRowAndOverflow(t *testing.T) {
	for _, kind := range []string{"missing row", "overflow", "disabled with pending"} {
		t.Run(kind, func(t *testing.T) {
			isolateRuntimeBatchWrites(t)
			switch kind {
			case "missing row":
				addNewRecord(BatchUpdateTypeUsedQuota, math.MaxInt32, 1)
			case "overflow":
				addNewRecord(BatchUpdateTypeUserQuota, 1, math.MaxInt)
				addNewRecord(BatchUpdateTypeUserQuota, 1, 1)
			case "disabled with pending":
				addNewRecord(BatchUpdateTypeUsedQuota, 1, 1)
				common.BatchUpdateEnabled = false
			}
			require.Error(t, FlushRuntimeData(context.Background()))
		})
	}
}

func TestRuntimeBatchFlushPersistsSuccessfulCountersOnce(t *testing.T) {
	isolateRuntimeBatchWrites(t)
	user := createReserveTestUser(t, 100)
	addNewRecord(BatchUpdateTypeUsedQuota, user.Id, 25)
	addNewRecord(BatchUpdateTypeRequestCount, user.Id, 1)
	for range 2 {
		require.NoError(t, FlushRuntimeData(context.Background()))
	}
	var after User
	require.NoError(t, DB.First(&after, user.Id).Error)
	assert.Equal(t, 25, after.UsedQuota)
	assert.Equal(t, 1, after.RequestCount)
}
