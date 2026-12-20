package common

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReplayableBodiesOverOneStorageKeepOwnCursors(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous) })
	payload := []byte(`{"model":"test-model","input":"` + strings.Repeat("x", 4<<10) + `"}`)
	for _, disk := range []bool{false, true} {
		t.Run(map[bool]string{false: "memory", true: "file"}[disk], func(t *testing.T) {
			SetDiskCacheConfig(DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
			storage, err := CreateBodyStorage(payload)
			require.NoError(t, err)
			t.Cleanup(func() {
				require.NoError(t, storage.Close())
				WaitForDiskCacheRemover()
			})
			require.Equal(t, disk, storage.IsDisk())

			// The transport may still be writing attempt 1 when the retry loop
			// seeks the shared cursor and attempt 2 forwards the same body.
			first, err := http.NewRequest(http.MethodPost, "https://example.com", NewReplayableBodyReader(storage))
			require.NoError(t, err)
			head := make([]byte, len(payload)/2)
			_, err = io.ReadFull(first.Body, head)
			require.NoError(t, err)
			_, err = storage.Seek(0, io.SeekStart)
			require.NoError(t, err)
			secondBody := NewReplayableBodyReader(storage)
			second, err := http.NewRequest(http.MethodPost, "https://example.com", secondBody)
			require.NoError(t, err)
			sent, err := io.ReadAll(second.Body)
			require.NoError(t, err)
			assert.Equal(t, payload, sent)
			rest, err := io.ReadAll(first.Body)
			require.NoError(t, err)
			assert.Equal(t, payload, append(head, rest...))

			// Closing request bodies, as net/http does, keeps the storage for
			// GetBody replays and later attempts.
			require.NoError(t, first.Body.Close())
			require.NoError(t, second.Body.Close())
			_, err = first.Body.Read(make([]byte, 1))
			assert.ErrorIs(t, err, http.ErrBodyReadAfterClose)
			replay, err := secondBody.NewReader()
			require.NoError(t, err)
			replayed, err := io.ReadAll(replay)
			require.NoError(t, err)
			require.NoError(t, replay.Close())
			assert.Equal(t, payload, replayed)

			require.NoError(t, storage.Close())
			_, err = io.ReadAll(NewReplayableBodyReader(storage))
			assert.ErrorIs(t, err, ErrStorageClosed)
		})
	}
}

func TestUnmarshalBodyReusableNoCopySurvivesBodyReplacement(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous) })
	input := strings.Repeat("image-data", 32<<10)
	payload := []byte(`{"model":"first","input":"` + input + `","metadata":{"count":0,"enabled":false}}`)
	for _, disk := range []bool{false, true} {
		name := "memory"
		if disk {
			name = "file"
		}
		t.Run(name, func(t *testing.T) {
			SetDiskCacheConfig(DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
			storage, err := CreateBodyStorage(payload)
			require.NoError(t, err)
			t.Cleanup(func() {
				require.NoError(t, storage.Close())
				WaitForDiskCacheRemover()
			})
			require.Equal(t, disk, storage.IsDisk())
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(payload))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(KeyBodyStorage, storage)
			var decoded struct {
				Model    string          `json:"model"`
				Input    string          `json:"input"`
				Metadata json.RawMessage `json:"metadata"`
			}
			require.NoError(t, UnmarshalBodyReusableNoCopy(c, &decoded))
			assert.Equal(t, "first", decoded.Model)
			assert.Equal(t, input, decoded.Input)
			assert.Equal(t, `{"count":0,"enabled":false}`, string(decoded.Metadata))
			replayed, err := io.ReadAll(c.Request.Body)
			require.NoError(t, err)
			assert.Equal(t, payload, replayed)
			replacement, err := CreateBodyStorage([]byte(`{"model":"second"}`))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, replacement.Close()) })
			c.Set(KeyBodyStorage, replacement)
			require.NoError(t, storage.Close())
			var next map[string]any
			require.NoError(t, UnmarshalBodyReusableNoCopy(c, &next))
			assert.Equal(t, "second", next["model"])
			assert.Equal(t, "first", decoded.Model)
			assert.Equal(t, input, decoded.Input)
			assert.Equal(t, `{"count":0,"enabled":false}`, string(decoded.Metadata))
		})
	}
}

