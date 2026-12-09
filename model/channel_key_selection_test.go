package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/require"
)

func TestMultiKeySelectionSparse(t *testing.T) {
	for _, mode := range []constant.MultiKeyMode{constant.MultiKeyModeRandom, "first"} {
		ch := Channel{Key: "  \na\n\nb\nc", ChannelInfo: ChannelInfo{IsMultiKey: true, MultiKeyMode: mode, MultiKeyStatusList: map[int]int{1: 2, 3: 3, 4: 1}}}
		for range 100 {
			key, index, err := ch.GetNextEnabledKey()
			require.Nil(t, err)
			require.Equal(t, "c", key)
			require.Equal(t, 4, index)
		}
		ch.ChannelInfo.MultiKeyStatusList[4] = common.ChannelStatusManuallyDisabled
		_, _, err := ch.GetNextEnabledKey()
		require.NotNil(t, err)
	}
}

func BenchmarkCachedChannelKeySelection(b *testing.B) {
	for _, count := range []int{1, 32, 4096} {
		keys := strings.Split(strings.TrimSuffix(strings.Repeat("synthetic\n", count), "\n"), "\n")
		for _, mode := range []constant.MultiKeyMode{"first", constant.MultiKeyModeRandom} {
			for _, sparse := range []bool{false, true} {
				status := map[int]int{}
				if sparse {
					for i := range count - 1 {
						status[i] = common.ChannelStatusManuallyDisabled
					}
				}
				ch := Channel{Key: strings.Join(keys, "\n"), Keys: keys, ChannelInfo: ChannelInfo{IsMultiKey: true, MultiKeyMode: mode, MultiKeyStatusList: status}}
				b.Run(fmt.Sprintf("%s/%d/sparse=%t", mode, count, sparse), func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						_, i, err := ch.GetNextEnabledKey()
						if err != nil || (sparse && i != count-1) {
							b.Fatal("unexpected key index", i)
						}
					}
				})
			}
		}
	}
}
