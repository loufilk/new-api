package types

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCachedFileDataCloseMissingFileRunsCallbackOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "already-gone.tmp")
	require.NoError(t, os.WriteFile(path, []byte("cached"), 0600))
	require.NoError(t, os.Remove(path))

	cached := NewDiskCachedData(path, "image/png", 6)
	cached.DiskSize = 1024
	calls := 0
	var closedSize int64
	cached.OnClose = func(size int64) {
		calls++
		closedSize = size
	}

	require.NoError(t, cached.Close())
	assert.Equal(t, 1, calls)
	assert.Equal(t, int64(1024), closedSize)

	require.NoError(t, cached.Close())
	assert.Equal(t, 1, calls)
}

func TestCachedFileDataCloseRemoveErrorStillRunsCallbackOnce(t *testing.T) {
	previousRemove := removeDiskCacheFile
	t.Cleanup(func() { removeDiskCacheFile = previousRemove })

	forcedErr := errors.New("permission denied")
	removeDiskCacheFile = func(string) error {
		return forcedErr
	}

	cached := NewDiskCachedData(filepath.Join(t.TempDir(), "stuck.tmp"), "image/png", 6)
	cached.DiskSize = 2048
	calls := 0
	var closedSize int64
	cached.OnClose = func(size int64) {
		calls++
		closedSize = size
	}

	err := cached.Close()
	require.ErrorIs(t, err, forcedErr)
	assert.Equal(t, 1, calls)
	assert.Equal(t, int64(2048), closedSize)

	require.NoError(t, cached.Close())
	assert.Equal(t, 1, calls)
}