func TestMultipartBodyStorageReplaysFilesAndFields(t *testing.T) {
	previous := GetDiskCacheConfig()
	previousLimit := constant.MaxFileDownloadMB
	t.Cleanup(func() { SetDiskCacheConfig(previous); constant.MaxFileDownloadMB = previousLimit })
	constant.MaxFileDownloadMB = 1
	fileContents := bytes.Repeat([]byte("image"), 300000)
	var payload bytes.Buffer
	writer := multipart.NewWriter(&payload)
	require.NoError(t, writer.WriteField("tag", "one"))
	require.NoError(t, writer.WriteField("tag", "two"))
	part, err := writer.CreateFormFile("image", "image.png")
	require.NoError(t, err)
	_, err = part.Write(fileContents)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	for _, disk := range []bool{false, true} {
		t.Run(map[bool]string{false: "memory", true: "file"}[disk], func(t *testing.T) {
			SetDiskCacheConfig(DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
			storage, err := CreateBodyStorage(payload.Bytes())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, storage.Close()) })
			require.Equal(t, disk, storage.IsDisk())
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(payload.Bytes()))
			c.Request.Header.Set("Content-Type", writer.FormDataContentType())
			c.Set(KeyBodyStorage, storage)
			form, err := ParseMultipartFormReusable(c)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, form.RemoveAll()) })
			assert.Equal(t, []string{"one", "two"}, form.Value["tag"])
			require.Len(t, form.File["image"], 1)
			file, err := form.File["image"][0].Open()
			require.NoError(t, err)
			actual, err := io.ReadAll(file)
			require.NoError(t, err)
			require.NoError(t, file.Close())
			assert.Equal(t, fileContents, actual)
			// Upstream rebuilding may have replaced the multipart boundary.
			c.Request.Header.Set("Content-Type", "multipart/form-data; boundary=outbound")
			var fields map[string]any
			require.NoError(t, UnmarshalBodyReusableNoCopy(c, &fields))
			assert.Equal(t, map[string]any{"tag": []any{"one", "two"}}, fields)
			replay, err := io.ReadAll(c.Request.Body)
			require.NoError(t, err)
			assert.Equal(t, payload.Bytes(), replay)
		})
	}
}

func TestReusableJSONBodyRequiresOneCompleteValue(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous) })
	for _, contentType := range []string{"application/json", "multipart/form-data"} {
		for _, disk := range []bool{false, true} {
			for _, suffix := range []string{" \n\t", " {}", " null", " garbage"} {
				t.Run(contentType+"/"+map[bool]string{false: "memory", true: "file"}[disk]+"/"+suffix, func(t *testing.T) {
					SetDiskCacheConfig(DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
					body := `{"ignored":"` + strings.Repeat("a", 256<<10) + `","n":0}` + suffix
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = httptest.NewRequest(http.MethodPost, "/body", strings.NewReader(body))
					c.Request.Header.Set("Content-Type", contentType)
					t.Cleanup(func() { CleanupBodyStorage(c) })
					var decoded struct {
						N *uint `json:"n"`
					}
					err := UnmarshalBodyReusableNoCopy(c, &decoded)
					if strings.TrimSpace(suffix) != "" {
						require.Error(t, err)
						return
					}
					require.NoError(t, err)
					require.NotNil(t, decoded.N)
					assert.Zero(t, *decoded.N)
				})
			}
		}
	}
}

