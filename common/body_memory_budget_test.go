package common

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/iotest"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// limitBodyMemory configures the body memory budget so that exactly room
// bytes are left of it, whatever the other tests of the package still hold.
func limitBodyMemory(t *testing.T, room int64, disk DiskCacheConfig) {
	t.Helper()
	WaitForDiskCacheRemover()
	previous := GetDiskCacheConfig()
	held := GetDiskCacheStats().CurrentMemoryUsageBytes
	disk.MemoryBudgetMB = int((held+room)>>20) + 1
	SetDiskCacheConfig(disk)
	filler := newMemoryStorage(make([]byte, int64(disk.MemoryBudgetMB)<<20-held-room))
	t.Cleanup(func() {
		require.NoError(t, filler.Close())
		SetDiskCacheConfig(previous)
		assert.Equal(t, held, GetDiskCacheStats().CurrentMemoryUsageBytes, "every reservation of the test is returned")
	})
}

func bodyMemoryHeld() int64 { return GetDiskCacheStats().CurrentMemoryUsageBytes }

type countingReader struct {
	source io.Reader
	read   int
}

type observingBodyReader struct {
	source      io.Reader
	firstBuffer int
	firstUsage  int64
	readCount   int
}

func (r *observingBodyReader) Read(p []byte) (int, error) {
	if r.readCount == 0 {
		r.firstBuffer = len(p)
		r.firstUsage = GetDiskCacheStats().CurrentMemoryUsageBytes
	}
	r.readCount++
	return r.source.Read(p)
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.source.Read(p)
	r.read += n
	return n, err
}

func TestBodyStorageFromReaderReservesWhatItReadsInto(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 6000)
	length := int64(len(payload))
	tests := []struct {
		name     string
		declared int64
	}{
		{"declared length", length},
		{"unknown length", -1},
		{"longer than declared", length / 3},
		{"shorter than declared", length * 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limitBodyMemory(t, 1<<20, DiskCacheConfig{})
			before := bodyMemoryHeld()

			storage, err := CreateBodyStorageFromReader(bytes.NewReader(payload), tt.declared, 8<<20)
			require.NoError(t, err)
			require.IsType(t, &memoryStorage{}, storage)
			buffer := storage.(*memoryStorage).data
			assert.Equal(t, payload, buffer)
			assert.Equal(t, length, storage.Size())
			assert.Equal(t, int64(cap(buffer)), bodyMemoryHeld()-before, "the budget carries the buffer, not only the bytes in it")
			if tt.declared == length {
				assert.Equal(t, length+1, int64(cap(buffer)), "a declared length is read without growing the buffer")
			}

			require.NoError(t, storage.Close())
			assert.Equal(t, before, bodyMemoryHeld())
		})
	}
}

func TestBodyStorageFromReaderDoesNotReserveDeclaredBytesBeforeReading(t *testing.T) {
	limitBodyMemory(t, 8<<20, DiskCacheConfig{})
	before := bodyMemoryHeld()
	storage, err := CreateBodyStorageFromReader(iotest.ErrReader(io.EOF), 4<<20, 8<<20)
	require.NoError(t, err)
	assert.Equal(t, int64(bodyReadUpfront+1), bodyMemoryHeld()-before)
	require.NoError(t, storage.Close())
}

