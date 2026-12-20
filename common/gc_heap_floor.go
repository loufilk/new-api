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

var configuredGCHeapFloor = sync.OnceValue(func() uint64 {
	return resolveGCHeapFloorBytes(GetEnvOrDefault("GC_HEAP_FLOOR_MB", 0), goMemoryLimit())
})

// resolveGCHeapFloorBytes turns the GC_HEAP_FLOOR_MB setting into a byte
// budget. Zero derives a quarter of GOMEMLIMIT, while a negative value turns
// the floor off.
func resolveGCHeapFloorBytes(configuredMB int, memoryLimit uint64) uint64 {
	if configuredMB < 0 {
		return 0
	}
	if configuredMB == 0 {
		if memoryLimit == 0 {
			return 0
		}
		return memoryLimit / 4
	}

	value := uint64(configuredMB)
	if memoryLimit > 0 {
		maximum := memoryLimit / 2
		if value > maximum/(1<<20) {
			return maximum
		}
	}
	if value > math.MaxUint64/(1<<20) {
		return math.MaxUint64
	}
	return value * (1 << 20)
}

// gcHeapFloorPercent returns the smallest non-negative GC percentage that
// reaches floor bytes using the runtime's heap-goal formula and heap minimum.
// The result is bounded to the largest value accepted by runtime/debug.SetGCPercent.
func gcHeapFloorPercent(configured int, floor, live, stackAndGlobals uint64) int {
	if configured < 0 || floor == 0 || live == 0 || floor <= live {
		return configured
	}

	denominator := live + stackAndGlobals
	if denominator < live {
		denominator = math.MaxUint64
	}
	minimumProductHigh, minimumProductLow := bits.Mul64(floor, 100)
	heapMinimumPercent, minimumRemainder := bits.Div64(minimumProductHigh, minimumProductLow, 4<<20)
	if minimumRemainder != 0 {
		heapMinimumPercent++
	}
	if heapMinimumPercent <= uint64(configured) {
		return configured
	}

	neededBytes := floor - live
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
	if percent > heapMinimumPercent {
		percent = heapMinimumPercent
	}
	if percent > math.MaxInt32 {
		return math.MaxInt32
	}
	if percent < uint64(configured) {
		return configured
	}
	return int(percent)
}

// RunGCHeapFloor keeps the next heap goal above the configured floor while
// retaining the process's original GOGC setting when the worker exits.
func RunGCHeapFloor(schedule, work context.Context) {
	gogcSample := []metrics.Sample{{Name: "/gc/gogc:percent"}}
	metrics.Read(gogcSample)
	if gogcSample[0].Value.Kind() != metrics.KindUint64 {
		return
	}
	configuredValue := gogcSample[0].Value.Uint64()
	if configuredValue > math.MaxInt32 {
		return
	}
	configured := int(configuredValue)
	floor := configuredGCHeapFloor()
	if floor == 0 {
		return
	}

	samples := []metrics.Sample{
		{Name: "/gc/heap/live:bytes"},
		{Name: "/gc/scan/stack:bytes"},
		{Name: "/gc/scan/globals:bytes"},
		{Name: "/gc/cycles/total:gc-cycles"},
	}

	setPercent := configured
	defer func() {
		if setPercent != configured {
			debug.SetGCPercent(configured)
		}
	}()

	lastCycles := uint64(0)
	lifecycle.Periodic(schedule, work, func() time.Duration { return time.Second }, false, func(context.Context) {
		metrics.Read(samples)
		for _, sample := range samples {
			if sample.Value.Kind() != metrics.KindUint64 {
				return
			}
		}
		cycles := samples[3].Value.Uint64()
		if cycles == lastCycles {
			return
		}
		lastCycles = cycles
		percent := gcHeapFloorPercent(configured, floor, samples[0].Value.Uint64(),
			samples[1].Value.Uint64()+samples[2].Value.Uint64())
		if percent != setPercent {
			debug.SetGCPercent(percent)
			setPercent = percent
		}
	})
}