func BenchmarkUnmarshalBodyReusableImageRequest(b *testing.B) {
	previous := GetDiskCacheConfig()
	SetDiskCacheConfig(DiskCacheConfig{MaxSizeMB: 16, Path: b.TempDir()})
	b.Cleanup(func() { SetDiskCacheConfig(previous) })
	payload := []byte(`{"model":"image-model","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + strings.Repeat("A", 1<<20) + `"}}]}]}`)
	for _, mode := range []string{"memory_copy", "memory_no_copy", "file_read_all", "file_stream"} {
		b.Run(mode, func(b *testing.B) {
			var storage BodyStorage
			if strings.HasPrefix(mode, "file") {
				var err error
				storage, err = newDiskStorage(payload, GetDiskCachePath())
				require.NoError(b, err)
			} else {
				storage = newMemoryStorage(payload)
			}
			b.Cleanup(func() { require.NoError(b, storage.Close()) })
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(payload))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(KeyBodyStorage, storage)
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			for b.Loop() {
				var request dto.GeneralOpenAIRequest
				var err error
				switch mode {
				case "memory_no_copy":
					err = UnmarshalBodyReusableNoCopy(c, &request)
				case "file_read_all":
					var data []byte
					data, err = storage.Bytes()
					if err == nil {
						err = Unmarshal(data, &request)
					}
				default:
					err = UnmarshalBodyReusable(c, &request)
				}
				require.NoError(b, err)
			}
		})
	}
}

func BenchmarkMultipartBodyStorage(b *testing.B) {
	previous := GetDiskCacheConfig()
	previousLimit := constant.MaxFileDownloadMB
	SetDiskCacheConfig(DiskCacheConfig{MaxSizeMB: 16, Path: b.TempDir()})
	constant.MaxFileDownloadMB = 1
	b.Cleanup(func() { SetDiskCacheConfig(previous); constant.MaxFileDownloadMB = previousLimit })
	var payload bytes.Buffer
	writer := multipart.NewWriter(&payload)
	require.NoError(b, writer.WriteField("model", "image-model"))
	part, err := writer.CreateFormFile("image", "image.png")
	require.NoError(b, err)
	_, err = io.Copy(part, strings.NewReader(strings.Repeat("A", 8<<20)))
	require.NoError(b, err)
	require.NoError(b, writer.Close())
	storage, err := newDiskStorage(payload.Bytes(), GetDiskCachePath())
	require.NoError(b, err)
	b.Cleanup(func() { require.NoError(b, storage.Close()) })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Set(KeyBodyStorage, storage)
	for _, mode := range []string{"file_read_all", "file_stream"} {
		b.Run(mode, func(b *testing.B) {
			b.SetBytes(storage.Size())
			b.ReportAllocs()
			for b.Loop() {
				var form *multipart.Form
				if mode == "file_read_all" {
					body, err := storage.Bytes()
					require.NoError(b, err)
					form, err = multipart.NewReader(bytes.NewReader(body), writer.Boundary()).ReadForm(multipartMemoryLimit())
					require.NoError(b, err)
				} else {
					var err error
					form, err = ParseMultipartFormReusable(c)
					require.NoError(b, err)
				}
				require.NoError(b, form.RemoveAll())
			}
		})
	}
}

func TestOwnedReplayableBodyReleasesStorageOnceSent(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous) })
	payload := []byte(`{"model":"test-model","input":"` + strings.Repeat("x", 4<<10) + `"}`)
	for _, disk := range []bool{false, true} {
		t.Run(map[bool]string{false: "memory", true: "file"}[disk], func(t *testing.T) {
			SetDiskCacheConfig(DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
			WaitForDiskCacheRemover()
			buffersBefore := GetDiskCacheStats().ActiveMemoryBuffers
			filesBefore := GetDiskCacheStats().ActiveDiskFiles
			storage, err := CreateBodyStorage(bytes.Clone(payload))
			require.NoError(t, err)
			require.Equal(t, disk, storage.IsDisk())

			body := NewOwnedReplayableBodyReader(storage)
			release := body.(interface{ ReleaseSent() })
			head := make([]byte, len(payload)/2)
			_, err = io.ReadFull(body, head)
			require.NoError(t, err)

			// An early answer must not take the rest of the body away from
			// the transport, nor the replay source.
			release.ReleaseSent()
			replay, err := body.NewReader()
			require.NoError(t, err)
			rest, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.Equal(t, payload, append(head, rest...))

			release.ReleaseSent()
			WaitForDiskCacheRemover()
			_, err = body.NewReader()
			assert.ErrorIs(t, err, ErrStorageClosed)
			_, err = storage.Bytes()
			assert.ErrorIs(t, err, ErrStorageClosed)
			assert.Equal(t, buffersBefore, GetDiskCacheStats().ActiveMemoryBuffers)
			assert.Equal(t, filesBefore, GetDiskCacheStats().ActiveDiskFiles)

			// A replay the transport opened before the answer still completes.
			replayed, err := io.ReadAll(replay)
			require.NoError(t, err)
			require.NoError(t, replay.Close())
			assert.Equal(t, payload, replayed)

			// The handler's deferred close finds nothing left to release.
			require.NoError(t, storage.Close())
			WaitForDiskCacheRemover()
			assert.Equal(t, buffersBefore, GetDiskCacheStats().ActiveMemoryBuffers)
			assert.Equal(t, filesBefore, GetDiskCacheStats().ActiveDiskFiles)
		})
	}
}

