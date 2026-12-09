package model

import (
	"fmt"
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
