package common

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGCHeapFloorPercent(t *testing.T) {
	const (
		mib          = uint64(1 << 20)
		gib          = uint64(1 << 30)
		heapMinimum  = uint64(4 << 20)
		room         = 3 * gib
		ceiling      = 6 * gib
		live03       = 3 * gib / 10
		live088      = 88 * gib / 100
		live17       = 17 * gib / 10
		live3        = 3 * gib
		thresholdLow = ceiling * 100 / 170
		thresholdAt  = thresholdLow + 1
		live45       = 45 * gib / 10
	)
	tests := []struct {
		name           string
		configured     int
		room           uint64
		ceiling        uint64
		live           uint64
		stackAndGlobal uint64
		want           int
		target         uint64
		checkGoal      bool
	}{
		{name: "room off", configured: 70, want: 70},
		{name: "configured off", configured: -1, room: room, ceiling: ceiling, live: live03, want: -1},
		{name: "live zero", configured: 70, room: room, ceiling: ceiling, want: 76800, target: room, checkGoal: true},
		{name: "live 0.3 GiB", configured: 70, room: room, ceiling: ceiling, live: live03, want: 1001, target: live03 + room, checkGoal: true},
		{name: "live 0.88 GiB", configured: 70, room: room, ceiling: ceiling, live: live088, want: 341, target: live088 + room, checkGoal: true},
		{name: "live 1.7 GiB", configured: 70, room: room, ceiling: ceiling, live: live17, want: 177, target: live17 + room, checkGoal: true},
		{name: "live 3 GiB", configured: 70, room: room, ceiling: ceiling, live: live3, want: 100, target: ceiling, checkGoal: true},
		{name: "just below GOGC point", configured: 70, room: room, ceiling: ceiling, live: thresholdLow, want: 71, target: ceiling, checkGoal: true},
		{name: "at GOGC point", configured: 70, room: room, ceiling: ceiling, live: thresholdAt, want: 70, target: ceiling, checkGoal: true},
		{name: "live at ceiling", configured: 70, room: room, ceiling: ceiling, live: ceiling, want: 70, target: ceiling + ceiling*70/100, checkGoal: true},
		{name: "live above ceiling", configured: 70, room: room, ceiling: ceiling, live: 7 * gib, want: 70, target: 7*gib + 7*gib*70/100, checkGoal: true},
		{name: "live 4.5 GiB", configured: 70, room: room, ceiling: ceiling, live: live45, want: 70, target: live45 + live45*70/100, checkGoal: true},
		{name: "stack and globals counted", configured: 70, room: room, ceiling: ceiling, live: live03, stackAndGlobal: 100 * mib, want: 755, target: live03 + room, checkGoal: true},
		{name: "configured larger than needed", configured: 500, room: room, ceiling: ceiling, live: live17, want: 500},
		{name: "explicit room without ceiling", configured: 70, room: room, live: live03, want: 1001, target: live03 + room, checkGoal: true},
		{name: "heap minimum bound", configured: 0, room: room, ceiling: ceiling, want: 76800, target: room, checkGoal: true},
		{name: "int32 bound", configured: 0, room: math.MaxUint64, live: 1, want: math.MaxInt32},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := gcHeapFloorPercent(tt.configured, tt.room, tt.ceiling, tt.live, tt.stackAndGlobal)
			assert.Equal(t, tt.want, got)
			if !tt.checkGoal {
				return
			}
			denominator := tt.live + tt.stackAndGlobal
			goal := max(tt.live+denominator*uint64(got)/100, heapMinimum*uint64(got)/100)
			previousGoal := max(tt.live+denominator*uint64(got-1)/100, heapMinimum*uint64(got-1)/100)
			require.GreaterOrEqual(t, goal, tt.target)
			assert.Less(t, previousGoal, tt.target)
		})
	}
}

func TestResolveGCHeapFloorBytes(t *testing.T) {
	const gib = uint64(1 << 30)
	limit := uint64(8 * gib)
	tests := []struct {
		name         string
		configuredMB int
		memoryLimit  uint64
		want         gcHeapFloorConfig
	}{
		{name: "automatic with limit", memoryLimit: limit, want: gcHeapFloorConfig{room: 3 * gib, ceiling: 6 * gib}},
		{name: "automatic without limit", want: gcHeapFloorConfig{}},
		{name: "negative", configuredMB: -1, memoryLimit: limit, want: gcHeapFloorConfig{}},
		{name: "explicit below clamp", configuredMB: 1024, memoryLimit: limit, want: gcHeapFloorConfig{room: gib, ceiling: 6 * gib}},
		{name: "explicit above half limit", configuredMB: 5000, memoryLimit: limit, want: gcHeapFloorConfig{room: 4 * gib, ceiling: 6 * gib}},
		{name: "explicit without limit", configuredMB: 1024, want: gcHeapFloorConfig{room: gib}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, resolveGCHeapFloorBytes(tt.configuredMB, tt.memoryLimit))
		})
	}
}
