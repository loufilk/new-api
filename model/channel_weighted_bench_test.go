package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
)

func BenchmarkCachedWeightedRoute(b *testing.B) { benchmarkWeightedRoute(b, false, nil) }
func BenchmarkPinnedWeightedRoute(b *testing.B) { benchmarkWeightedRoute(b, true, nil) }

func benchmarkWeightedRoute(b *testing.B, pinned bool, invalidate func()) {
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
					if invalidate != nil {
						invalidate()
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
