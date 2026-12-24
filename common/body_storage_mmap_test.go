package common

import (
	"bytes"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type bodyCallback func([]byte) error

func (cb bodyCallback) UnmarshalJSON(data []byte) error { return cb(data) }

func bodyTestContext(tb testing.TB, disk bool, payload string) (*gin.Context, BodyStorage) {
	tb.Helper()
	var storage BodyStorage
	if disk {
		previous := GetDiskCacheConfig()
		SetDiskCacheConfig(DiskCacheConfig{Path: tb.TempDir()})
		tb.Cleanup(func() { SetDiskCacheConfig(previous) })
		d, err := newDiskStorage([]byte(payload), GetDiskCachePath())
		require.NoError(tb, err)
		storage = d
	} else {
		storage = newMemoryStorage([]byte(payload))
	}
	tb.Cleanup(func() { require.NoError(tb, storage.Close()) })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(KeyBodyStorage, storage)
	return c, storage
}

func TestSingleBodyDecode(t *testing.T) {
	for _, input := range []string{"", " ", "{", "{}", "{} {}", "{} null", "{} 1", "{} [", "{} garbage", "{} \n"} {
		t.Run(input, func(t *testing.T) {
			calls := 0
			cb := bodyCallback(func([]byte) error { calls++; return nil })
			want := DecodeJsonBody(strings.NewReader(input), &cb)
			expectedCalls := calls
			calls = 0
			got := decodeSingleJSONBytes([]byte(input), &cb)
			assert.Equal(t, expectedCalls, calls)
			if want == nil {
				require.NoError(t, got)
			} else {
				require.EqualError(t, got, want.Error())
				assert.IsType(t, want, got)
			}
		})
	}
	calls := 0
	failure := errors.New("rejected")
	cb := bodyCallback(func([]byte) error { calls++; return failure })
	require.ErrorIs(t, decodeSingleJSONBytes([]byte("{}"), &cb), failure)
	assert.Equal(t, 1, calls)
}

func TestBodyCallbackReentry(t *testing.T) {
	for _, disk := range []bool{false, true} {
		for _, mode := range []string{"read", "close", "concurrent close"} {
			t.Run(map[bool]string{false: "memory", true: "disk"}[disk]+"/"+mode, func(t *testing.T) {
				payload := "\"" + strings.Repeat("a", 256<<10) + "\""
				c, s := bodyTestContext(t, disk, payload)
				entered, resume := make(chan struct{}), make(chan struct{})
				var captured string
				cb := bodyCallback(func(data []byte) error {
					if _, err := s.Seek(1, io.SeekStart); err != nil {
						return err
					}
					if _, err := s.Read(make([]byte, 1)); err != nil {
						return err
					}
					if _, err := s.Bytes(); err != nil {
						return err
					}
					switch mode {
					case "close":
						if err := s.Close(); err != nil {
							return err
						}
					case "concurrent close":
						close(entered)
						<-resume
					}
					captured = string(data)
					return nil
				})
				done := make(chan error, 1)
				go func() { done <- UnmarshalBodyReusable(c, &cb) }()
				if mode == "concurrent close" {
					go func() { <-entered; _ = s.Close(); close(resume) }()
				}
				select {
				case err := <-done:
					if mode == "read" {
						require.NoError(t, err)
						pos, err := s.Seek(0, io.SeekCurrent)
						require.NoError(t, err)
						assert.Zero(t, pos)
						require.NoError(t, c.Request.Body.Close())
						_, err = s.Bytes()
						require.NoError(t, err)
					} else {
						require.ErrorIs(t, err, ErrStorageClosed)
					}
					assert.Equal(t, payload, captured)
				case <-time.After(5 * time.Second):
					t.Fatal("storage callback blocked")
				}
			})
		}
	}
}

func TestDiskBodySnapshotAndReaderLifetime(t *testing.T) {
	payload := strings.Repeat("abcdef", 32768)
	_, s := bodyTestContext(t, true, payload)
	_, err := s.Seek(2, io.SeekStart)
	require.NoError(t, err)
	data, err := s.Bytes()
	require.NoError(t, err)
	other, err := s.Bytes()
	require.NoError(t, err)
	assert.Same(t, &data[0], &other[0])
	assert.Equal(t, len(data), cap(data))
	pos, err := s.Seek(0, io.SeekCurrent)
	require.NoError(t, err)
	assert.Equal(t, int64(2), pos)
	r, err := s.NewReader()
	require.NoError(t, err)
	defer r.Close()
	require.NoError(t, s.Close())
	_, err = s.Bytes()
	require.ErrorIs(t, err, ErrStorageClosed)
	_, err = s.NewReader()
	require.ErrorIs(t, err, ErrStorageClosed)
	assert.Equal(t, payload, string(data))
	buf := make([]byte, 3)
	_, err = r.(io.ReaderAt).ReadAt(buf, 2)
	require.NoError(t, err)
	assert.Equal(t, "cde", string(buf))
	read, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, read))
}

func TestDiskBodyTruncatedBeforeDecode(t *testing.T) {
	c, s := bodyTestContext(t, true, "{}"+strings.Repeat(" ", 128<<10))
	require.NoError(t, s.(*diskStorage).file.Truncate(1))
	require.ErrorIs(t, UnmarshalBodyReusable(c, new(any)), io.ErrUnexpectedEOF)
}

func TestDiskBodyCapturedSiblingAfterClose(t *testing.T) {
	const prefix = `{"Name":"`
	const suffix = `","Hook":true}`
	name := strings.Repeat("a", maxDiskSnapshotBytes-len(prefix)-len(suffix))
	c, s := bodyTestContext(t, true, prefix+name+suffix)
	var dst struct {
		Name string
		Hook bodyCallback
	}
	var captured string
	dst.Hook = func([]byte) error {
		captured = dst.Name
		return nil
	}
	require.NoError(t, UnmarshalBodyReusable(c, &dst))
	require.NoError(t, s.Close())
	assert.Equal(t, name, captured)
}

func TestLargeDiskBodyCloseDuringStream(t *testing.T) {
	const prefix = `{"Hook":true,"Padding":"`
	const suffix = `","End":true}`
	payload := prefix + strings.Repeat("x", maxDiskSnapshotBytes+1-len(prefix)-len(suffix)) + suffix
	c, s := bodyTestContext(t, true, payload)
	d := s.(*diskStorage)
	var dst struct {
		Hook bodyCallback
		End  bool
	}
	dst.Hook = func([]byte) error {
		assert.Nil(t, d.snapshot.Value())
		if err := s.Close(); err != nil {
			return err
		}
		_, err := d.file.Stat()
		return err
	}
	// The final rewind reports closure, but decoding must finish first.
	require.ErrorIs(t, UnmarshalBodyReusable(c, &dst), ErrStorageClosed)
	assert.True(t, dst.End)
	_, err := d.file.Stat()
	require.Error(t, err)
}
