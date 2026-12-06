package common

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Source fixtures only in this tranche; do not run in parallel because the
// ordinary configured body/cache limits are process globals.
type inspectionReadProbe struct {
	reader io.Reader
	read   int
	closed int
}

func (p *inspectionReadProbe) Read(b []byte) (int, error) {
	n, err := p.reader.Read(b)
	p.read += n
	return n, err
}
func (p *inspectionReadProbe) Close() error { p.closed++; return nil }

func inspectionLimitContext(t *testing.T, body io.Reader) (*gin.Context, *inspectionReadProbe) {
	t.Helper()
	oldLimit, oldCache := constant.MaxRequestBodyMB, GetDiskCacheConfig()
	constant.MaxRequestBodyMB = 128
	SetDiskCacheConfig(DiskCacheConfig{})
	t.Cleanup(func() { constant.MaxRequestBodyMB = oldLimit; SetDiskCacheConfig(oldCache) })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	probe := &inspectionReadProbe{reader: body}
	c.Request.Body = probe
	t.Cleanup(func() { CleanupBodyStorage(c) })
	return c, probe
}

func TestInspectionBodyLimitEnforcedBeforeFreshStorageAndStickyRead(t *testing.T) {
	for _, hint := range []int64{-1, 0, 1, 1 << 40} {
		c, probe := inspectionLimitContext(t, strings.NewReader(strings.Repeat("x", 1024)))
		c.Request.ContentLength = hint
		storage, err := GetBodyStorageLimit(c, 17)
		require.Nil(t, storage)
		require.True(t, IsRequestBodyTooLargeError(err))
		require.Equal(t, 18, probe.read, "at most one overflow sentinel beyond decoded budget")
		require.Equal(t, 1, probe.closed)
		_, exists := c.Get(KeyBodyStorage)
		require.False(t, exists)
		_, again := GetRequestBody(c)
		require.Same(t, err, again)
		require.Equal(t, 18, probe.read)
		require.Equal(t, 1, probe.closed)
	}
}

func TestInspectionBodyLimitPreservesUnchangedBytesStorageAndCleanup(t *testing.T) {
	payload := []byte{' ', '{', '}', '\n', 0, 0xff}
	for _, disk := range []bool{false, true} {
		c, probe := inspectionLimitContext(t, bytes.NewReader(payload))
		SetDiskCacheConfig(DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 8, Path: t.TempDir()})
		c.Request.ContentLength = int64(len(payload))
		storage, err := GetBodyStorageLimit(c, int64(len(payload)))
		require.NoError(t, err)
		require.Equal(t, disk, storage.IsDisk())
		require.Equal(t, 1, probe.closed)
		reader, err := storage.NewReader()
		require.NoError(t, err)
		got, err := io.ReadAll(reader)
		require.NoError(t, err)
		require.NoError(t, reader.Close())
		require.Equal(t, payload, got)
		shared, err := GetBodyStorage(c)
		require.NoError(t, err)
		require.Same(t, storage, shared)
		got, err = shared.Bytes()
		require.NoError(t, err)
		require.Equal(t, payload, got)
		CleanupBodyStorage(c)
		_, err = storage.Bytes()
		require.ErrorIs(t, err, ErrStorageClosed)
		cached, exists := c.Get(KeyBodyStorage)
		require.True(t, exists)
		require.Nil(t, cached)
	}
}

type oversizedInspectionStorage struct {
	BodyStorage
	size                             int64
	seekCalls, byteCalls, closeCalls int
}

func (s *oversizedInspectionStorage) Size() int64                    { return s.size }
func (s *oversizedInspectionStorage) Seek(int64, int) (int64, error) { s.seekCalls++; return 0, nil }
func (s *oversizedInspectionStorage) Bytes() ([]byte, error) {
	s.byteCalls++
	return nil, errors.New("must not materialize")
}
func (s *oversizedInspectionStorage) Close() error { s.closeCalls++; return nil }

func TestInspectionBodyLimitChecksCachedSizeBeforeCopyOrSeek(t *testing.T) {
	c, probe := inspectionLimitContext(t, strings.NewReader("unread"))
	storage := &oversizedInspectionStorage{size: 1 << 30}
	c.Set(KeyBodyStorage, storage)
	_, err := GetBodyStorageLimit(c, 1024)
	require.ErrorIs(t, err, ErrRequestBodyTooLarge)
	require.Zero(t, storage.byteCalls)
	require.Zero(t, storage.seekCalls)
	require.Zero(t, storage.closeCalls, "cleanup remains the owner's responsibility")
	require.Zero(t, probe.read)
	require.Zero(t, probe.closed)
	CleanupBodyStorage(c)
	require.Equal(t, 1, storage.closeCalls)

	c2, probe2 := inspectionLimitContext(t, strings.NewReader("unread"))
	legacy := []byte(strings.Repeat("y", 2048))
	c2.Set(KeyRequestBody, legacy)
	_, err = GetBodyStorageLimit(c2, 1024)
	require.ErrorIs(t, err, ErrRequestBodyTooLarge)
	_, created := c2.Get(KeyBodyStorage)
	require.False(t, created)
	require.Zero(t, probe2.read)
	require.Zero(t, probe2.closed)
	preserved, _ := c2.Get(KeyRequestBody)
	require.Equal(t, legacy, preserved)
}

func TestInspectionBodyLimitCannotRaiseGlobalAndDoesNotChangeOrdinaryPath(t *testing.T) {
	payload := strings.Repeat("x", (1<<20)+1)
	c, probe := inspectionLimitContext(t, strings.NewReader(payload))
	constant.MaxRequestBodyMB = 1
	_, err := GetBodyStorageLimit(c, 2<<20)
	require.True(t, IsRequestBodyTooLargeError(err))
	require.Equal(t, (1<<20)+1, probe.read)

	legacy, legacyProbe := inspectionLimitContext(t, strings.NewReader(payload))
	constant.MaxRequestBodyMB = 0 // Original shared-storage default remains 128 MiB.
	storage, err := GetBodyStorage(legacy)
	require.NoError(t, err)
	got, err := storage.Bytes()
	require.NoError(t, err)
	require.Equal(t, payload, string(got))
	require.Equal(t, len(payload), legacyProbe.read)
}

type inspectionErrorReader struct{ err error }

func (r inspectionErrorReader) Read([]byte) (int, error) { return 0, r.err }

func TestInspectionBodyLimitReadFailureAndInvalidBudgetDoNotFallback(t *testing.T) {
	failure := errors.New("synthetic read failure")
	c, probe := inspectionLimitContext(t, inspectionErrorReader{failure})
	_, err := GetBodyStorageLimit(c, 64)
	require.ErrorIs(t, err, failure)
	require.Equal(t, 1, probe.closed)
	_, again := GetBodyStorage(c)
	require.Same(t, err, again)
	require.Equal(t, 1, probe.closed)
	for _, invalid := range []int64{0, -1} {
		c2, p2 := inspectionLimitContext(t, strings.NewReader("intact"))
		_, err = GetBodyStorageLimit(c2, invalid)
		require.Error(t, err)
		require.Zero(t, p2.read)
		require.Zero(t, p2.closed)
	}
}