func TestSharedReplayableBodyKeepsRequestStorageWhenSent(t *testing.T) {
	payload := []byte(`{"model":"test-model"}`)
	storage, err := CreateBodyStorage(bytes.Clone(payload))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, storage.Close()) })

	// A pass-through body reads the client's request storage, which the
	// retry loop and settlement still use after the upstream has answered.
	body := NewReplayableBodyReader(storage)
	_, err = io.ReadAll(body)
	require.NoError(t, err)
	body.(interface{ ReleaseSent() }).ReleaseSent()

	kept, err := storage.Bytes()
	require.NoError(t, err)
	assert.Equal(t, payload, kept)
}

func TestCreateBodyStorageDiskReservationCapDuringWrite(t *testing.T) {
	previous := GetDiskCacheConfig()
	previousWrite := writeDiskStorageFile
	WaitForDiskCacheRemover()
	t.Cleanup(func() {
		writeDiskStorageFile = previousWrite
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled:     true,
		ThresholdMB: 1,
		MaxSizeMB:   1,
		Path:        t.TempDir(),
	})
	before := GetDiskCacheStats()
	maxBytes := GetDiskCacheMaxSizeBytes()
	size := int64(1 << 20)

	var (
		second      BodyStorage
		secondErr   error
		midBytes    int64
		reentered   bool
		nestedCalls int
	)
	writeDiskStorageFile = func(file *os.File, data []byte) (int, error) {
		nestedCalls++
		if !reentered {
			reentered = true
			second, secondErr = CreateBodyStorage(make([]byte, size))
			midBytes = GetDiskCacheStats().CurrentDiskUsageBytes
		}
		return file.Write(data)
	}

	first, err := CreateBodyStorage(make([]byte, size))
	require.NoError(t, err)
	t.Cleanup(func() { _ = first.Close() })
	require.True(t, first.IsDisk())
	require.True(t, reentered)
	require.NoError(t, secondErr)
	require.NotNil(t, second)
	t.Cleanup(func() { _ = second.Close() })
	require.False(t, second.IsDisk())
	assert.Equal(t, 1, nestedCalls)
	assert.LessOrEqual(t, midBytes, maxBytes)

	during := GetDiskCacheStats()
	assert.Equal(t, before.ActiveDiskFiles+1, during.ActiveDiskFiles)
	assert.Equal(t, before.CurrentDiskUsageBytes+size, during.CurrentDiskUsageBytes)
	assert.LessOrEqual(t, during.CurrentDiskUsageBytes, maxBytes)
	assert.Equal(t, before.ActiveMemoryBuffers+1, during.ActiveMemoryBuffers)
	assert.Equal(t, before.CurrentMemoryUsageBytes+size, during.CurrentMemoryUsageBytes)

	require.NoError(t, first.Close())
	require.NoError(t, second.Close())
	WaitForDiskCacheRemover()

	after := GetDiskCacheStats()
	assert.Equal(t, before.ActiveDiskFiles, after.ActiveDiskFiles)
	assert.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)
	assert.Equal(t, before.ActiveMemoryBuffers, after.ActiveMemoryBuffers)
	assert.Equal(t, before.CurrentMemoryUsageBytes, after.CurrentMemoryUsageBytes)
}