func TestMemoryFirstDeclaredAdmissionAndBoundedGrowth(t *testing.T) {
	previous := GetDiskCacheConfig()
	WaitForDiskCacheRemover()
	before := GetDiskCacheStats()
	t.Cleanup(func() {
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled: true, ThresholdMB: 1, MaxSizeMB: 16, Path: t.TempDir(),
		MemoryBudgetMB: 8, MemoryFirst: true,
	})
	payload := bytes.Repeat([]byte("memory-first"), (1<<20)/len("memory-first"))
	reader := &observingBodyReader{source: bytes.NewReader(payload)}
	storage, err := CreateBodyStorageFromReader(reader, 2<<20, 4<<20)
	require.NoError(t, err)
	require.False(t, storage.IsDisk())
	assert.GreaterOrEqual(t, reader.firstUsage-before.CurrentMemoryUsageBytes, int64(2<<20)+1)
	assert.Equal(t, int64(cap(storage.(*memoryStorage).data)), GetDiskCacheStats().CurrentMemoryUsageBytes-before.CurrentMemoryUsageBytes)
	assert.Equal(t, before.CurrentDiskUsageBytes, GetDiskCacheStats().CurrentDiskUsageBytes)
	require.NoError(t, storage.Close())
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
	direct, err := CreateBodyStorage(bytes.Clone(payload))
	require.NoError(t, err)
	require.False(t, direct.IsDisk())
	assert.Equal(t, before.CurrentMemoryUsageBytes+int64(len(payload)), GetDiskCacheStats().CurrentMemoryUsageBytes)
	require.NoError(t, direct.Close())
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
}

func TestMemoryFirstAdmissionLimitsAndSpill(t *testing.T) {
	previous := GetDiskCacheConfig()
	WaitForDiskCacheRemover()
	before := GetDiskCacheStats()
	t.Cleanup(func() {
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled: true, ThresholdMB: 1, MaxSizeMB: 32, Path: t.TempDir(),
		MemoryBudgetMB: 8, MemoryFirst: true, OutboundBodyReplaySeconds: 2,
	})
	holder := newMemoryStorage(make([]byte, 6<<20))
	t.Cleanup(func() { _ = holder.Close() })
	largeReader := &observingBodyReader{source: bytes.NewReader(bytes.Repeat([]byte("disk-first"), (2<<20)/len("disk-first")))}
	storage, err := CreateBodyStorageFromReader(largeReader, 2<<20, 4<<20)
	require.NoError(t, err)
	require.True(t, storage.IsDisk())
	assert.LessOrEqual(t, largeReader.firstBuffer, 32<<10)
	assert.Equal(t, before.CurrentMemoryUsageBytes+int64(6<<20), GetDiskCacheStats().CurrentMemoryUsageBytes)

	small, err := CreateBodyStorageFromReader(bytes.NewReader(make([]byte, 32<<10)), 32<<10, 1<<20)
	require.NoError(t, err)
	require.False(t, small.IsDisk())
	outbound, err := CreateOutboundBodyStorage(make([]byte, 1<<20))
	require.NoError(t, err)
	require.IsType(t, &outboundMemoryStorage{}, outbound)

	require.NoError(t, storage.Close())
	require.NoError(t, small.Close())
	require.NoError(t, outbound.Close())
	require.NoError(t, holder.Close())
	WaitForDiskCacheRemover()
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
}

func TestMemoryFirstUsesWholeBudgetWhenDiskCannotSpill(t *testing.T) {
	previous := GetDiskCacheConfig()
	WaitForDiskCacheRemover()
	before := GetDiskCacheStats()
	t.Cleanup(func() {
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled: true, ThresholdMB: 0, MaxSizeMB: 1, Path: t.TempDir(),
		MemoryBudgetMB: 8, MemoryFirst: true,
	})
	disk, err := newDiskStorage(make([]byte, 1<<20), GetDiskCachePath())
	require.NoError(t, err)
	t.Cleanup(func() { _ = disk.Close() })
	holder := newMemoryStorage(make([]byte, (15<<20)/2))
	t.Cleanup(func() { _ = holder.Close() })
	// The holder is above budget-budget/16 but leaves room under the whole
	// budget for this small threshold-zero body.
	unknown, err := CreateBodyStorageFromReader(bytes.NewReader(make([]byte, 2<<10)), -1, 1<<20)
	require.NoError(t, err)
	require.False(t, unknown.IsDisk())
	declared, err := CreateBodyStorageFromReader(bytes.NewReader(make([]byte, 2<<10)), 2<<10, 1<<20)
	require.NoError(t, err)
	require.False(t, declared.IsDisk())
	require.NoError(t, unknown.Close())
	require.NoError(t, declared.Close())
	require.NoError(t, holder.Close())
	require.NoError(t, disk.Close())
	WaitForDiskCacheRemover()
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
	assert.Equal(t, before.CurrentDiskUsageBytes, GetDiskCacheStats().CurrentDiskUsageBytes)
}

