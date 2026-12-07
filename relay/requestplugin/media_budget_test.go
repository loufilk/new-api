package requestplugin

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/pkg/requestpatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/semaphore"
)

var pixelBudgetDecoderID atomic.Uint64

// Register a deterministic decoder at image.Decode's real dispatch boundary.
// Header reads do not decode pixels; the callback observes actual decode entry.
// Unique magic keeps these test-only images separate from real image formats.
func pixelBudgetImage(t *testing.T, name string, pixels int, decode func() (image.Image, error)) inlineMedia {
	t.Helper()
	magic := "pixel-budget:" + t.Name() + ":" + name + ":" + strconv.FormatUint(pixelBudgetDecoderID.Add(1), 10) + ":"
	image.RegisterFormat("png", magic, func(io.Reader) (image.Image, error) {
		return decode()
	}, func(io.Reader) (image.Config, error) {
		return image.Config{ColorModel: color.NRGBAModel, Width: pixels, Height: 1}, nil
	})
	return inlineMedia{path: "/" + name, mime: "image/png", data: base64.StdEncoding.EncodeToString([]byte(magic + strings.Repeat("x", 256)))}
}

func setPixelBudget(t *testing.T, pixels int64) {
	t.Helper()
	previous := processImagePixelBudget
	budget := semaphore.NewWeighted(pixels)
	processImagePixelBudget = func() *semaphore.Weighted { return budget }
	t.Cleanup(func() { processImagePixelBudget = previous })
}

func TestMediaReencodePixelBudgetAcrossRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		setPixelBudget(t, 10)
		pool := imageReencodePool{slots: semaphore.NewWeighted(4), encode: reencodeMedia}
		started := make(chan string, 5)
		var active, peak atomic.Int64
		type job struct {
			media  inlineMedia
			finish chan struct{}
		}
		jobs := make(map[string]job)
		for name, pixels := range map[string]int{"a": 6, "b": 4, "canceled": 1, "big": 8, "small": 2} {
			finish := make(chan struct{})
			media := pixelBudgetImage(t, name, pixels, func() (image.Image, error) {
				n := active.Add(int64(pixels))
				for previous := peak.Load(); n > previous && !peak.CompareAndSwap(previous, n); previous = peak.Load() {
				}
				defer active.Add(-int64(pixels))
				started <- name
				<-finish
				return image.NewNRGBA(image.Rect(0, 0, pixels, 1)), nil
			})
			jobs[name] = job{media: media, finish: finish}
		}
		defer func() {
			for _, job := range jobs {
				select {
				case <-job.finish:
				default:
					close(job.finish)
				}
			}
		}()
		submit := func(ctx context.Context, name string) <-chan []mediaReencodeResult {
			done := make(chan []mediaReencodeResult, 1)
			go func() {
				done <- pool.reencode(ctx, []inlineMedia{jobs[name].media}, []requestpatch.Effect{{Type: requestpatch.EffectMediaReencode, Format: "png"}})
			}()
			synctest.Wait()
			return done
		}
		a := submit(t.Context(), "a")
		require.Equal(t, "a", <-started)
		b := submit(t.Context(), "b")
		require.Equal(t, "b", <-started)
		ctx, cancel := context.WithCancel(t.Context())
		canceled := submit(ctx, "canceled")
		big := submit(t.Context(), "big")
		small := submit(t.Context(), "small")
		require.Empty(t, started, "pixel decoders must wait, despite available CPU slots")
		cancel()
		require.ErrorIs(t, (<-canceled)[0].err, context.Canceled)
		synctest.Wait()
		require.Empty(t, started, "a canceled pixel waiter must never start decoding")

		close(jobs["a"].finish)
		require.NoError(t, (<-a)[0].err)
		synctest.Wait()
		require.Empty(t, started, "later small images must not starve a queued larger image")
		close(jobs["b"].finish)
		require.NoError(t, (<-b)[0].err)
		synctest.Wait()
		require.Len(t, started, 2)
		assert.ElementsMatch(t, []string{"big", "small"}, []string{<-started, <-started})
		assert.EqualValues(t, 10, active.Load())
		close(jobs["big"].finish)
		close(jobs["small"].finish)
		require.NoError(t, (<-big)[0].err)
		require.NoError(t, (<-small)[0].err)
		assert.Zero(t, active.Load())
		assert.EqualValues(t, 10, peak.Load(), "aggregate source pixels admitted to decoding are bounded")
	})
}

