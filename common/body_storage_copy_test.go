package common

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func configureDiskBodyTest(t *testing.T, budgetMB int) {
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

func TestDiskStorageLifecycleAndDeferredRemoval(t *testing.T) {
	configureDiskBodyTest(t, 8)
	WaitForDiskCacheRemover()
	payload := bytes.Repeat([]byte("body-copy-"), 16<<10)
	before := GetDiskCacheStats()
	storage, err := CreateBodyStorage(bytes.Clone(payload))
	require.NoError(t, err)
	require.True(t, storage.IsDisk())
	afterCreate := GetDiskCacheStats()
	assert.Equal(t, before.CurrentMemoryUsageBytes, afterCreate.CurrentMemoryUsageBytes)
	assert.Equal(t, before.CurrentDiskUsageBytes+int64(len(payload)), afterCreate.CurrentDiskUsageBytes)

	reader, err := storage.NewReader()
	require.NoError(t, err)
	readerAt, ok := reader.(io.ReaderAt)
	require.True(t, ok)
	readAt := make([]byte, 10)
	_, err = readerAt.ReadAt(readAt, 3)
	require.NoError(t, err)
	assert.Equal(t, payload[3:13], readAt)

	// A reader handed out before Close keeps the open file descriptor usable.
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

func TestDiskStorageDoesNotReserveBodyMemory(t *testing.T) {
	t.Run("without a budget", func(t *testing.T) {
		configureDiskBodyTest(t, -1)
		payload := bytes.Repeat([]byte("unlimited-"), 16<<10)
		before := GetDiskCacheStats()
		storage, err := CreateBodyStorage(payload)
		require.NoError(t, err)
		require.True(t, storage.IsDisk())
		assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
		require.NoError(t, storage.Close())
		WaitForDiskCacheRemover()
	})

	t.Run("with memory already held", func(t *testing.T) {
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

func TestDiskStorageFromReaderStaysOnDisk(t *testing.T) {
	configureDiskBodyTest(t, 1)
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

func TestDiskStorageUploadErrorsReleaseAllReservations(t *testing.T) {
	configureDiskBodyTest(t, 8)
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

func TestOwnedReplayableBodyReleasesDiskStorageAtEOF(t *testing.T) {
	configureDiskBodyTest(t, 8)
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

func TestReplayableBodyCloseKeepsDiskStorage(t *testing.T) {
	configureDiskBodyTest(t, 8)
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

func TestOutboundMemoryStorageAdmissionAndWindow(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() {
		WaitForDiskCacheRemover()
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})

	const payloadSize = 64 << 10
	payload := bytes.Repeat([]byte("outbound-memory-"), payloadSize/len("outbound-memory-")+1)[:payloadSize]

	t.Run("granted without a cache file", func(t *testing.T) {
		SetDiskCacheConfig(DiskCacheConfig{
			Enabled:                   true,
			ThresholdMB:               0,
			MaxSizeMB:                 32,
			Path:                      t.TempDir(),
			MemoryBudgetMB:            8,
			OutboundBodyReplaySeconds: 2,
		})
		WaitForDiskCacheRemover()
		before := GetDiskCacheStats()

		storage, err := CreateOutboundBodyStorage(payload)
		require.NoError(t, err)
		require.IsType(t, &outboundMemoryStorage{}, storage)
		assert.False(t, storage.IsDisk())
		stats := GetDiskCacheStats()
		assert.Equal(t, before.CurrentMemoryUsageBytes+int64(len(payload)), stats.CurrentMemoryUsageBytes)
		assert.Equal(t, before.ActiveMemoryBuffers+1, stats.ActiveMemoryBuffers)
		assert.Equal(t, before.CurrentDiskUsageBytes, stats.CurrentDiskUsageBytes)
		fileCount, _, err := GetDiskCacheInfo()
		require.NoError(t, err)
		assert.Zero(t, fileCount)

		require.NoError(t, storage.Close())
		WaitForDiskCacheRemover()
		after := GetDiskCacheStats()
		assert.Equal(t, before.CurrentMemoryUsageBytes, after.CurrentMemoryUsageBytes)
		assert.Equal(t, before.ActiveMemoryBuffers, after.ActiveMemoryBuffers)
	})

	t.Run("refused past three quarters falls back to disk", func(t *testing.T) {
		SetDiskCacheConfig(DiskCacheConfig{
			Enabled:        false,
			MaxSizeMB:      32,
			Path:           t.TempDir(),
			MemoryBudgetMB: 8,
		})
		WaitForDiskCacheRemover()
		before := GetDiskCacheStats()
		holder := newMemoryStorage(make([]byte, 7<<20))
		defer holder.Close()
		SetDiskCacheConfig(DiskCacheConfig{
			Enabled:                   true,
			ThresholdMB:               0,
			MaxSizeMB:                 32,
			Path:                      GetDiskCachePath(),
			MemoryBudgetMB:            8,
			OutboundBodyReplaySeconds: 2,
		})
		WaitForDiskCacheRemover()

		storage, err := CreateOutboundBodyStorage(payload)
		require.NoError(t, err)
		require.IsType(t, &diskStorage{}, storage)
		assert.Equal(t, before.CurrentMemoryUsageBytes+int64(7<<20), GetDiskCacheStats().CurrentMemoryUsageBytes)
		require.NoError(t, storage.Close())
		WaitForDiskCacheRemover()
		require.NoError(t, holder.Close())
		after := GetDiskCacheStats()
		assert.Equal(t, before.CurrentMemoryUsageBytes, after.CurrentMemoryUsageBytes)
		assert.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)
		assert.Equal(t, before.ActiveDiskFiles, after.ActiveDiskFiles)
	})

	t.Run("zero window keeps disk storage", func(t *testing.T) {
		SetDiskCacheConfig(DiskCacheConfig{
			Enabled:        true,
			ThresholdMB:    0,
			MaxSizeMB:      32,
			Path:           t.TempDir(),
			MemoryBudgetMB: 8,
		})
		WaitForDiskCacheRemover()

		storage, err := CreateOutboundBodyStorage(payload)
		require.NoError(t, err)
		require.IsType(t, &diskStorage{}, storage)
		require.NoError(t, storage.Close())
		WaitForDiskCacheRemover()
	})

	t.Run("unlimited budget keeps disk storage", func(t *testing.T) {
		SetDiskCacheConfig(DiskCacheConfig{
			Enabled:                   true,
			ThresholdMB:               0,
			MaxSizeMB:                 32,
			Path:                      t.TempDir(),
			MemoryBudgetMB:            -1,
			OutboundBodyReplaySeconds: 2,
		})
		WaitForDiskCacheRemover()

		storage, err := CreateOutboundBodyStorage(payload)
		require.NoError(t, err)
		require.IsType(t, &diskStorage{}, storage)
		require.NoError(t, storage.Close())
		WaitForDiskCacheRemover()
	})

	t.Run("release paths are idempotent in any order", func(t *testing.T) {
		actions := []struct {
			name string
			run  func(*outboundMemoryStorage, *replayableBodyReader)
		}{
			{name: "sent", run: func(_ *outboundMemoryStorage, body *replayableBodyReader) { body.ReleaseSent() }},
			{name: "closer", run: func(storage *outboundMemoryStorage, _ *replayableBodyReader) { _ = storage.Close() }},
			{name: "window", run: func(storage *outboundMemoryStorage, _ *replayableBodyReader) { storage.expireReplayWindow() }},
		}
		orders := [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}
		for _, order := range orders {
			t.Run(fmt.Sprint(order), func(t *testing.T) {
				SetDiskCacheConfig(DiskCacheConfig{
					Enabled:                   true,
					ThresholdMB:               0,
					MaxSizeMB:                 32,
					Path:                      t.TempDir(),
					MemoryBudgetMB:            8,
					OutboundBodyReplaySeconds: 2,
				})
				WaitForDiskCacheRemover()
				before := GetDiskCacheStats()
				storage, err := CreateOutboundBodyStorage(payload)
				require.NoError(t, err)
				outbound := storage.(*outboundMemoryStorage)
				body := NewOwnedReplayableBodyReader(storage).(*replayableBodyReader)
				_, err = io.ReadAll(body)
				require.NoError(t, err)

				for _, index := range order {
					actions[index].run(outbound, body)
				}
				for _, action := range actions {
					action.run(outbound, body)
				}
				assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
				assert.Equal(t, before.ActiveMemoryBuffers, GetDiskCacheStats().ActiveMemoryBuffers)
			})
		}
	})

	t.Run("window waits for EOF and preserves open cursors", func(t *testing.T) {
		SetDiskCacheConfig(DiskCacheConfig{
			Enabled:                   true,
			ThresholdMB:               0,
			MaxSizeMB:                 32,
			Path:                      t.TempDir(),
			MemoryBudgetMB:            8,
			OutboundBodyReplaySeconds: 2,
		})
		WaitForDiskCacheRemover()
		before := GetDiskCacheStats()
		storage, err := CreateOutboundBodyStorage(payload)
		require.NoError(t, err)
		outbound := storage.(*outboundMemoryStorage)
		outbound.expireReplayWindow()
		assert.Equal(t, before.CurrentMemoryUsageBytes+int64(len(payload)), GetDiskCacheStats().CurrentMemoryUsageBytes)

		cursor, err := storage.NewReader()
		require.NoError(t, err)
		body := NewOwnedReplayableBodyReader(storage)
		got, err := io.ReadAll(body)
		require.NoError(t, err)
		assert.Equal(t, payload, got)
		outbound.expireReplayWindow()
		_, err = storage.NewReader()
		require.ErrorIs(t, err, ErrStorageClosed)
		_, err = storage.Bytes()
		require.ErrorIs(t, err, ErrStorageClosed)
		got, err = io.ReadAll(cursor)
		require.NoError(t, err)
		assert.Equal(t, payload, got)
		require.NoError(t, cursor.Close())
		body.(interface{ ReleaseSent() }).ReleaseSent()
	})
}

func TestOutboundMemoryReleaseSentBeforeFirstReadKeepsBodyReadable(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous) })
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled:                   true,
		ThresholdMB:               0,
		MaxSizeMB:                 32,
		Path:                      t.TempDir(),
		MemoryBudgetMB:            8,
		OutboundBodyReplaySeconds: 2,
	})
	payload := bytes.Repeat([]byte("release-before-read-"), 4096)
	WaitForDiskCacheRemover()
	before := GetDiskCacheStats()
	storage, err := CreateOutboundBodyStorage(payload)
	require.NoError(t, err)
	body := NewOwnedReplayableBodyReader(storage).(*replayableBodyReader)
	body.ReleaseSent()
	assert.Equal(t, before.CurrentMemoryUsageBytes+int64(len(payload)), GetDiskCacheStats().CurrentMemoryUsageBytes)

	got, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.Equal(t, payload, got)
	require.NoError(t, storage.Close())
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
}

func TestOutboundMemoryReleaseSentWithOpenCursorKeepsRemainingReadsWorking(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous) })
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled:                   true,
		ThresholdMB:               0,
		MaxSizeMB:                 32,
		Path:                      t.TempDir(),
		MemoryBudgetMB:            8,
		OutboundBodyReplaySeconds: 2,
	})
	payload := bytes.Repeat([]byte("release-open-cursor-"), 4096)
	WaitForDiskCacheRemover()
	before := GetDiskCacheStats()
	storage, err := CreateOutboundBodyStorage(payload)
	require.NoError(t, err)
	body := NewOwnedReplayableBodyReader(storage).(*replayableBodyReader)
	prefix := make([]byte, len(payload)/3)
	_, err = io.ReadFull(body, prefix)
	require.NoError(t, err)
	body.ReleaseSent()
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)

	rest, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.Equal(t, payload[len(prefix):], rest)
	require.NoError(t, storage.Close())
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
}