func TestMemoryFirstUnknownBodySpillsWithReservationHeldUntilDisk(t *testing.T) {
	previous := GetDiskCacheConfig()
	WaitForDiskCacheRemover()
	before := GetDiskCacheStats()
	t.Cleanup(func() {
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled: true, ThresholdMB: 1, MaxSizeMB: 16, Path: t.TempDir(),
		MemoryBudgetMB: 8, MemoryFirst: true,
	})
	payload := bytes.Repeat([]byte("unknown-memory-first"), (2<<20)/len("unknown-memory-first"))
	inMemory, err := CreateBodyStorageFromReader(bytes.NewReader(payload), -1, 4<<20)
	require.NoError(t, err)
	require.False(t, inMemory.IsDisk())
	require.NoError(t, inMemory.Close())

	holder := newMemoryStorage(make([]byte, 7<<20))
	t.Cleanup(func() { _ = holder.Close() })
	spillBefore := GetDiskCacheStats()
	spilled, err := CreateBodyStorageFromReader(bytes.NewReader(payload), -1, 4<<20)
	require.NoError(t, err)
	require.True(t, spilled.IsDisk())
	got, err := spilled.Bytes()
	require.NoError(t, err)
	assert.Equal(t, payload, got)
	assert.Equal(t, spillBefore.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
	require.NoError(t, spilled.Close())
	require.NoError(t, holder.Close())
	WaitForDiskCacheRemover()
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
}

func TestMemoryFirstDisabledOrUnlimitedKeepsDiskPath(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous); WaitForDiskCacheRemover() })
	for _, config := range []DiskCacheConfig{
		{Enabled: true, ThresholdMB: 1, MaxSizeMB: 8, Path: t.TempDir(), MemoryBudgetMB: 8, MemoryFirst: false},
		{Enabled: true, ThresholdMB: 1, MaxSizeMB: 8, Path: t.TempDir(), MemoryBudgetMB: -1, MemoryFirst: true},
	} {
		SetDiskCacheConfig(config)
		storage, err := CreateBodyStorageFromReader(bytes.NewReader(make([]byte, 1<<20)), 1<<20, 2<<20)
		require.NoError(t, err)
		require.True(t, storage.IsDisk())
		require.NoError(t, storage.Close())
		WaitForDiskCacheRemover()
	}
}

func TestMemoryFirstErrorsReturnReservation(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous); WaitForDiskCacheRemover() })
	SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: 8, Path: t.TempDir(), MemoryBudgetMB: 8, MemoryFirst: true})
	payload := bytes.Repeat([]byte("error-memory-first"), 10000)
	before := GetDiskCacheStats()
	broken := errors.New("client aborted")
	_, err := CreateBodyStorageFromReader(io.MultiReader(bytes.NewReader(payload[:100]), iotest.ErrReader(broken)), 2<<20, 4<<20)
	require.ErrorIs(t, err, broken)
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
	_, err = CreateBodyStorageFromReader(bytes.NewReader(payload), 2<<20, 100<<10)
	require.ErrorIs(t, err, ErrRequestBodyTooLarge)
	assert.Equal(t, before.CurrentMemoryUsageBytes, GetDiskCacheStats().CurrentMemoryUsageBytes)
}

