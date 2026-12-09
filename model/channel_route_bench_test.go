package model

import (
	"fmt"
	"math"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func routeBenchmarkCache(t testing.TB) {
	t.Helper()
	channelRouteTables.Clear()
	t.Cleanup(channelRouteTables.Clear)
	oldRoutes, oldChannels, oldConfigs := group2model2channels, channelsIDM, channel2advancedCustomConfig
	oldMemory, oldRefresh, oldRevision := common.MemoryCacheEnabled, channelCacheLastRefresh.Load(), channelCacheRevision
	common.MemoryCacheEnabled = true
	channelCacheLastRefresh.Store(0)
	group2model2channels = map[string]map[string][]int{"default": {"router-test": {1}}}
	channelsIDM = map[int]*Channel{}
	channel2advancedCustomConfig = nil
	t.Cleanup(func() {
		common.MemoryCacheEnabled, group2model2channels, channelsIDM, channel2advancedCustomConfig = oldMemory, oldRoutes, oldChannels, oldConfigs
		channelCacheLastRefresh.Store(oldRefresh)
		channelCacheRevision = oldRevision
		InvalidatePricingCache()
	})
}

func TestCachedRouteFollowsPublishedConfig(t *testing.T) {
	routeBenchmarkCache(t)
	ch := &Channel{Id: 1, Type: constant.ChannelTypeAdvancedCustom}
	publish := func(path string) {
		ch.SetOtherSettings(kitdto.ChannelOtherSettings{AdvancedCustom: &kitdto.AdvancedCustomConfig{Routes: []kitdto.AdvancedCustomRoute{{IncomingPath: path}}}})
		CacheUpdateChannel(ch)
	}
	filters := []dto.ChannelFilter{{Kind: dto.FilterRequestPath, RequestPath: "/v1/responses"}}
	publish("/v1/responses")
	got, err := GetRandomSatisfiedChannel("default", "router-test", 0, filters)
	require.NoError(t, err)
	require.Same(t, ch, got)
	detached := *ch
	publish("/v1/embeddings")
	got, err = GetRandomSatisfiedChannel("default", "router-test", 0, filters)
	require.NoError(t, err)
	assert.Nil(t, got)
	ok, _ := ChannelSatisfiesFilters(&detached, "router-test", filters)
	assert.True(t, ok)
	assert.Equal(t, []int{1}, group2model2channels["default"]["router-test"])
}

func TestCachedRouteNegativeRetryUsesFirstTier(t *testing.T) {
	routeBenchmarkCache(t)
	high, low := int64(4), int64(-2)
	channelsIDM[1] = &Channel{Id: 1, Priority: &low}
	channelsIDM[2] = &Channel{Id: 2, Priority: &high}
	group2model2channels["default"]["router-test"] = []int{1, 2}
	for retry, id := range map[int]int{-1: 2, 0: 2, 1: 1, 99: 1} {
		selected, err := GetRandomSatisfiedChannel("default", "router-test", retry, nil)
		require.NoError(t, err)
		require.Same(t, channelsIDM[id], selected)
	}
}

// Older channel model lists may repeat a name, publishing the ID more than once.
func TestDisablingCachedChannelRemovesEveryOccurrence(t *testing.T) {
	routeBenchmarkCache(t)
	channelsIDM[1] = &Channel{Id: 1, Status: common.ChannelStatusEnabled}
	channelsIDM[2] = &Channel{Id: 2, Status: common.ChannelStatusEnabled}
	group2model2channels["default"]["router-test"] = []int{1, 2, 1}
	group2model2channels["other"] = map[string][]int{"other-model": {1, 1}}
	CacheUpdateChannelStatus(1, common.ChannelStatusAutoDisabled)
	selected, err := GetRandomSatisfiedChannel("other", "other-model", 0, nil)
	require.NoError(t, err)
	assert.Nil(t, selected)
	assert.Equal(t, []int{2}, group2model2channels["default"]["router-test"])
}

func BenchmarkCachedRouteSelection(b *testing.B) {
	routeBenchmarkCache(b)
	filters := []dto.ChannelFilter{{Kind: dto.FilterRequestPath, RequestPath: "/v1/responses"}}
	for _, count := range []int{0, 1, 16, 64} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			ch := &Channel{Id: 1, Type: constant.ChannelTypeOpenAI}
			if count > 0 {
				ch.Type = constant.ChannelTypeAdvancedCustom
				routes := make([]kitdto.AdvancedCustomRoute, count)
				for i := range routes {
					routes[i] = kitdto.AdvancedCustomRoute{IncomingPath: "/v1/responses", UpstreamPath: "/v1/responses", Models: []string{fmt.Sprintf("model-%d", i)}}
				}
				routes[count-1].Models = []string{"router-test"}
				config := &kitdto.AdvancedCustomConfig{Routes: routes}
				require.NoError(b, config.Validate())
				ch.SetOtherSettings(kitdto.ChannelOtherSettings{AdvancedCustom: config})
			}
			CacheUpdateChannel(ch)
			b.ReportAllocs()
			for b.Loop() {
				selected, err := GetRandomSatisfiedChannel("default", "router-test", 0, filters)
				if selected != ch || err != nil {
					b.Fatalf("selection: %v, %v", selected, err)
				}
			}
		})
	}
}

