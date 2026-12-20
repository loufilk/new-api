package common

import (
	"context"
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
	goLimit := goMemoryLimit()
	gcConfig, _ := gcHeapFloorToApply()
	SysLog(LogText("memory limits in MiB (0 = none): container %d, GOMEMLIMIT %d, request bodies %d, GC garbage room %d below %d (0 = off)",
		containerLimit>>20, goLimit>>20, GetBodyMemoryBudgetBytes()>>20, gcConfig.room>>20, gcConfig.ceiling>>20))
	lifecycle.Periodic(schedule, work, func() time.Duration {
		return systemMonitorInterval
	}, true, func(context.Context) {
		config := GetPerformanceMonitorConfig()
		if !config.Enabled {
			detector = overloadDetector{}
			latestSystemStatus.Store(sampleGoRuntimeStatus(goRuntime))
			return
		}
		status := collectSystemStatus(usage, goRuntime, config.GoMemoryThreshold)
		detector.mark(&status, config)
		latestSystemStatus.Store(status)
	})
}

func sampleGoRuntimeStatus(goRuntime *goRuntimeUsage) SystemStatus {
	status := SystemStatus{SampledAt: time.Now()}
	goRuntime.sample(&status)
	return status
}