func TestBodyStorageFromReaderRefusesWhenMemoryIsExhausted(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 300<<10)

	t.Run("declared body is refused unread", func(t *testing.T) {
		limitBodyMemory(t, 100<<10, DiskCacheConfig{})
		before := bodyMemoryHeld()
		reader := &countingReader{source: bytes.NewReader(payload)}

		storage, err := CreateBodyStorageFromReader(reader, int64(len(payload)), 8<<20)
		require.ErrorIs(t, err, ErrBodyMemoryExhausted)
		assert.Nil(t, storage)
		assert.Zero(t, reader.read)
		assert.Equal(t, before, bodyMemoryHeld())
	})

	t.Run("growing body is refused at the limit", func(t *testing.T) {
		limitBodyMemory(t, 100<<10, DiskCacheConfig{})
		before := bodyMemoryHeld()
		reader := &countingReader{source: bytes.NewReader(payload)}

		_, err := CreateBodyStorageFromReader(reader, -1, 8<<20)
		require.ErrorIs(t, err, ErrBodyMemoryExhausted)
		assert.LessOrEqual(t, reader.read, 100<<10, "no more is read than was reserved")
		assert.Equal(t, before, bodyMemoryHeld())
	})

	t.Run("data already in memory is kept", func(t *testing.T) {
		limitBodyMemory(t, 100<<10, DiskCacheConfig{})
		before := bodyMemoryHeld()

		storage, err := CreateBodyStorage(payload)
		require.NoError(t, err)
		assert.False(t, storage.IsDisk())
		assert.Equal(t, int64(len(payload)), bodyMemoryHeld()-before)
		require.NoError(t, storage.Close())
	})
}

func TestBodyStorageGoesToDiskWhenMemoryIsExhausted(t *testing.T) {
	payload := bytes.Repeat([]byte("disk-bound "), 30000)
	// The threshold alone would keep these bodies in memory.
	disk := func(t *testing.T) DiskCacheConfig {
		return DiskCacheConfig{Enabled: true, ThresholdMB: 4, MaxSizeMB: 16, Path: t.TempDir()}
	}
	read := func(t *testing.T, storage BodyStorage) []byte {
		t.Helper()
		got, err := storage.Bytes()
		require.NoError(t, err)
		return got
	}

	for _, declared := range []int64{int64(len(payload)), -1} {
		t.Run(map[bool]string{true: "declared length", false: "unknown length"}[declared > 0], func(t *testing.T) {
			limitBodyMemory(t, 100<<10, disk(t))
			before := bodyMemoryHeld()

			storage, err := CreateBodyStorageFromReader(bytes.NewReader(payload), declared, 8<<20)
			require.NoError(t, err)
			assert.True(t, storage.IsDisk())
			assert.Equal(t, payload, read(t, storage))
			assert.Equal(t, before, bodyMemoryHeld(), "nothing stays reserved for a body on disk")
			require.NoError(t, storage.Close())
		})
	}

	t.Run("converted upstream body", func(t *testing.T) {
		limitBodyMemory(t, 100<<10, disk(t))
		storage, err := CreateBodyStorage(payload)
		require.NoError(t, err)
		assert.True(t, storage.IsDisk())
		assert.Equal(t, payload, read(t, storage))
		require.NoError(t, storage.Close())
	})

	t.Run("body within the budget stays in memory", func(t *testing.T) {
		limitBodyMemory(t, 1<<20, disk(t))
		storage, err := CreateBodyStorageFromReader(bytes.NewReader(payload), int64(len(payload)), 8<<20)
		require.NoError(t, err)
		assert.False(t, storage.IsDisk())
		require.NoError(t, storage.Close())
	})

	t.Run("unknown length reaching the threshold", func(t *testing.T) {
		config := disk(t)
		config.ThresholdMB = 1
		limitBodyMemory(t, 8<<20, config)
		before := bodyMemoryHeld()
		large := bytes.Repeat(payload, 5)

		storage, err := CreateBodyStorageFromReader(bytes.NewReader(large), -1, 8<<20)
		require.NoError(t, err)
		assert.True(t, storage.IsDisk())
		assert.Equal(t, large, read(t, storage))
		assert.Equal(t, before, bodyMemoryHeld(), "a disk body holds no body-memory copy")
		require.NoError(t, storage.Close())
		WaitForDiskCacheRemover()
	})
}