type cappedBodyReader struct {
	reader io.Reader
	limit  int
}

func (r *cappedBodyReader) Read(p []byte) (int, error) {
	if len(p) > r.limit {
		p = p[:r.limit]
	}
	return r.reader.Read(p)
}

func TestDiskStorageFromReaderHandlesReadsLargerThanReservationStep(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() {
		WaitForDiskCacheRemover()
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})

	const maxBytes = int64(128 << 20)
	cases := []struct {
		name          string
		thresholdMB   int
		maxSizeMB     int
		contentLength int64
		size          int
		reader        func([]byte) io.Reader
		wantError     bool
	}{
		{
			name:          "unknown length whole buffer reads",
			thresholdMB:   1,
			maxSizeMB:     1024,
			contentLength: -1,
			size:          24 << 20,
			reader:        func(payload []byte) io.Reader { return bytes.NewReader(payload) },
		},
		{
			name:          "unknown length capped reads",
			thresholdMB:   20,
			maxSizeMB:     1024,
			contentLength: -1,
			size:          40 << 20,
			reader: func(payload []byte) io.Reader {
				return &cappedBodyReader{reader: bytes.NewReader(payload), limit: 16 << 10}
			},
		},
		{
			name:          "body longer than declared",
			thresholdMB:   10,
			maxSizeMB:     1024,
			contentLength: 300000,
			size:          20 << 20,
			reader: func(payload []byte) io.Reader {
				return &cappedBodyReader{reader: bytes.NewReader(payload), limit: 16 << 10}
			},
		},
		{
			name:          "disk cap refusal",
			thresholdMB:   1,
			maxSizeMB:     8,
			contentLength: -1,
			size:          24 << 20,
			reader:        func(payload []byte) io.Reader { return bytes.NewReader(payload) },
			wantError:     true,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			payload := bytes.Repeat([]byte("large-read-body"), tt.size/len("large-read-body")+1)[:tt.size]
			SetDiskCacheConfig(DiskCacheConfig{
				Enabled:        true,
				ThresholdMB:    tt.thresholdMB,
				MaxSizeMB:      tt.maxSizeMB,
				Path:           t.TempDir(),
				MemoryBudgetMB: 2048,
			})
			WaitForDiskCacheRemover()
			before := GetDiskCacheStats()

			storage, err := CreateBodyStorageFromReader(tt.reader(payload), tt.contentLength, maxBytes)
			if tt.wantError {
				require.ErrorIs(t, err, ErrBodyMemoryExhausted)
				require.Nil(t, storage)
				after := GetDiskCacheStats()
				assert.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)
				assert.Equal(t, before.ActiveDiskFiles, after.ActiveDiskFiles)
				assert.Equal(t, before.CurrentMemoryUsageBytes, after.CurrentMemoryUsageBytes)
				return
			}

			require.NoError(t, err)
			require.True(t, storage.IsDisk())
			got, err := storage.Bytes()
			require.NoError(t, err)
			assert.Equal(t, payload, got)
			live := GetDiskCacheStats()
			assert.Equal(t, before.CurrentDiskUsageBytes+int64(len(payload)), live.CurrentDiskUsageBytes)

			require.NoError(t, storage.Close())
			WaitForDiskCacheRemover()
			after := GetDiskCacheStats()
			assert.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)
			assert.Equal(t, before.ActiveDiskFiles, after.ActiveDiskFiles)
			assert.Equal(t, before.CurrentMemoryUsageBytes, after.CurrentMemoryUsageBytes)
		})
	}
}