func TestWriteReservedDiskCacheFileCapDuringWriteAndRollback(t *testing.T) {
	previous := GetDiskCacheConfig()
	previousWrite := writeDiskStorageFile
	WaitForDiskCacheRemover()
	t.Cleanup(func() {
		writeDiskStorageFile = previousWrite
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled:     true,
		ThresholdMB: 1,
		MaxSizeMB:   1,
		Path:        t.TempDir(),
	})
	before := GetDiskCacheStats()
	maxBytes := GetDiskCacheMaxSizeBytes()
	size := int64(1 << 20)

	var (
		secondPath string
		secondErr  error
		midBytes   int64
		reentered  bool
	)
	writeDiskStorageFile = func(file *os.File, data []byte) (int, error) {
		if !reentered {
			reentered = true
			secondPath, _, secondErr = WriteReservedDiskCacheFile(DiskCacheTypeFile, make([]byte, size))
			midBytes = GetDiskCacheStats().CurrentDiskUsageBytes
		}
		return file.Write(data)
	}

	firstPath, release, err := WriteReservedDiskCacheFile(DiskCacheTypeFile, make([]byte, size))
	require.NoError(t, err)
	t.Cleanup(func() {
		release()
		_ = os.Remove(firstPath)
	})
	require.True(t, reentered)
	assert.ErrorIs(t, secondErr, ErrDiskCacheFull)
	assert.Empty(t, secondPath)
	assert.LessOrEqual(t, midBytes, maxBytes)

	during := GetDiskCacheStats()
	assert.Equal(t, before.ActiveDiskFiles+1, during.ActiveDiskFiles)
	assert.Equal(t, before.CurrentDiskUsageBytes+size, during.CurrentDiskUsageBytes)
	assert.LessOrEqual(t, during.CurrentDiskUsageBytes, maxBytes)

	release()
	release() // idempotent
	require.NoError(t, os.Remove(firstPath))

	after := GetDiskCacheStats()
	assert.Equal(t, before.ActiveDiskFiles, after.ActiveDiskFiles)
	assert.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)

	// Forced write failure releases the reservation and removes the partial file.
	writeDiskStorageFile = func(file *os.File, data []byte) (int, error) {
		n, _ := file.Write(data[:16])
		return n, errors.New("forced file cache write failure")
	}
	failedPath, failedRelease, err := WriteReservedDiskCacheFile(DiskCacheTypeFile, make([]byte, size))
	require.Error(t, err)
	assert.Empty(t, failedPath)
	assert.Nil(t, failedRelease)
	assert.Equal(t, before.ActiveDiskFiles, GetDiskCacheStats().ActiveDiskFiles)
	assert.Equal(t, before.CurrentDiskUsageBytes, GetDiskCacheStats().CurrentDiskUsageBytes)
	entries, err := os.ReadDir(GetDiskCacheDir())
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestCachedFileDataCloseReleasesReservationWhenFileRemoved(t *testing.T) {
	previous := GetDiskCacheConfig()
	WaitForDiskCacheRemover()
	t.Cleanup(func() {
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled:     true,
		ThresholdMB: 1,
		MaxSizeMB:   2,
		Path:        t.TempDir(),
	})
	before := GetDiskCacheStats()
	size := int64(1 << 20)

	diskPath, release, err := WriteReservedDiskCacheFile(DiskCacheTypeFile, make([]byte, size))
	require.NoError(t, err)

	cached := types.NewDiskCachedData(diskPath, "application/octet-stream", size)
	cached.DiskSize = size
	cached.OnClose = func(int64) {
		release()
	}

	during := GetDiskCacheStats()
	assert.Equal(t, before.ActiveDiskFiles+1, during.ActiveDiskFiles)
	assert.Equal(t, before.CurrentDiskUsageBytes+size, during.CurrentDiskUsageBytes)

	// Simulate CleanupOldDiskCacheFiles removing the file before Close.
	require.NoError(t, os.Remove(diskPath))

	require.NoError(t, cached.Close())
	require.NoError(t, cached.Close())

	after := GetDiskCacheStats()
	assert.Equal(t, before.ActiveDiskFiles, after.ActiveDiskFiles)
	assert.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)
}