func TestCachedWeightsBeyondSignedRange(t *testing.T) {
	routeBenchmarkCache(t)
	largest := ^uint(0) >> 1
	channelsIDM[1] = &Channel{Id: 1, Weight: &largest}
	channelsIDM[2] = &Channel{Id: 2, Weight: &largest}
	group2model2channels["default"]["router-test"] = []int{1, 2}
	got, err := GetRandomSatisfiedChannel("default", "router-test", 0, nil)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Contains(t, []int{1, 2}, got.Id)
}

func BenchmarkCachedWeightedRoute(b *testing.B) { benchmarkWeightedRoute(b, false, false) }
func BenchmarkPinnedWeightedRoute(b *testing.B) { benchmarkWeightedRoute(b, true, false) }

func BenchmarkRebuildWeightedRoute(b *testing.B) { benchmarkWeightedRoute(b, false, true) }

func benchmarkWeightedRoute(b *testing.B, pinned, invalidate bool) {
	routeBenchmarkCache(b)
	for _, n := range []int{2, 8, 64, 512} {
		ids := make([]int, n)
		for i := range ids {
			id := i + 1
			priority, weight := int64(i%4), uint(i%7)
			channelsIDM[id] = &Channel{Id: id, Priority: &priority, Weight: &weight, Type: constant.ChannelTypeOpenAI}
			if pinned && i%2 == 1 {
				channelsIDM[id].Type = constant.ChannelTypeCohere
			}
			ids[i] = id
		}
		group2model2channels["default"]["router-test"] = ids
		filters := []dto.ChannelFilter{{Kind: dto.FilterRequestPath, RequestPath: "/v1/chat/completions"}, {Kind: dto.FilterTaskPluginIdentity, RequestPath: "/v1/chat/completions"}}
		if pinned {
			filters[1].TaskPluginKey = "test"
			filters[1].TaskPluginChannelTypes = []int{constant.ChannelTypeOpenAI}
		}
		for _, retry := range []int{0, 2} {
			b.Run(fmt.Sprintf("channels_%d/retry_%d", n, retry), func(b *testing.B) {
				b.ReportAllocs()
				expected := int64(max(0, min(n, 4)-1-retry))
				if pinned {
					expected = 0
					if n > 2 && retry == 0 {
						expected = 2
					}
				}
				for b.Loop() {
					if invalidate {
						channelRouteTables.Clear()
					}
					selected, err := GetRandomSatisfiedChannel("default", "router-test", retry, filters)
					if err != nil || selected == nil || selected.GetPriority() != expected {
						b.Fatal("unexpected priority", err)
					}
				}
			})
		}
	}
}

func TestRouteTicketIntervals(t *testing.T) {
	tier := compileChannelRoutes([]channelRoute{
		{id: 1, weight: routeWeight{lo: 0}}, {id: 2, weight: routeWeight{lo: 2}}, {id: 3, weight: routeWeight{lo: 3}},
	}, 0)
	for ticket, want := range []int{2, 2, 3, 3, 3} {
		assert.Equal(t, want, routeForTicket(tier.routes, routeWeight{lo: uint64(ticket)}))
	}
	// Database mode adds ten tickets per route, including zero-weight routes.
	wide := compileChannelRoutes([]channelRoute{{id: 1}, {id: 2, weight: routeWeight{lo: math.MaxUint64}}, {id: 3}}, 10)
	for _, v := range []struct {
		ticket routeWeight
		want   int
	}{
		{routeWeight{lo: 0}, 1}, {routeWeight{lo: 9}, 1}, {routeWeight{lo: 10}, 2},
		{routeWeight{lo: math.MaxUint64}, 2}, {routeWeight{hi: 1, lo: 18}, 2},
		{routeWeight{hi: 1, lo: 19}, 3}, {routeWeight{hi: 1, lo: 28}, 3},
	} {
		assert.Equal(t, v.want, routeForTicket(wide.routes, v.ticket), "%+v", v.ticket)
	}
	for range 32 {
		ticket := wide.routes[2].weight.draw()
		assert.True(t, ticket.less(wide.routes[2].weight))
	}
}