func TestDiskWrittenCountersIncludePartialBodiesAndSurviveReset(t *testing.T) {
	previous := GetDiskCacheConfig()
	WaitForDiskCacheRemover()
	t.Cleanup(func() {
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled: true, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir(),
		MemoryBudgetMB: -1, MemoryFirst: false,
	})
	before := GetDiskCacheStats()
	body := bytes.Repeat([]byte("disk-counter-body"), 4000)
	storage, err := CreateBodyStorage(body)
	require.NoError(t, err)
	require.True(t, storage.IsDisk())
	require.NoError(t, storage.Close())
	WaitForDiskCacheRemover()

	spilledBody := bytes.Repeat([]byte("spilled-counter-body"), 60000)
	spilled, err := CreateBodyStorageFromReader(bytes.NewReader(spilledBody), -1, 4<<20)
	require.NoError(t, err)
	require.True(t, spilled.IsDisk())
	require.NoError(t, spilled.Close())
	WaitForDiskCacheRemover()

	broken := errors.New("disk write client abort")
	_, err = CreateBodyStorageFromReader(io.MultiReader(bytes.NewReader(body[:100]), iotest.ErrReader(broken)), 1<<20, 2<<20)
	require.Error(t, err)
	filePath, err := WriteDiskCacheFile(DiskCacheTypeFile, []byte("file-cache-counter"))
	require.NoError(t, err)
	require.NoError(t, os.Remove(filePath))
	WaitForDiskCacheRemover()

	after := GetDiskCacheStats()
	assert.Equal(t, before.DiskWrittenFiles+4, after.DiskWrittenFiles)
	assert.Equal(t, before.DiskWrittenBytes+int64(len(body)+len(spilledBody)+100+len("file-cache-counter")), after.DiskWrittenBytes)
	assert.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)
	ResetDiskCacheStats()
	reset := GetDiskCacheStats()
	assert.Equal(t, after.DiskWrittenFiles, reset.DiskWrittenFiles)
	assert.Equal(t, after.DiskWrittenBytes, reset.DiskWrittenBytes)
}
