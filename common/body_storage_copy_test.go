package common

import (
	"bytes"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"testing"
	"testing/iotest"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func configureDiskBodyCopyTest(t *testing.T, budgetMB int) {
	t.Helper()
	WaitForDiskCacheRemover()
	previous := GetDiskCacheConfig()
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled:        true,
		ThresholdMB:    0,
		MaxSizeMB:      32,
		Path:           t.TempDir(),
		MemoryBudgetMB: budgetMB,
	})
	t.Cleanup(func() {
		WaitForDiskCacheRemover()
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})
}

func TestDiskStorageMemoryCopyLifecycleAndDeferredRemoval(t *testing.T) {
	configureDiskBodyCopyTest(t, 8)
	WaitForDiskCacheRemover()
	payload := bytes.Repeat([]byte("body-copy-"), 16<<10)
	before := GetDiskCacheStats()
	storage, err := CreateBodyStorage(bytes.Clone(payload))
	require.NoError(t, err)
	require.True(t, storage.IsDisk())
	afterCreate := GetDiskCacheStats()
	assert.Equal(t, before.CurrentMemoryUsageBytes+int64(len(payload)), afterCreate.CurrentMemoryUsageBytes)
	assert.Equal(t, before.ActiveMemoryBuffers, afterCreate.ActiveMemoryBuffers)
	assert.Equal(t, before.CurrentDiskUsageBytes+int64(len(payload)), afterCreate.CurrentDiskUsageBytes)

	reader, err := storage.NewReader()
	require.NoError(t, err)
	readerAt, ok := reader.(io.ReaderAt)
	require.True(t, ok)
	readAt := make([]byte, 10)
	_, err = readerAt.ReadAt(readAt, 3)
	require.NoError(t, err)
	assert.Equal(t, payload[3:13], readAt)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set(KeyBodyStorage, storage)
	ReleaseBodyStorageCopy(c, nil)
	ReleaseBodyStorageCopy(c, nil)
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
	assert.Equal(t, before.CurrentDiskUsageBytes+int64(len(payload)), GetDiskCacheStats().CurrentDiskUsageBytes)

	// A reader handed out before releasing the copy keeps its immutable bytes.
	remaining, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.NoError(t, reader.Close())
	assert.Equal(t, payload, remaining)
	filePath := storage.(*diskStorage).filePath
	fromFile, err := storage.Bytes()
	require.NoError(t, err)
	assert.Equal(t, payload, fromFile)

	require.NoError(t, storage.Close())
	require.NoError(t, storage.Close())
	_, err = storage.Bytes()
	assert.ErrorIs(t, err, ErrStorageClosed)
	assert.Equal(t, before.CurrentDiskUsageBytes+int64(len(payload)), GetDiskCacheStats().CurrentDiskUsageBytes)
	WaitForDiskCacheRemover()
	assert.Equal(t, before.CurrentDiskUsageBytes, GetDiskCacheStats().CurrentDiskUsageBytes)
	assert.Equal(t, before.ActiveDiskFiles, GetDiskCacheStats().ActiveDiskFiles)
	_, err = os.Stat(filePath)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestDiskStorageCopyAdmissionRequiresBudgetRoom(t *testing.T) {
	t.Run("without a budget", func(t *testing.T) {
		configureDiskBodyCopyTest(t, -1)
		payload := bytes.Repeat([]byte("unlimited-"), 16<<10)
		before := GetDiskCacheStats()
		storage, err := CreateBodyStorage(payload)
		require.NoError(t, err)
		require.True(t, storage.IsDisk())
		assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
		require.NoError(t, storage.Close())
		WaitForDiskCacheRemover()
	})

	t.Run("over half used", func(t *testing.T) {
		WaitForDiskCacheRemover()
		previous := GetDiskCacheConfig()
		t.Cleanup(func() {
			SetDiskCacheConfig(previous)
			WaitForDiskCacheRemover()
		})
		SetDiskCacheConfig(DiskCacheConfig{MemoryBudgetMB: 1, Path: t.TempDir()})
		holder, err := CreateBodyStorage(make([]byte, 600<<10))
		require.NoError(t, err)
		require.False(t, holder.IsDisk())
		WaitForDiskCacheRemover()
		before := GetDiskCacheStats()
		SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 0, MaxSizeMB: 32, Path: GetDiskCachePath(), MemoryBudgetMB: 1})
		storage, err := CreateBodyStorage(bytes.Repeat([]byte("half-"), 32<<10))
		require.NoError(t, err)
		require.True(t, storage.IsDisk())
		assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
		assert.Equal(t, before.ActiveMemoryBuffers, GetDiskCacheStats().ActiveMemoryBuffers)
		require.NoError(t, storage.Close())
		WaitForDiskCacheRemover()
		require.NoError(t, holder.Close())
		SetDiskCacheConfig(previous)
	})
}

