package common

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGCHeapFloorPercent(t *testing.T) {
	const mib = uint64(1 << 20)
	const smallLive = uint64(34) * (1 << 30) / 100
	tests := []struct {
		name           string
		configured     int
		floor          uint64
		live           uint64
		stackAndGlobal uint64
		want           int
	}{
		{name: "floor off", configured: 70, want: 70},
		{name: "configured off", configured: -1, floor: 2 << 30, live: 340 * mib, want: -1},
		{name: "live zero", configured: 70, floor: 2 << 30, stackAndGlobal: 128 * mib, want: 70},
		{name: "small live", configured: 70, floor: 2 << 30, live: smallLive, want: 489},
		{name: "stack and globals counted", configured: 70, floor: 2 << 30, live: smallLive, stackAndGlobal: 100 * mib, want: 380},
		{name: "configured goal reaches floor", configured: 70, floor: 289, live: 170, want: 70},
		{name: "live above floor point", configured: 70, floor: 289, live: 171, want: 70},
		{name: "configured larger than needed", configured: 500, floor: 2 << 30, live: 1700 * mib, want: 500},
		{name: "overflow bound", configured: 0, floor: math.MaxUint64, live: 1, want: math.MaxInt32},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := gcHeapFloorPercent(tt.configured, tt.floor, tt.live, tt.stackAndGlobal)
			assert.Equal(t, tt.want, got)
		})
	}

	got := gcHeapFloorPercent(70, 2<<30, smallLive, 0)
	goal := smallLive + smallLive*uint64(got)/100
	previousGoal := smallLive + smallLive*uint64(got-1)/100
	require.GreaterOrEqual(t, goal, uint64(2<<30))
	assert.Less(t, previousGoal, uint64(2<<30))
}

func TestResolveGCHeapFloorBytes(t *testing.T) {
	const mib = uint64(1 << 20)
	limit := uint64(8 << 30)
	tests := []struct {
		name         string
		configuredMB int
		memoryLimit  uint64
		want         uint64
	}{
		{name: "automatic with limit", memoryLimit: limit, want: 2 << 30},
		{name: "automatic without limit", want: 0},
		{name: "negative", configuredMB: -1, memoryLimit: limit, want: 0},
		{name: "explicit below clamp", configuredMB: 1024, memoryLimit: limit, want: 1024 * mib},
		{name: "explicit above half limit", configuredMB: 5000, memoryLimit: limit, want: 4 << 30},
		{name: "explicit without limit", configuredMB: 1024, want: 1024 * mib},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, resolveGCHeapFloorBytes(tt.configuredMB, tt.memoryLimit))
		})
	}
}
