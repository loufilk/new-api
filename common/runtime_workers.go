package common

import (
	"context"
	"math"
	"runtime/debug"
	"time"

	"github.com/QuantumNous/new-api/pkg/lifecycle"
)

func RunSystemMonitor(schedule, work context.Context) {
	usage := newContainerUsage()
	goRuntime := newGoRuntimeUsage()
	var detector overloadDetector
	// The limits the overload checks work with, once, for whoever reads the
	// log after an incident.
	containerLimit, _ := usage.memoryLimit()
	goLimit := debug.SetMemoryLimit(-1)
	if goLimit == math.MaxInt64 {
		goLimit = 0
	}
	SysLog(LogText("memory limits in MiB (0 = none): container %d, GOMEMLIMIT %d, request bodies %d",
		containerLimit>>20, goLimit>>20, GetBodyMemoryBudgetBytes()>>20))
	lifecycle.Periodic(schedule, work, func() time.Duration {
		return systemMonitorInterval
	}, true, func(context.Context) {
		config := GetPerformanceMonitorConfig()
		if !config.Enabled {
			detector = overloadDetector{}
			latestSystemStatus.Store(SystemStatus{SampledAt: time.Now()})
			return
		}
		status := collectSystemStatus(usage, goRuntime)
		detector.mark(&status, config)
		latestSystemStatus.Store(status)
	})
}
