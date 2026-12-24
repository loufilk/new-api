package common_test

import (
	"encoding/json"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeepCopyMessageAndToolState(t *testing.T) {
	var tool dto.ToolCallRequest
	const wire = `{"type":"search","vendor":{"limit":2}}`
	require.NoError(t, common.Unmarshal([]byte(wire), &tool))
	msg := dto.Message{Role: "user"}
	msg.SetMediaContent([]dto.MediaContent{{Type: "text", Text: "before", CacheControl: []byte(`{}`)}})
	src := &dto.GeneralOpenAIRequest{Messages: []dto.Message{msg}, Tools: []dto.ToolCallRequest{tool, {Native: []byte(`{"type":"native"}`)}}}
	dst, err := common.DeepCopy(src)
	require.NoError(t, err)
	require.Equal(t, src, dst)
	dst.Messages[0].ParseContent()[0].Text = "after"
	assert.Equal(t, "after", dst.Messages[0].Content.([]dto.MediaContent)[0].Text)
	dst.Messages[0].ParseContent()[0].CacheControl[0] = '!'
	assert.Equal(t, "before", msg.ParseContent()[0].Text)
	assert.Equal(t, json.RawMessage(`{}`), msg.ParseContent()[0].CacheControl)
	// Observe the private wire bytes through the actual vendor passthrough.
	raw := reflect.ValueOf(&dst.Tools[0]).Elem().FieldByName("raw").Bytes()
	require.Equal(t, wire, string(raw))
	raw[len(raw)-3] = '3'
	dst.Tools[1].Native[0] = '!'
	original, err := common.Marshal(src.Tools)
	require.NoError(t, err)
	assert.JSONEq(t, "["+wire+`,{"type":"native"}]`, string(original))
	changed, err := common.Marshal(dst.Tools[0])
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"search","vendor":{"limit":3}}`, string(changed))
}

func TestDeepCopyRequestParity(t *testing.T) {
	for _, src := range []any{
		dto.ClaudeRequest{Tools: json.RawMessage(`[]`), Temperature: new(float64)},
		dto.GeminiChatRequest{Requests: []dto.GeminiChatRequest{{Tools: []byte(`[{}]`)}}},
		dto.ImageRequest{Extra: map[string]json.RawMessage{"vendor": []byte(`false`)}},
		dto.AudioRequest{Metadata: []byte(`{}`), Speed: new(float64)},
		dto.EmbeddingRequest{Input: [][]int{{1, 2}}, Dimensions: new(int)},
		dto.RerankRequest{Documents: []any{map[string]any{"text": "a"}}, ReturnDocuments: new(bool)},
	} {
		t.Run(reflect.TypeOf(src).Name(), func(t *testing.T) {
			dst, err := common.DeepCopy(&src)
			require.NoError(t, err)
			require.Equal(t, src, *dst)
			before, err := common.Marshal(src)
			require.NoError(t, err)
			got, err := common.Marshal(*dst)
			require.NoError(t, err)
			assert.JSONEq(t, string(before), string(got))
			switch v := (*dst).(type) {
			case dto.ClaudeRequest:
				v.Tools.(json.RawMessage)[0] = '!'
			case dto.GeminiChatRequest:
				v.Requests[0].Tools[0] = '!'
			case dto.ImageRequest:
				v.Extra["vendor"][0] = '!'
			case dto.AudioRequest:
				*v.Speed = 2
			case dto.EmbeddingRequest:
				v.Input.([][]int)[0][0] = 3
			case dto.RerankRequest:
				v.Documents[0].(map[string]any)["text"] = "b"
			}
			after, err := common.Marshal(src)
			require.NoError(t, err)
			assert.JSONEq(t, string(before), string(after))
		})
	}
}

func TestDeepCopyGraph(t *testing.T) {
	type node struct {
		Next   *node
		Other  any
		Labels map[*node]string
	}
	root := &node{}
	child := &node{Next: root}
	root.Next, root.Other = child, child
	root.Labels = map[*node]string{child: "child", root: "root"}
	dst, err := common.DeepCopy(root)
	require.NoError(t, err)
	require.NotSame(t, child, dst.Next)
	assert.Same(t, dst, dst.Next.Next)
	assert.Same(t, dst.Next, dst.Other)
	assert.Equal(t, "child", dst.Labels[dst.Next])
	assert.Equal(t, "root", dst.Labels[dst])

	m := map[string]any{}
	list := []any{m, nil}
	list[1] = list
	m["list"] = list
	cloned, err := common.DeepCopy(&m)
	require.NoError(t, err)
	items := (*cloned)["list"].([]any)
	items[0].(map[string]any)["new"] = true
	assert.Equal(t, true, (*cloned)["new"])
	assert.NotContains(t, m, "new")
	items[1].([]any)[0] = "modified"
	assert.Equal(t, "modified", items[0])
	assert.IsType(t, m, list[0])
}

func TestDeepCopyBytes(t *testing.T) {
	src := [][]byte{nil, {}, make([]byte, 3, 32)}
	copy(src[2], "abc")
	dst, err := common.DeepCopy(&src)
	require.NoError(t, err)
	require.Equal(t, src, *dst)
	assert.Equal(t, 3, cap((*dst)[2]))
	(*dst)[2] = append((*dst)[2], 'd')
	assert.Zero(t, src[2][:4][3])
}

func TestDeepCopySynchronization(t *testing.T) {
	src := &struct {
		Lock    sync.Mutex
		RW      sync.RWMutex
		Counter atomic.Int64
		Data    *int
	}{Data: new(42)}
	src.Lock.Lock()
	defer src.Lock.Unlock()
	src.RW.Lock()
	defer src.RW.Unlock()
	src.Counter.Store(7)
	dst, err := common.DeepCopy(src)
	require.NoError(t, err)
	require.True(t, dst.Lock.TryLock())
	dst.Lock.Unlock()
	require.True(t, dst.RW.TryLock())
	dst.RW.Unlock()
	assert.Zero(t, dst.Counter.Load())
	assert.Equal(t, 42, *dst.Data)
	assert.NotSame(t, src.Data, dst.Data)
}

func TestDeepCopyConcurrent(t *testing.T) {
	type batch struct {
		Children []batch
		Request  dto.GeminiChatRequest
	}
	src := &batch{Children: []batch{{Request: dto.GeminiChatRequest{Requests: []dto.GeminiChatRequest{{Tools: []byte("[]")}}}}}}
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			<-start
			dst, err := common.DeepCopy(src)
			if assert.NoError(t, err) && assert.Equal(t, src, dst) {
				dst.Children[0].Request.Requests[0].Tools[0] = '!'
			}
		})
	}
	close(start)
	workers.Wait()
	assert.Equal(t, json.RawMessage("[]"), src.Children[0].Request.Requests[0].Tools)
}

func TestDeepCopySliceElementIdentity(t *testing.T) {
	type node struct{ Next *node }
	src := &struct {
		Labels map[*node]string
		Nodes  []node
	}{Nodes: make([]node, 2)}
	src.Nodes[0].Next = &src.Nodes[1]
	src.Labels = map[*node]string{&src.Nodes[0]: "first"}
	dst, err := common.DeepCopy(src)
	require.NoError(t, err)
	require.Len(t, dst.Nodes, 2)
	assert.Same(t, &dst.Nodes[1], dst.Nodes[0].Next)
	assert.Equal(t, "first", dst.Labels[&dst.Nodes[0]])
	_, found := dst.Labels[&src.Nodes[0]]
	assert.False(t, found)
}

func TestDeepCopyGeneralStreamIdentity(t *testing.T) {
	src := &dto.GeneralOpenAIRequest{Messages: make([]dto.Message, 1), StreamOptions: &dto.StreamOptions{}}
	src.Stream = &src.StreamOptions.IncludeUsage
	src.Messages[0].Prefix = src.Stream
	dst, err := common.DeepCopy(src)
	require.NoError(t, err)
	require.NotNil(t, dst.StreamOptions)
	require.Len(t, dst.Messages, 1)
	require.Same(t, dst.Stream, dst.Messages[0].Prefix)
	require.Same(t, &dst.StreamOptions.IncludeUsage, dst.Stream)
	*dst.Stream = true
	assert.False(t, *src.Stream)
}

func TestDeepCopyLargeMessageSliceAllocations(t *testing.T) {
	src := &dto.GeneralOpenAIRequest{Messages: make([]dto.Message, 100_000)}
	var dst *dto.GeneralOpenAIRequest
	var err error
	allocs := testing.AllocsPerRun(3, func() {
		dst, err = common.DeepCopy(src)
	})
	require.NoError(t, err)
	require.Len(t, dst.Messages, len(src.Messages))
	assert.NotSame(t, &src.Messages[0], &dst.Messages[0])
	t.Logf("%.0f allocations for %d messages", allocs, len(src.Messages))
	assert.LessOrEqual(t, allocs, 8.0)
}

func TestDeepCopyOwnersInMapAndInterface(t *testing.T) {
	type item struct {
		Values [2]int
	}
	src := &struct {
		First, Last *int
		Pair        *[2]int
		Owners      map[int]any
	}{Owners: make(map[int]any)}
	for i := range 12 {
		src.Owners[i] = &[2]item{{}, {Values: [2]int{i, i + 1}}}
	}
	src.Pair = &src.Owners[0].(*[2]item)[0].Values
	src.First = &src.Owners[0].(*[2]item)[0].Values[0]
	src.Last = &src.Owners[11].(*[2]item)[1].Values[1]
	dst, err := common.DeepCopy(src)
	require.NoError(t, err)
	require.Same(t, &dst.Owners[0].(*[2]item)[0].Values, dst.Pair)
	require.Same(t, &dst.Owners[0].(*[2]item)[0].Values[0], dst.First)
	require.Same(t, &dst.Owners[11].(*[2]item)[1].Values[1], dst.Last)
	*dst.Last = 42
	assert.Equal(t, 12, *src.Last)
}

func TestDeepCopyInteriorFieldIdentity(t *testing.T) {
	type node struct {
		Link  *int
		Value int
	}
	src := &struct {
		RootLink, NestedLink, SliceLink *int
		Value                           int
		Nested                          node
		Nodes                           []node
	}{Value: 1, Nested: node{Value: 2}, Nodes: []node{{}, {Value: 3}}}
	src.RootLink = &src.Value
	src.NestedLink = &src.Nested.Value
	src.SliceLink = &src.Nodes[1].Value
	src.Nodes[0].Link = src.SliceLink

	dst, err := common.DeepCopy(src)
	require.NoError(t, err)
	require.Len(t, dst.Nodes, 2)
	assert.Same(t, &dst.Value, dst.RootLink)
	assert.Same(t, &dst.Nested.Value, dst.NestedLink)
	assert.Same(t, &dst.Nodes[1].Value, dst.SliceLink)
	require.Same(t, &dst.Nodes[1].Value, dst.Nodes[0].Link)
	*dst.Nodes[0].Link = 4
	assert.Equal(t, 3, src.Nodes[1].Value)
}

func TestDeepCopyResponsesStreamIdentity(t *testing.T) {
	src := &dto.OpenAIResponsesRequest{StreamOptions: &dto.StreamOptions{}}
	src.Stream = &src.StreamOptions.IncludeUsage
	dst, err := common.DeepCopy(src)
	require.NoError(t, err)
	require.NotNil(t, dst.StreamOptions)
	require.Same(t, &dst.StreamOptions.IncludeUsage, dst.Stream)
	*dst.Stream = true
	assert.False(t, *src.Stream)
}

func TestDeepCopyPrivateValues(t *testing.T) {
	when := time.Date(2026, 12, 24, 1, 2, 3, 4, time.FixedZone("test", 3600))
	src := &struct {
		When     time.Time
		Labels   map[time.Time]string
		revision int
	}{when, map[time.Time]string{when: "event"}, 7}
	dst, err := common.DeepCopy(src)
	require.NoError(t, err)
	assert.Equal(t, when, dst.When)
	assert.Equal(t, "event", dst.Labels[when])
	assert.Equal(t, 7, dst.revision)
}