func TestDiskStorageCopyGrowthRefusalFallsBackToFile(t *testing.T) {
	configureDiskBodyCopyTest(t, 1)
	WaitForDiskCacheRemover()
	payload := bytes.Repeat([]byte("growth-"), 128<<10)
	before := GetDiskCacheStats()
	storage, err := CreateBodyStorageFromReader(bytes.NewReader(payload), int64(len(payload)), 2<<20)
	require.NoError(t, err)
	require.True(t, storage.IsDisk())
	data, err := storage.Bytes()
	require.NoError(t, err)
	assert.Equal(t, payload, data)
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
	require.NoError(t, storage.Close())
	WaitForDiskCacheRemover()
	assert.Equal(t, before.CurrentDiskUsageBytes, GetDiskCacheStats().CurrentDiskUsageBytes)
}

func TestDiskStorageCopyUploadErrorsReleaseAllReservations(t *testing.T) {
	configureDiskBodyCopyTest(t, 8)
	WaitForDiskCacheRemover()
	payload := bytes.Repeat([]byte("upload-"), 32<<10)
	before := GetDiskCacheStats()
	broken := errors.New("client aborted")
	_, err := CreateBodyStorageFromReader(io.MultiReader(bytes.NewReader(payload[:100]), iotest.ErrReader(broken)), int64(len(payload)), 2<<20)
	require.ErrorIs(t, err, broken)
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
	assert.Equal(t, before.CurrentDiskUsageBytes, GetDiskCacheStats().CurrentDiskUsageBytes)

	_, err = CreateBodyStorageFromReader(bytes.NewReader(payload), int64(len(payload)), 8<<10)
	require.ErrorIs(t, err, ErrRequestBodyTooLarge)
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
	assert.Equal(t, before.CurrentDiskUsageBytes, GetDiskCacheStats().CurrentDiskUsageBytes)
}

func TestOwnedReplayableBodyReleasesCopyAtEOFAndReplaysFromFile(t *testing.T) {
	configureDiskBodyCopyTest(t, 8)
	WaitForDiskCacheRemover()
	payload := bytes.Repeat([]byte("owned-"), 16<<10)
	before := GetDiskCacheStats()
	storage, err := CreateBodyStorage(payload)
	require.NoError(t, err)
	require.True(t, storage.IsDisk())
	filePath := storage.(*diskStorage).filePath
	body := NewOwnedReplayableBodyReader(storage)
	sent, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.Equal(t, payload, sent)
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)

	replay, err := body.NewReader()
	require.NoError(t, err)
	replayed, err := io.ReadAll(replay)
	require.NoError(t, err)
	require.NoError(t, replay.Close())
	assert.Equal(t, payload, replayed)

	release := body.(interface{ ReleaseSent() })
	release.ReleaseSent()
	release.ReleaseSent()
	_, err = body.NewReader()
	assert.ErrorIs(t, err, ErrStorageClosed)
	WaitForDiskCacheRemover()
	assert.Equal(t, before.CurrentDiskUsageBytes, GetDiskCacheStats().CurrentDiskUsageBytes)
	assert.Equal(t, before.ActiveDiskFiles, GetDiskCacheStats().ActiveDiskFiles)
	_, err = os.Stat(filePath)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestReplayableBodyCloseReleasesDiskCopy(t *testing.T) {
	configureDiskBodyCopyTest(t, 8)
	WaitForDiskCacheRemover()
	payload := bytes.Repeat([]byte("close-"), 16<<10)
	before := GetDiskCacheStats()
	storage, err := CreateBodyStorage(payload)
	require.NoError(t, err)
	body := NewReplayableBodyReader(storage)
	part := make([]byte, 32)
	_, err = io.ReadFull(body, part)
	require.NoError(t, err)
	require.NoError(t, body.(io.Closer).Close())
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
	require.NoError(t, storage.Close())
	WaitForDiskCacheRemover()
	assert.Equal(t, before.CurrentDiskUsageBytes, GetDiskCacheStats().CurrentDiskUsageBytes)
}