func TestCreateBodyStorageDiskReservationCapConcurrent(t *testing.T) {
	previous := GetDiskCacheConfig()
	WaitForDiskCacheRemover()
	t.Cleanup(func() {
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})
	const (
		goroutines = 12
		capFiles   = 3
		bodySize   = int64(1 << 20)
	)
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled:     true,
		ThresholdMB: 1,
		MaxSizeMB:   capFiles,
		Path:        t.TempDir(),
	})
	before := GetDiskCacheStats()
	maxBytes := GetDiskCacheMaxSizeBytes()

	storages := make([]BodyStorage, goroutines)
	errs := make([]error, goroutines)
	observedBytes := make([]int64, goroutines)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range goroutines {
		wg.Go(func() {
			<-start
			storages[i], errs[i] = CreateBodyStorage(make([]byte, bodySize))
			observedBytes[i] = GetDiskCacheStats().CurrentDiskUsageBytes
		})
	}
	close(start)
	wg.Wait()

	diskCount := 0
	for i := range goroutines {
		require.NoError(t, errs[i])
		require.NotNil(t, storages[i])
		assert.LessOrEqual(t, observedBytes[i], maxBytes)
		if storages[i].IsDisk() {
			diskCount++
		}
	}
	assert.LessOrEqual(t, diskCount, capFiles)
	during := GetDiskCacheStats()
	assert.Equal(t, before.ActiveDiskFiles+int64(diskCount), during.ActiveDiskFiles)
	assert.Equal(t, before.CurrentDiskUsageBytes+int64(diskCount)*bodySize, during.CurrentDiskUsageBytes)
	assert.LessOrEqual(t, during.CurrentDiskUsageBytes, maxBytes)

	for _, storage := range storages {
		require.NoError(t, storage.Close())
	}
	WaitForDiskCacheRemover()

	after := GetDiskCacheStats()
	assert.Equal(t, before.ActiveDiskFiles, after.ActiveDiskFiles)
	assert.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)
	assert.Equal(t, before.ActiveMemoryBuffers, after.ActiveMemoryBuffers)
	assert.Equal(t, before.CurrentMemoryUsageBytes, after.CurrentMemoryUsageBytes)
}

func TestCreateBodyStorageDiskWriteFailureReturnsReservation(t *testing.T) {
	previous := GetDiskCacheConfig()
	previousWrite := writeDiskStorageFile
	WaitForDiskCacheRemover()
	t.Cleanup(func() {
		writeDiskStorageFile = previousWrite
		SetDiskCacheConfig(previous)
		WaitForDiskCacheRemover()
	})
	SetDiskCacheConfig(DiskCacheConfig{
		Enabled:     true,
		ThresholdMB: 1,
		MaxSizeMB:   2,
		Path:        t.TempDir(),
	})
	before := GetDiskCacheStats()
	writeDiskStorageFile = func(file *os.File, data []byte) (int, error) {
		n, _ := file.Write(data[:16])
		return n, errors.New("forced disk write failure")
	}

	size := int64(1 << 20)
	storage, err := CreateBodyStorage(make([]byte, size))
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })
	require.False(t, storage.IsDisk())

	during := GetDiskCacheStats()
	assert.Equal(t, before.ActiveDiskFiles, during.ActiveDiskFiles)
	assert.Equal(t, before.CurrentDiskUsageBytes, during.CurrentDiskUsageBytes)
	assert.Equal(t, before.ActiveMemoryBuffers+1, during.ActiveMemoryBuffers)
	assert.Equal(t, before.CurrentMemoryUsageBytes+size, during.CurrentMemoryUsageBytes)

	entries, err := os.ReadDir(GetDiskCacheDir())
	require.NoError(t, err)
	assert.Empty(t, entries)

	require.NoError(t, storage.Close())
	WaitForDiskCacheRemover()

	after := GetDiskCacheStats()
	assert.Equal(t, before.ActiveDiskFiles, after.ActiveDiskFiles)
	assert.Equal(t, before.CurrentDiskUsageBytes, after.CurrentDiskUsageBytes)
	assert.Equal(t, before.ActiveMemoryBuffers, after.ActiveMemoryBuffers)
	assert.Equal(t, before.CurrentMemoryUsageBytes, after.CurrentMemoryUsageBytes)
}