// Decoder implementations cannot be interrupted mid-call. Cancellation must
// not make their still-live pixels available to another request prematurely.
func TestMediaReencodePixelBudgetCancellationDuringDecode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		setPixelBudget(t, 4)
		budget := processImagePixelBudget()
		pool := imageReencodePool{slots: semaphore.NewWeighted(2), encode: reencodeMedia}
		started, release := make(chan struct{}), make(chan struct{})
		var releaseOnce sync.Once
		defer releaseOnce.Do(func() { close(release) })
		blocked := pixelBudgetImage(t, "decoding", 4, func() (image.Image, error) {
			close(started)
			<-release
			return image.NewNRGBA(image.Rect(0, 0, 4, 1)), nil
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first := make(chan []mediaReencodeResult, 1)
		go func() {
			first <- pool.reencode(ctx, []inlineMedia{blocked}, []requestpatch.Effect{{Format: "png"}})
		}()
		synctest.Wait()
		<-started
		cancel()
		synctest.Wait()
		require.Empty(t, first, "in-flight decoder must finish before its request returns")

		waitingStarted := make(chan struct{}, 1)
		waiting := pixelBudgetImage(t, "waiting", 4, func() (image.Image, error) {
			waitingStarted <- struct{}{}
			return image.NewNRGBA(image.Rect(0, 0, 4, 1)), nil
		})
		second := make(chan []mediaReencodeResult, 1)
		go func() {
			second <- pool.reencode(t.Context(), []inlineMedia{waiting}, []requestpatch.Effect{{Format: "png"}})
		}()
		synctest.Wait()
		require.Empty(t, waitingStarted, "cancellation must not release pixels still owned by the decoder")
		releaseOnce.Do(func() { close(release) })
		canceled := (<-first)[0]
		require.ErrorIs(t, canceled.err, context.Canceled)
		assert.Empty(t, canceled.ops, "canceled decode must not publish image patches")
		assert.Nil(t, canceled.change)
		completed := (<-second)[0]
		require.NoError(t, completed.err)
		require.NotEmpty(t, completed.ops)
		require.Len(t, waitingStarted, 1)
		require.True(t, budget.TryAcquire(4), "both requests must restore every pixel permit")
		budget.Release(4)
	})
}

func TestMediaReencodePixelBudgetReleasesOnFailure(t *testing.T) {
	for _, failure := range []string{"decode", "panic", "encode"} {
		t.Run(failure, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				setPixelBudget(t, 4)
				pool := imageReencodePool{slots: semaphore.NewWeighted(1), encode: reencodeMedia}
				bad := pixelBudgetImage(t, "bad", 4, func() (image.Image, error) {
					switch failure {
					case "decode":
						return nil, errors.New("decode failed")
					case "panic":
						panic("decode panicked")
					}
					return image.NewNRGBA(image.Rect(0, 0, 4, 1)), nil
				})
				format := "png"
				if failure == "encode" {
					format = "unsupported"
				}
				results := pool.reencode(t.Context(), []inlineMedia{bad}, []requestpatch.Effect{{Format: format}})
				require.Error(t, results[0].err)
				good := pixelBudgetImage(t, "good", 4, func() (image.Image, error) {
					return image.NewNRGBA(image.Rect(0, 0, 4, 1)), nil
				})
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				results = pool.reencode(ctx, []inlineMedia{good}, []requestpatch.Effect{{Format: "png"}})
				require.NoError(t, results[0].err, "failure must release both CPU and pixel permits")
				require.NotEmpty(t, results[0].ops)
			})
		})
	}
}

func TestMediaReencodePixelBudgetKeepsIndividualLimit(t *testing.T) {
	setPixelBudget(t, maxReencodePixels)
	var decoded atomic.Int64
	oversized := pixelBudgetImage(t, "oversized", maxReencodePixels+1, func() (image.Image, error) {
		decoded.Add(1)
		return nil, errors.New("must not decode oversized image")
	})
	pool := imageReencodePool{slots: semaphore.NewWeighted(1), encode: reencodeMedia}
	results := pool.reencode(t.Context(), []inlineMedia{oversized}, []requestpatch.Effect{{Format: "png", MaxSide: 16}})
	require.NoError(t, results[0].err)
	assert.Empty(t, results[0].ops, "over-limit image remains unchanged, even when resize is requested")
	assert.Zero(t, decoded.Load())

	boundary := pixelBudgetImage(t, "boundary", maxReencodePixels, func() (image.Image, error) {
		decoded.Add(1)
		return nil, errors.New("test decoder reached")
	})
	results = pool.reencode(t.Context(), []inlineMedia{boundary}, []requestpatch.Effect{{Format: "png"}})
	require.ErrorContains(t, results[0].err, "cannot be decoded")
	assert.EqualValues(t, 1, decoded.Load(), "an image exactly at the individual limit is still admitted")
}

