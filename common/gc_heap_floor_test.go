package common

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGCHeapFloorPercent(t *testing.T) {
	const mib = uint64(1 << 20)
	const heapMinimum = uint64(4 << 20)
	const smallLive = uint64(34) * (1 << 30) / 100
	const floor = uint64(2 << 30)
	tests := []struct {
		name           string
		configured     int
		floor          uint64
		live           uint64
		stackAndGlobal uint64
		want           int
	}{
		{name: "floor off", configured: 70, want: 70},
		{name: "configured off", configured: -1, floor: floor, live: 340 * mib, want: -1},
		{name: "live zero", configured: 70, floor: floor, stackAndGlobal: 128 * mib, want: 70},
		{name: "small live", configured: 70, floor: floor, live: smallLive, want: 489},
		{name: "stack and globals counted", configured: 70, floor: floor, live: smallLive, stackAndGlobal: 100 * mib, want: 380},
		{name: "configured goal reaches floor", configured: 70, floor: 289, live: 170, want: 70},
		{name: "live above floor point", configured: 70, floor: 289, live: 171, want: 70},
		{name: "configured larger than needed", configured: 500, floor: floor, live: 1700 * mib, want: 500},
		{name: "configured exceeds heap minimum", configured: 60000, floor: floor, live: 1, want: 60000},
		{name: "denominator below heap minimum", configured: 0, floor: floor, live: 2 * mib, want: 51200},
		{name: "denominator at heap minimum", configured: 0, floor: floor, live: heapMinimum, want: 51100},
		{name: "denominator one percent above minimum", configured: 0, floor: floor, live: heapMinimum * 101 / 100, want: 50594},
		{name: "overflow bound", configured: 0, floor: floor, live: 1, want: 51200},
		{name: "large floor remains int32 bounded", configured: 0, floor: math.MaxUint64, live: 1, want: math.MaxInt32},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := gcHeapFloorPercent(tt.configured, tt.floor, tt.live, tt.stackAndGlobal)
			assert.Equal(t, tt.want, got)
		})
	}

	got := gcHeapFloorPercent(70, floor, smallLive, 0)
	goal := smallLive + smallLive*uint64(got)/100
	previousGoal := smallLive + smallLive*uint64(got-1)/100
	require.GreaterOrEqual(t, goal, floor)
	assert.Less(t, previousGoal, floor)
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