func TestCachedRouteTablesFollowFiltersAndUpdates(t *testing.T) {
	routeBenchmarkCache(t)
	low, mid, high := int64(-4), int64(2), int64(9)
	for i, p := range []*int64{&mid, &low, &high} {
		channelsIDM[i+1] = &Channel{Id: i + 1, Type: constant.ChannelTypeOpenAI, Priority: p}
	}
	channelsIDM[3].Type = constant.ChannelTypeKling
	group2model2channels["default"]["router-test"] = []int{1, 3, 2}
	pick := func(retry int, filters []dto.ChannelFilter, want int) {
		t.Helper()
		got, err := GetRandomSatisfiedChannel("default", "router-test", retry, filters)
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, want, got.Id)
	}
	partial := identityFilters("only-openai", []int{constant.ChannelTypeOpenAI})
	pick(0, partial, 1)
	pick(0, nil, 3)
	pick(0, partial, 1)
	pick(1, partial, 2)
	pick(1, nil, 1)
	updated := *channelsIDM[1]
	updated.Priority = &high
	CacheUpdateChannel(&updated)
	pick(1, nil, 2)
	CacheUpdateChannelStatus(3, common.ChannelStatusAutoDisabled)
	pick(0, nil, 1)
	CacheUpdateChannelStatus(1, common.ChannelStatusAutoDisabled)
	pick(0, nil, 2)
}

func TestEqualSizeFilteredRouteSetsStaySeparate(t *testing.T) {
	routeBenchmarkCache(t)
	ids := []int{1, 2, 3, 4}
	group2model2channels["default"]["router-test"] = ids
	for i, id := range ids {
		typ := constant.ChannelTypeOpenAI
		if i >= 2 {
			typ = constant.ChannelTypeKling
		}
		priority := int64(i)
		channelsIDM[id] = &Channel{Id: id, Type: typ, Priority: &priority}
	}
	for _, typ := range []int{constant.ChannelTypeOpenAI, constant.ChannelTypeKling, constant.ChannelTypeKling, constant.ChannelTypeOpenAI} {
		got, err := GetRandomSatisfiedChannel("default", "router-test", 0, identityFilters("pinned", []int{typ}))
		require.NoError(t, err)
		require.NotNil(t, got)
		want := 2
		if typ == constant.ChannelTypeKling {
			want = 4
		}
		assert.Equal(t, want, got.Id)
	}
}
func TestWarmRouteTableRechecksWebSocketAndWeightChanges(t *testing.T) {
	routeBenchmarkCache(t)
	one := uint(1)
	channelsIDM[1] = &Channel{Id: 1, Type: constant.ChannelTypeOpenAI}
	channelsIDM[2] = &Channel{Id: 2, Type: constant.ChannelTypeOpenAI, Weight: &one}
	group2model2channels["default"]["router-test"] = []int{1, 2}
	ordinary := []dto.ChannelFilter{{Kind: dto.FilterRequestPath, RequestPath: "/v1/chat/completions"}, {Kind: dto.FilterTaskPluginIdentity}}
	for range 2 {
		got, err := GetRandomSatisfiedChannel("default", "router-test", 0, ordinary)
		require.NoError(t, err)
		require.Same(t, channelsIDM[2], got)
	}
	ws := []dto.ChannelFilter{{Kind: dto.FilterResponsesWebSocket}}
	got, err := GetRandomSatisfiedChannel("default", "router-test", 0, ws)
	require.NoError(t, err)
	require.Nil(t, got)
	first, second := *channelsIDM[1], *channelsIDM[2]
	first.Weight = &one
	second.Weight = nil
	CacheUpdateChannel(&first)
	CacheUpdateChannel(&second)
	got, err = GetRandomSatisfiedChannel("default", "router-test", 0, ordinary)
	require.NoError(t, err)
	require.Same(t, &first, got)
}

func TestCachedRouteConcurrentReaders(t *testing.T) {
	routeBenchmarkCache(t)
	one := uint(1)
	channelsIDM[1] = &Channel{Id: 1}
	channelsIDM[2] = &Channel{Id: 2, Weight: &one}
	group2model2channels["default"]["router-test"] = []int{1, 2}
	start := make(chan struct{})
	var readers sync.WaitGroup
	for range 8 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			<-start
			for range 16 {
				got, err := GetRandomSatisfiedChannel("default", "router-test", 0, nil)
				if err != nil || got != channelsIDM[2] {
					t.Errorf("unexpected cached choice: %v", err)
					return
				}
			}
		}()
	}
	close(start)
	readers.Wait()
}