func TestMediaReencodePixelBudgetPlanCancellation(t *testing.T) {
	setupPlugins(t, `[{"id":"rp","name":"Rp","plugin":"rp-stages","enabled":true,"global":true,"config":{"effects":{"outbound":[{"type":"media.reencode","media":0,"format":"png"}]}}}]`)
	setPixelBudget(t, 4)
	budget := processImagePixelBudget()
	require.NoError(t, budget.Acquire(t.Context(), 4))
	defer budget.Release(4)
	var headers, decodes atomic.Int64
	ready := make(chan struct{})
	magic := "pixel-budget-plan-cancel:" + strconv.FormatUint(pixelBudgetDecoderID.Add(1), 10) + ":"
	image.RegisterFormat("png", magic, func(io.Reader) (image.Image, error) {
		decodes.Add(1)
		return image.NewNRGBA(image.Rect(0, 0, 4, 1)), nil
	}, func(io.Reader) (image.Config, error) {
		// The outbound plugin first reads dimensions. The second header read
		// is reencodeMedia, immediately before pixel admission.
		if headers.Add(1) == 2 {
			close(ready)
		}
		return image.Config{ColorModel: color.NRGBAModel, Width: 4, Height: 1}, nil
	})
	body := []byte(`{"image":"data:image/png;base64,` + base64.StdEncoding.EncodeToString([]byte(magic+strings.Repeat("x", 256))) + `"}`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan Outcome, 1)
	go func() { done <- NewPlan().Run(ctx, Call{Stage: StageOutbound, Body: body}) }()
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("outbound plugin did not reach pixel admission")
	}
	cancel()
	result := <-done
	require.NotNil(t, result.Failed)
	assert.Equal(t, errorMedia, result.Failed.Class)
	assert.Contains(t, result.Failed.Detail, "context canceled")
	assert.Equal(t, body, result.Body, "cancellation must not publish partial image edits")
	assert.Zero(t, decodes.Load(), "Plan.Run must not decode a canceled pixel waiter")
}

// Benchmark the unchanged real PNG-to-JPEG path with no contention. The pixel
// budget is an admission guard, not a claim of increased encoding throughput.
func BenchmarkMediaReencodePixelBudget(b *testing.B) {
	source := image.NewNRGBA(image.Rect(0, 0, 1280, 720))
	for y := range 720 {
		for x := range 1280 {
			source.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: uint8(x + y), A: 255})
		}
	}
	var buffer bytes.Buffer
	require.NoError(b, (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&buffer, source))
	item := inlineMedia{path: "/image", mime: "image/png", data: base64.StdEncoding.EncodeToString(buffer.Bytes())}
	effect := requestpatch.Effect{Format: "jpeg", Quality: 75}
	b.ReportAllocs()
	for b.Loop() {
		_, _, err := reencodeMedia(context.Background(), item, effect)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// Real codecs complement the deterministic admission tests. This is deliberately
// opt-in so ordinary unit tests do not allocate large images. It measures Go heap
// for this workload, not a process-wide memory cap. Run with:
// NEWAPI_LARGE_IMAGE_ACCEPTANCE=1 go test ./relay/requestplugin -run '^TestMediaReencodePixelBudgetRealLargeImages$' -count=1 -v
func TestMediaReencodePixelBudgetRealLargeImages(t *testing.T) {
	if os.Getenv("NEWAPI_LARGE_IMAGE_ACCEPTANCE") != "1" {
		t.Skip("set NEWAPI_LARGE_IMAGE_ACCEPTANCE=1 for real large-image acceptance")
	}
	setPixelBudget(t, maxReencodePixels)
	const width, height = 6000, 5000 // 30 MP: one fits the 40 MP aggregate budget.
	source := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			source.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: uint8(x + y), A: 255})
		}
	}
	var buffer bytes.Buffer
	require.NoError(t, (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buffer, source))
	item := inlineMedia{path: "/image", mime: "image/png", data: base64.StdEncoding.EncodeToString(buffer.Bytes())}
	require.Less(t, item.size(), maxReencodeBytes, "fixture must use the actual supported input path")
	source = nil
	buffer.Reset()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	var peak atomic.Uint64
	peak.Store(before.HeapAlloc)
	stop, sampled := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(sampled)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				var stats runtime.MemStats
				runtime.ReadMemStats(&stats)
				for old := peak.Load(); stats.HeapAlloc > old && !peak.CompareAndSwap(old, stats.HeapAlloc); old = peak.Load() {
				}
			}
		}
	}()
	defer func() { close(stop); <-sampled }()
	budget := processImagePixelBudget()
	require.NoError(t, budget.Acquire(t.Context(), maxReencodePixels))
	pool := imageReencodePool{slots: semaphore.NewWeighted(4), encode: reencodeMedia}
	ctx, cancel := context.WithCancel(t.Context())
	cancelled := make(chan []mediaReencodeResult, 1)
	go func() {
		cancelled <- pool.reencode(ctx, []inlineMedia{item}, []requestpatch.Effect{{Format: "png", MaxSide: 512}})
	}()
	cancel()
	require.ErrorIs(t, (<-cancelled)[0].err, context.Canceled)
	budget.Release(maxReencodePixels)
	results := make(chan mediaReencodeResult, 4)
	for range 4 {
		go func() {
			results <- pool.reencode(t.Context(), []inlineMedia{item}, []requestpatch.Effect{{Format: "png", MaxSide: 512}})[0]
		}()
	}
	for range 4 {
		result := <-results
		require.NoError(t, result.err)
		require.NotEmpty(t, result.ops, "real large PNG should be resized and reencoded")
	}
	require.True(t, budget.TryAcquire(maxReencodePixels), "all pixel permits must be restored")
	budget.Release(maxReencodePixels)
	t.Logf("source_pixels=%d requests=4 canceled=1 encoded_bytes=%d heap_before=%d sampled_peak_heap=%d", width*height, item.size(), before.HeapAlloc, peak.Load())
}