func TestBodyStorageFromReaderAdmitsDiskBodiesBeforeReading(t *testing.T) {
	previous := GetDiskCacheConfig()
	WaitForDiskCacheRemover()
	before := GetDiskCacheStats()
	t.Cleanup(func() {
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
		assert.Equal(t, before.CurrentDiskUsageBytes, GetDiskCacheStats().CurrentDiskUsageBytes)
		assert.Equal(t, before.ActiveDiskFiles, GetDiskCacheStats().ActiveDiskFiles)
	})
	SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: 8, Path: t.TempDir(), MemoryBudgetMB: 1})
	payload := bytes.Repeat([]byte("x"), 4<<20)
	var storages []BodyStorage
	for range 2 {
		storage, err := CreateBodyStorageFromReader(bytes.NewReader(payload), int64(len(payload)), 8<<20)
		require.NoError(t, err)
		require.True(t, storage.IsDisk())
		storages = append(storages, storage)
	}
	reader := &countingReader{source: bytes.NewReader(payload)}
	storage, err := CreateBodyStorageFromReader(reader, int64(len(payload)), 8<<20)
	require.ErrorIs(t, err, ErrBodyMemoryExhausted)
	assert.Nil(t, storage)
	assert.Zero(t, reader.read, "a body rejected at admission is not read")
	for _, storage := range storages {
		require.NoError(t, storage.Close())
	}
}

func TestDiskStorageFromReaderKeepsBodiesLongerThanDeclaredLength(t *testing.T) {
	payload := bytes.Repeat([]byte("z"), 128<<10)
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous) })

	t.Run("straight to disk", func(t *testing.T) {
		SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 0, MaxSizeMB: 8, Path: t.TempDir(), MemoryBudgetMB: -1})
		WaitForDiskCacheRemover()
		before := GetDiskCacheStats().CurrentDiskUsageBytes
		storage, err := CreateBodyStorageFromReader(bytes.NewReader(payload), 100, 8<<20)
		require.NoError(t, err)
		require.True(t, storage.IsDisk())
		data, err := storage.Bytes()
		require.NoError(t, err)
		assert.Equal(t, payload, data)
		assert.Equal(t, before+int64(len(payload)), GetDiskCacheStats().CurrentDiskUsageBytes)
		require.NoError(t, storage.Close())
		WaitForDiskCacheRemover()
		assert.Equal(t, before, GetDiskCacheStats().CurrentDiskUsageBytes)
	})

	t.Run("after spilling from memory", func(t *testing.T) {
		SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: 8, Path: t.TempDir(), MemoryBudgetMB: 3})
		WaitForDiskCacheRemover()
		largePayload := bytes.Repeat([]byte("q"), 2<<20)
		before := GetDiskCacheStats().CurrentDiskUsageBytes
		storage, err := CreateBodyStorageFromReader(bytes.NewReader(largePayload), 100, 8<<20)
		require.NoError(t, err)
		require.True(t, storage.IsDisk())
		data, err := storage.Bytes()
		require.NoError(t, err)
		assert.Equal(t, largePayload, data)
		assert.Equal(t, before+int64(len(largePayload)), GetDiskCacheStats().CurrentDiskUsageBytes)
		require.NoError(t, storage.Close())
		WaitForDiskCacheRemover()
		assert.Equal(t, before, GetDiskCacheStats().CurrentDiskUsageBytes)
	})
}

func TestUnknownDiskBodiesReleaseReservationsWhenTheCapIsReached(t *testing.T) {
	previous := GetDiskCacheConfig()
	WaitForDiskCacheRemover()
	before := GetDiskCacheStats()
	t.Cleanup(func() {
		SetDiskCacheConfig(previous)
		assert.Equal(t, before.CurrentDiskUsageBytes, GetDiskCacheStats().CurrentDiskUsageBytes)
		assert.Equal(t, before.ActiveDiskFiles, GetDiskCacheStats().ActiveDiskFiles)
	})
	SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: 8, Path: t.TempDir(), MemoryBudgetMB: -1})
	payload := bytes.Repeat([]byte("u"), 4<<20)
	var stored []BodyStorage
	var diskBodies int
	var diskBytes int64
	for range 8 {
		storage, err := CreateBodyStorageFromReader(bytes.NewReader(payload), -1, 8<<20)
		if err == nil {
			stored = append(stored, storage)
			if storage.IsDisk() {
				diskBodies++
				diskBytes += storage.Size()
			}
			continue
		}
		require.ErrorIs(t, err, ErrBodyMemoryExhausted)
		assert.Equal(t, http.StatusServiceUnavailable, RequestBodyErrorStatus(err))
	}
	assert.NotEmpty(t, stored)
	assert.Equal(t, 2, diskBodies, "the 8 MiB cap admits two sequential 4 MiB disk bodies")
	assert.Equal(t, before.CurrentDiskUsageBytes+diskBytes, GetDiskCacheStats().CurrentDiskUsageBytes)
	for _, storage := range stored {
		require.NoError(t, storage.Close())
	}
	WaitForDiskCacheRemover()
	assert.Equal(t, before.CurrentDiskUsageBytes, GetDiskCacheStats().CurrentDiskUsageBytes)
}

