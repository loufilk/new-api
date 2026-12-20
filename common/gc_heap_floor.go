package common

import (
	"context"
	"math"
	"math/bits"
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/pkg/lifecycle"
)

type gcHeapFloorConfig struct {
	room    uint64
	ceiling uint64
}

var configuredGCHeapFloor = sync.OnceValue(func() gcHeapFloorConfig {
	return resolveGCHeapFloorBytes(GetEnvOrDefault("GC_HEAP_FLOOR_MB", 0), goMemoryLimit())
})

// gcHeapFloorToApply returns the configured garbage room and ceiling only when
// this process has a usable, enabled GOGC setting.
func gcHeapFloorToApply() (gcHeapFloorConfig, int) {
	sample := []metrics.Sample{{Name: "/gc/gogc:percent"}}
	metrics.Read(sample)
	if sample[0].Value.Kind() != metrics.KindUint64 {
		return gcHeapFloorConfig{}, 0
	}
	configuredValue := sample[0].Value.Uint64()
	if configuredValue > math.MaxInt32 {
		return gcHeapFloorConfig{}, 0
	}
	return configuredGCHeapFloor(), int(configuredValue)
}

// resolveGCHeapFloorBytes turns GC_HEAP_FLOOR_MB into a garbage room and its
// heap ceiling. Zero derives three eighths of GOMEMLIMIT, while a negative
// value turns both off. An explicit room is capped at half of GOMEMLIMIT.
func resolveGCHeapFloorBytes(configuredMB int, memoryLimit uint64) gcHeapFloorConfig {
	if configuredMB < 0 {
		return gcHeapFloorConfig{}
	}
	var room uint64
	if configuredMB == 0 {
		if memoryLimit == 0 {
			return gcHeapFloorConfig{}
		}
		room = memoryLimit/8*3 + memoryLimit%8*3/8
	} else {
		value := uint64(configuredMB)
		if memoryLimit > 0 {
			maximum := memoryLimit / 2
			if value > maximum/(1<<20) {
				room = maximum
			} else {
				room = value * (1 << 20)
			}
		} else if value > math.MaxUint64/(1<<20) {
			room = math.MaxUint64
		} else {
			room = value * (1 << 20)
		}
	}
	if memoryLimit == 0 {
		return gcHeapFloorConfig{room: room}
	}
	return gcHeapFloorConfig{room: room, ceiling: memoryLimit/4*3 + memoryLimit%4*3/4}
}

// gcHeapFloorPercent returns the smallest GC percentage that gives the
// configured garbage room without exceeding the heap ceiling. It accounts for
// the runtime's heap-goal formula and 4 MiB heap minimum.
// The result is bounded to the largest value accepted by runtime/debug.SetGCPercent.
func gcHeapFloorPercent(configured int, room, ceiling, live, stackAndGlobals uint64) int {
	if configured < 0 || room == 0 {
		return configured
	}
	target := live + room
	if target < live {
		target = math.MaxUint64
	}
	if ceiling > 0 {
		target = min(target, ceiling)
	}
	if target <= live {
		return configured
	}

	denominator := live + stackAndGlobals
	if denominator < live {
		denominator = math.MaxUint64
	}
	minimumProductHigh, minimumProductLow := bits.Mul64(target, 100)
	heapMinimumPercent, minimumRemainder := bits.Div64(minimumProductHigh, minimumProductLow, 4<<20)
	if minimumRemainder != 0 {
		heapMinimumPercent++
	}
	if heapMinimumPercent <= uint64(configured) {
		return configured
	}
	if denominator == 0 {
		if heapMinimumPercent > math.MaxInt32 {
			return math.MaxInt32
		}
		return int(heapMinimumPercent)
	}

	neededBytes := target - live
	quotient, remainder := neededBytes/denominator, neededBytes%denominator
	if quotient > math.MaxInt32/100 {
		if heapMinimumPercent < math.MaxInt32 {
			return int(heapMinimumPercent)
		}
		return math.MaxInt32
	}

	percent := quotient * 100
	productHigh, productLow := bits.Mul64(remainder, 100)
	fraction, productRemainder := bits.Div64(productHigh, productLow, denominator)
	percent += fraction
	if productRemainder != 0 {
		percent++
	}
	percent = min(percent, heapMinimumPercent)
	if percent > math.MaxInt32 {
		return math.MaxInt32
	}
	if percent < uint64(configured) {
		return configured
	}
	return int(percent)
}

// RunGCHeapFloor keeps the configured garbage room above live heap, up to the
// ceiling, while retaining the original GOGC setting when the worker exits.
func RunGCHeapFloor(schedule, work context.Context) {
	config, configured := gcHeapFloorToApply()
	if config.room == 0 {
		return
	}

	samples := []metrics.Sample{
		{Name: "/gc/cycles/total:gc-cycles"},
		{Name: "/gc/heap/live:bytes"},
		{Name: "/gc/scan/stack:bytes"},
		{Name: "/gc/scan/globals:bytes"},
	}

	setPercent := configured
	defer func() {
		if setPercent != configured {
			debug.SetGCPercent(configured)
		}
	}()

	lastCycles := uint64(0)
	lifecycle.Periodic(schedule, work, func() time.Duration { return 250 * time.Millisecond }, false, func(context.Context) {
		metrics.Read(samples)
		for _, sample := range samples {
			if sample.Value.Kind() != metrics.KindUint64 {
				return
			}
		}
		cycles := samples[0].Value.Uint64()
		if cycles == lastCycles {
			return
		}
		lastCycles = cycles
		percent := gcHeapFloorPercent(configured, config.room, config.ceiling, samples[1].Value.Uint64(),
			samples[2].Value.Uint64()+samples[3].Value.Uint64())
		if percent != setPercent {
			debug.SetGCPercent(percent)
			setPercent = percent
		}
	})
}
