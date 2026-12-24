package common

import (
	"io"
	"strings"
	"testing"
	"unsafe"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type wrappedChatBody struct {
	BodyStorage
	readers int
}

func (w *wrappedChatBody) NewReader() (io.ReadCloser, error) {
	w.readers++
	return w.BodyStorage.NewReader()
}

func TestChatReplayIsolation(t *testing.T) {
	for _, disk := range []bool{false, true} {
		t.Run(map[bool]string{false: "memory", true: "disk"}[disk], func(t *testing.T) {
			value := strings.Repeat("a", 128<<10)
			payload := `{"metadata":{"n":1},"messages":[{"content":"small"},{"content":[{"image_url":{"url":"` + value + `\"end","other":true}}]}]}`
			c, _ := bodyTestContext(t, disk, payload)
			var first, second dto.GeneralOpenAIRequest
			require.NoError(t, UnmarshalBodyReusable(c, &first))
			image := first.Messages[1].Content.([]any)[0].(map[string]any)["image_url"].(map[string]any)
			literal := image["url"].(string)
			delete(image, "url")
			image["other"] = false
			first.Messages[0].Content = nil
			first.Metadata[0] = '!'
			require.NoError(t, UnmarshalBodyReusable(c, &second))
			next := second.Messages[1].Content.([]any)[0].(map[string]any)["image_url"].(map[string]any)
			assert.Equal(t, value+`"end`, next["url"])
			assert.Equal(t, true, next["other"])
			assert.Equal(t, "small", second.Messages[0].Content)
			assert.JSONEq(t, `{"n":1}`, string(second.Metadata))
			assert.Same(t, unsafe.StringData(literal), unsafe.StringData(next["url"].(string)))
			existing := dto.GeneralOpenAIRequest{Model: "keep"}
			require.NoError(t, UnmarshalBodyReusable(c, &existing))
			assert.Equal(t, "keep", existing.Model)
			assert.NotSame(t, unsafe.StringData(literal), unsafe.StringData(existing.Messages[1].Content.([]any)[0].(map[string]any)["image_url"].(map[string]any)["url"].(string)))
			var fresh dto.GeneralOpenAIRequest
			require.NoError(t, UnmarshalBodyReusable(c, &fresh))
			url := fresh.Messages[1].Content.([]any)[0].(map[string]any)["image_url"].(map[string]any)["url"].(string)
			assert.Equal(t, literal, url)
			assert.NotSame(t, unsafe.StringData(literal), unsafe.StringData(url))
			CleanupBodyStorage(c)
			_, ok := c.Get(chatReplayKey{})
			assert.False(t, ok)
			assert.Equal(t, value+`"end`, next["url"])
		})
	}
}

func TestChatReplayInvalidatedByPrefilledNoCopy(t *testing.T) {
	value := strings.Repeat("a", 128<<10)
	c, _ := bodyTestContext(t, false, `{"messages":[{"content":"`+value+`"}]}`)
	var first, fresh dto.GeneralOpenAIRequest
	require.NoError(t, UnmarshalBodyReusable(c, &first))
	_, cached := c.Get(chatReplayKey{})
	require.True(t, cached)

	prefilled := dto.GeneralOpenAIRequest{Model: "keep"}
	require.NoError(t, UnmarshalBodyReusableNoCopy(c, &prefilled))
	assert.Equal(t, "keep", prefilled.Model)
	_, cached = c.Get(chatReplayKey{})
	assert.False(t, cached)

	require.NoError(t, UnmarshalBodyReusable(c, &fresh))
	require.Equal(t, value, fresh.Messages[0].Content)
	assert.NotSame(t, unsafe.StringData(first.Messages[0].Content.(string)), unsafe.StringData(fresh.Messages[0].Content.(string)))
}

func TestChatReplayInvalidatedByOtherDestination(t *testing.T) {
	value := strings.Repeat("a", 128<<10)
	for _, disk := range []bool{false, true} {
		t.Run(map[bool]string{false: "memory", true: "disk"}[disk], func(t *testing.T) {
			c, _ := bodyTestContext(t, disk, `{"messages":[{"content":"`+value+`"}]}`)
			var first, fresh dto.GeneralOpenAIRequest
			require.NoError(t, UnmarshalBodyReusable(c, &first))
			_, cached := c.Get(chatReplayKey{})
			require.True(t, cached)

			prefilled := map[string]any{"k": 1}
			require.NoError(t, UnmarshalBodyReusable(c, &prefilled))
			assert.Equal(t, 1, prefilled["k"])
			_, cached = c.Get(chatReplayKey{})
			assert.False(t, cached)

			require.NoError(t, UnmarshalBodyReusable(c, &fresh))
			require.Equal(t, value, fresh.Messages[0].Content)
			assert.NotSame(t, unsafe.StringData(first.Messages[0].Content.(string)), unsafe.StringData(fresh.Messages[0].Content.(string)))
		})
	}
}

func TestChatReplayReplacementAndWrapper(t *testing.T) {
	first := strings.Repeat("a", 128<<10)
	second := strings.Repeat("b", 128<<10)
	c, _ := bodyTestContext(t, false, `{"messages":[{"content":"`+first+`"}]}`)
	var original, copyReq, replaced dto.GeneralOpenAIRequest
	require.NoError(t, UnmarshalBodyReusable(c, &original))
	other := c.Copy()
	require.NoError(t, UnmarshalBodyReusable(other, &copyReq))
	assert.NotSame(t, unsafe.StringData(original.Messages[0].Content.(string)), unsafe.StringData(copyReq.Messages[0].Content.(string)))
	_, s := bodyTestContext(t, true, `{"messages":[{"content":"`+second+`"}]}`)
	wrapper := &wrappedChatBody{BodyStorage: s}
	c.Set(KeyBodyStorage, wrapper)
	for range 2 {
		var req dto.GeneralOpenAIRequest
		require.NoError(t, UnmarshalBodyReusable(c, &req))
		assert.Equal(t, second, req.Messages[0].Content)
	}
	assert.Equal(t, 2, wrapper.readers)
	_, ok := c.Get(chatReplayKey{})
	assert.False(t, ok)
	c.Set(KeyBodyStorage, s)
	require.NoError(t, UnmarshalBodyReusable(c, &replaced))
	assert.Equal(t, second, replaced.Messages[0].Content)
}

func TestChatReplayBounds(t *testing.T) {
	large := strings.Repeat("a", 128<<10)
	for _, body := range []string{
		`{"messages":[{"content":"small"}]}`,
		`{"messages":[{"content":"` + large + `"}]}` + strings.Repeat(" ", 4096),
		`{"messages":[{"content":["` + large + `","` + large + `"]}]}`,
		`{"model":"` + large + `","messages":[{"content":"small"}]}`,
		`{"messages":[{"content":"` + strings.Repeat("x", 16<<20) + `"}]}`,
	} {
		c, _ := bodyTestContext(t, false, body)
		require.NoError(t, UnmarshalBodyReusable(c, new(dto.GeneralOpenAIRequest)))
		_, ok := c.Get(chatReplayKey{})
		assert.False(t, ok)
	}
}

// Reuse immutable storage, but start every decode with fresh context keys.
func BenchmarkUnmarshalBodyReusableImageRequestFreshContext(b *testing.B) {
	payload := `{"model":"image-model","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + strings.Repeat("A", 1<<20) + `"}}]}]}`
	for _, mode := range []string{"memory_copy", "memory_no_copy", "file_read_all", "file_stream"} {
		b.Run(mode, func(b *testing.B) {
			template, s := bodyTestContext(b, strings.HasPrefix(mode, "file"), payload)
			b.ReportAllocs()
			b.SetBytes(int64(len(payload)))
			for b.Loop() {
				c := &gin.Context{Request: template.Request}
				c.Set(KeyBodyStorage, s)
				var req dto.GeneralOpenAIRequest
				var err error
				switch mode {
				case "memory_no_copy":
					err = UnmarshalBodyReusableNoCopy(c, &req)
				case "file_read_all":
					var data []byte
					data, err = s.Bytes()
					if err == nil {
						err = Unmarshal(data, &req)
					}
				default:
					err = UnmarshalBodyReusable(c, &req)
				}
				require.NoError(b, err)
			}
		})
	}
}
