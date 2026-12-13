package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Requests need the mutex this save holds to apply newer group settings, so a
// save behind a long namespace holder must give up instead of holding it.
func TestPrivateOptionSaveGivesUpBehindNamespaceHolder(t *testing.T) {
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		t.Skip("the namespace is an advisory lock only on PostgreSQL")
	}
	const key = "BusyFixtureSecret"
	require.NoError(t, DB.AutoMigrate(&Option{}, &SystemTask{}, &SystemSyncTopic{}))
	require.NoError(t, DB.Where(&Option{Key: key}).Delete(&Option{}).Error)
	t.Cleanup(func() {
		DB.Where(&Option{Key: key}).Delete(&Option{})
		common.OptionMapRWMutex.Lock()
		delete(common.OptionMap, key)
		common.OptionMapRWMutex.Unlock()
	})
	previousWait := privateOptionNamespaceWait
	privateOptionNamespaceWait = 200 * time.Millisecond
	t.Cleanup(func() { privateOptionNamespaceWait = previousWait })

	holder := DB.Begin()
	require.NoError(t, holder.Error)
	released := false
	t.Cleanup(func() {
		if !released {
			holder.Rollback()
		}
	})
	require.NoError(t, lockGroupNamespace(holder))

	err := CompareAndSwapPrivateOption(t.Context(), key, nil, "first")
	require.ErrorIs(t, err, ErrOptionBusy)
	var rows int64
	require.NoError(t, DB.Model(&Option{}).Where(&Option{Key: key}).Count(&rows).Error)
	assert.Zero(t, rows)

	require.NoError(t, holder.Rollback().Error)
	released = true
	privateOptionNamespaceWait = previousWait
	require.NoError(t, CompareAndSwapPrivateOption(t.Context(), key, nil, "first"))
	var stored Option
	require.NoError(t, DB.Where(&Option{Key: key}).First(&stored).Error)
	assert.Equal(t, "first", stored.Value)
}