func TestBodyStorageFromReaderReturnsItsReservationOnFailure(t *testing.T) {
	payload := bytes.Repeat([]byte("y"), 200<<10)

	t.Run("too large", func(t *testing.T) {
		limitBodyMemory(t, 1<<20, DiskCacheConfig{})
		for _, declared := range []int64{int64(len(payload)), -1, 10} {
			_, err := CreateBodyStorageFromReader(bytes.NewReader(payload), declared, 100<<10)
			require.ErrorIs(t, err, ErrRequestBodyTooLarge)
		}
	})

	t.Run("broken upload", func(t *testing.T) {
		limitBodyMemory(t, 1<<20, DiskCacheConfig{})
		broken := errors.New("connection reset")
		reader := io.MultiReader(bytes.NewReader(payload[:1000]), iotest.ErrReader(broken))
		_, err := CreateBodyStorageFromReader(reader, int64(len(payload)), 8<<20)
		require.ErrorIs(t, err, broken)
	})

	t.Run("at the limit exactly", func(t *testing.T) {
		limitBodyMemory(t, 1<<20, DiskCacheConfig{})
		storage, err := CreateBodyStorageFromReader(bytes.NewReader(payload), -1, int64(len(payload)))
		require.NoError(t, err)
		assert.Equal(t, int64(len(payload)), storage.Size())
		require.NoError(t, storage.Close())
	})
}

func TestBodyMemoryBudgetSetting(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous) })

	SetDiskCacheConfig(DiskCacheConfig{MemoryBudgetMB: 512})
	assert.Equal(t, int64(512<<20), GetBodyMemoryBudgetBytes())
	assert.Equal(t, int64(512<<20), GetDiskCacheStats().MemoryBudgetBytes)

	SetDiskCacheConfig(DiskCacheConfig{MemoryBudgetMB: -1})
	assert.Zero(t, GetBodyMemoryBudgetBytes(), "a negative setting removes the limit")
	storage, err := CreateBodyStorageFromReader(bytes.NewReader(make([]byte, 1<<20)), 1<<20, 8<<20)
	require.NoError(t, err)
	require.NoError(t, storage.Close())

	SetDiskCacheConfig(DiskCacheConfig{})
	assert.Equal(t, automaticBodyMemoryBudget(), GetBodyMemoryBudgetBytes())
}

func TestRequestBodyRefusedForMemoryAsksToRetry(t *testing.T) {
	limitBodyMemory(t, 100<<10, DiskCacheConfig{})
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(make([]byte, 300<<10)))

	_, err := GetBodyStorage(c)
	require.ErrorIs(t, err, ErrBodyMemoryExhausted)
	assert.Equal(t, http.StatusServiceUnavailable, RequestBodyErrorStatus(err))
	assert.Equal(t, "5", recorder.Header().Get("Retry-After"))
	_, again := GetBodyStorage(c)
	require.ErrorIs(t, again, ErrBodyMemoryExhausted, "a later reader of the same request gets the same answer")

	assert.Equal(t, http.StatusRequestEntityTooLarge, RequestBodyErrorStatus(ErrRequestBodyTooLarge))
	assert.Equal(t, http.StatusBadRequest, RequestBodyErrorStatus(io.ErrUnexpectedEOF))
	assert.Equal(t, http.StatusRequestTimeout, RequestBodyErrorStatus(ErrRequestBodyTooSlow))
}
