package common

import (
	"fmt"
	"math"
	"runtime"
	"runtime/metrics"
	"sync/atomic"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
)

// DiskSpaceInfo 磁盘空间信息
type DiskSpaceInfo struct {
	// 总空间（字节）
	Total uint64 `json:"total"`
	// 可用空间（字节）
	Free uint64 `json:"free"`
	// 已用空间（字节）
	Used uint64 `json:"used"`
	// 使用百分比
	UsedPercent float64 `json:"used_percent"`
}

// SystemStatus 系统状态信息
type SystemStatus struct {
	CPUUsage    float64
	MemoryUsage float64
	DiskUsage   float64
	// GoMemoryUsage is the memory the Go runtime cannot give back, in percent
	// of GOMEMLIMIT; zero when no limit is set. Above the limit less that
	// memory is all the collector has to work in, and near it the collector
	// runs without pause.
	GoMemoryUsage float64
	// GoMemoryLimit is GOMEMLIMIT in bytes, zero when it is not set.
	GoMemoryLimit uint64
	// GCCPUUsage is the share of the available CPU time the collector took
	// since the previous sample, in percent.
	GCCPUUsage float64
	SampledAt  time.Time
	// 过载判定带连续性要求：单一采样尖峰不再直接熔断，需连续多次超阈值。
	CPUOverloaded    bool
	MemoryOverloaded bool
	DiskOverloaded   bool

	GoMemoryOverloaded bool
}

// SystemOverload 是哨兵据以拒绝请求的过载项，Error 文本带当前值与生效阈值。
type SystemOverload struct {
	Code      string
	Resource  string
	Usage     float64
	Threshold int
}

func (o *SystemOverload) Error() string {
	return fmt.Sprintf("system %s overloaded (current: %.1f%%, threshold: %d%%)", o.Resource, o.Usage, o.Threshold)
}

var latestSystemStatus atomic.Value

const (
	systemMonitorInterval = 5 * time.Second
	// 连续 3 次采样（约 15 秒）仍高于阈值才判定过载，
	// 任一采样回落到阈值以下即恢复，避免瞬时尖峰打满重试。
	overloadConsecutiveSamples = 3
	// 采样超过该时长未刷新（监控未运行或被阻塞）时，哨兵不据此熔断。
	systemStatusMaxAge = 30 * time.Second
)

func init() {
	latestSystemStatus.Store(SystemStatus{})
}

// overloadDetector 为每项资源累计连续超阈值的采样次数：连续 overloadConsecutiveSamples 次
// 才标记过载，任一次回落立即清零并重新累计。
type overloadDetector struct {
	cpuSamples    int
	memorySamples int
	diskSamples   int

	goMemorySamples int
}

func (d *overloadDetector) mark(status *SystemStatus, config PerformanceMonitorConfig) {
	status.CPUOverloaded = countOverloadSample(&d.cpuSamples, exceedsThreshold(status.CPUUsage, config.CPUThreshold))
	status.MemoryOverloaded = countOverloadSample(&d.memorySamples, exceedsThreshold(status.MemoryUsage, config.MemoryThreshold))
	status.DiskOverloaded = countOverloadSample(&d.diskSamples, exceedsThreshold(status.DiskUsage, config.DiskThreshold))
	status.GoMemoryOverloaded = countOverloadSample(&d.goMemorySamples, exceedsThreshold(status.GoMemoryUsage, config.GoMemoryThreshold))
}

func countOverloadSample(samples *int, over bool) bool {
	if !over {
		*samples = 0
		return false
	}
	*samples = min(*samples+1, overloadConsecutiveSamples)
	return *samples == overloadConsecutiveSamples
}

// exceedsThreshold 判断采样值是否超过阈值；阈值 <= 0 表示不检查该项。
func exceedsThreshold(usage float64, threshold int) bool {
	return threshold > 0 && int(usage) > threshold
}

// goRuntimeUsage reads the memory and collector load of the Go runtime. The
// container figures do not show them: with GOMEMLIMIT well below the
// container limit the collector is out of room long before the container is.
type goRuntimeUsage struct {
	samples []metrics.Sample
	// Collector and available CPU seconds at the previous sample.
	gcCPU, availableCPU float64
	gcCycles            uint64
}

const (
	goMetricLive = iota
	goMetricTotal
	goMetricReleased
	goMetricObjects
	goMetricFree
	goMetricUnused
	goMetricGCCPU
	goMetricAvailableCPU
	goMetricGCCycles
)

func newGoRuntimeUsage() *goRuntimeUsage {
	return &goRuntimeUsage{samples: []metrics.Sample{
		goMetricLive:         {Name: "/gc/heap/live:bytes"},
		goMetricTotal:        {Name: "/memory/classes/total:bytes"},
		goMetricReleased:     {Name: "/memory/classes/heap/released:bytes"},
		goMetricObjects:      {Name: "/memory/classes/heap/objects:bytes"},
		goMetricFree:         {Name: "/memory/classes/heap/free:bytes"},
		goMetricUnused:       {Name: "/memory/classes/heap/unused:bytes"},
		goMetricGCCPU:        {Name: "/cpu/classes/gc/total:cpu-seconds"},
		goMetricAvailableCPU: {Name: "/cpu/classes/total:cpu-seconds"},
		goMetricGCCycles:     {Name: "/gc/cycles/total:gc-cycles"},
	}}
}

func (u *goRuntimeUsage) sample(status *SystemStatus) {
	metrics.Read(u.samples)
	bytes := func(metric int) uint64 {
		if u.samples[metric].Value.Kind() != metrics.KindUint64 {
			return 0
		}
		return u.samples[metric].Value.Uint64()
	}
	seconds := func(metric int) float64 {
		if u.samples[metric].Value.Kind() != metrics.KindFloat64 {
			return 0
		}
		return u.samples[metric].Value.Float64()
	}
	status.GoMemoryUsage, status.GoMemoryLimit = goMemoryUsage(goMemoryLimit(), bytes(goMetricLive),
		bytes(goMetricTotal), bytes(goMetricReleased)+bytes(goMetricObjects)+bytes(goMetricFree)+bytes(goMetricUnused))
	u.gcCycles = bytes(goMetricGCCycles)

	gcCPU, availableCPU := seconds(goMetricGCCPU), seconds(goMetricAvailableCPU)
	if u.availableCPU > 0 && availableCPU > u.availableCPU {
		status.GCCPUUsage = max(0, gcCPU-u.gcCPU) / (availableCPU - u.availableCPU) * 100
	}
	u.gcCPU, u.availableCPU = gcCPU, availableCPU
}

// goMemoryUsage returns, in percent of the limit, what the collector cannot
// free: the heap that survived the last collection, and everything the
// runtime maps that is not heap (stacks, its own structures). heapAndReleased
// is the mapped memory that is heap or was returned to the system. Garbage is
// left out on purpose: the heap is allowed to fill up to the limit between
// collections, so the total says nothing about how close the process is.
func goMemoryUsage(limit, live, total, heapAndReleased uint64) (percent float64, effectiveLimit uint64) {
	if limit == 0 || limit >= math.MaxInt64 {
		return 0, 0
	}
	return float64(live+total-min(heapAndReleased, total)) / float64(limit) * 100, limit
}

func collectSystemStatus(usage *containerUsage, goRuntime *goRuntimeUsage, goThreshold int) SystemStatus {
	now := time.Now()
	status := SystemStatus{SampledAt: now}
	previousCycles := goRuntime.gcCycles
	goRuntime.sample(&status)
	if shouldCollectGoMemory(status.GoMemoryUsage, goThreshold, previousCycles, goRuntime.gcCycles) {
		runtime.GC()
		goRuntime.sample(&status)
	}

	// CPU / 内存优先按容器 cgroup 配额计算；容器口径不可用时回退宿主机口径，
	// 保持对未限制资源或被挂载为宿主 cgroup 的环境的兼容。
	if saturation, ok := usage.cpuSaturation(now); ok {
		status.CPUUsage = saturation
	} else if percents, err := cpu.Percent(0, false); err == nil && len(percents) > 0 {
		status.CPUUsage = percents[0]
	}
	if containerMemory, ok := usage.memoryUsage(); ok {
		status.MemoryUsage = containerMemory
	} else if memInfo, err := mem.VirtualMemory(); err == nil && memInfo.Total > 0 {
		status.MemoryUsage = memInfo.UsedPercent
		if runtime.GOOS == "linux" {
			// Keep existing overload thresholds calibrated to gopsutil v3's cache-excluding
			// host metric; v4's UsedPercent subtracts MemAvailable instead.
			total := float64(memInfo.Total)
			used := max(0, total-float64(memInfo.Free)-float64(memInfo.Buffers)-float64(memInfo.Cached))
			status.MemoryUsage = used / total * 100
		}
	}

	diskInfo := GetDiskSpaceInfo()
	if diskInfo.Total > 0 {
		status.DiskUsage = diskInfo.UsedPercent
	}
	return status
}

func shouldCollectGoMemory(usage float64, threshold int, previousCycles, currentCycles uint64) bool {
	return exceedsThreshold(usage, threshold) && previousCycles == currentCycles
}

// GetSystemStatus 获取当前系统状态
func GetSystemStatus() SystemStatus {
	return latestSystemStatus.Load().(SystemStatus)
}

// CheckSystemOverload 返回哨兵应据以熔断的过载项。监控关闭、采样缺失或已超过
// systemStatusMaxAge 时返回 nil。过载标记来自连续采样，阈值按当前配置复核，
// 运行时关闭或调高阈值后立即放行，不必等待下一次采样。
func CheckSystemOverload(status SystemStatus, config PerformanceMonitorConfig, now time.Time) *SystemOverload {
	if !config.Enabled || status.SampledAt.IsZero() || now.Sub(status.SampledAt) > systemStatusMaxAge {
		return nil
	}
	if status.CPUOverloaded && exceedsThreshold(status.CPUUsage, config.CPUThreshold) {
		return &SystemOverload{Code: "system_cpu_overloaded", Resource: "cpu", Usage: status.CPUUsage, Threshold: config.CPUThreshold}
	}
	if status.GoMemoryOverloaded && exceedsThreshold(status.GoMemoryUsage, config.GoMemoryThreshold) {
		return &SystemOverload{Code: "system_memory_overloaded", Resource: "go memory", Usage: status.GoMemoryUsage, Threshold: config.GoMemoryThreshold}
	}
	if status.MemoryOverloaded && exceedsThreshold(status.MemoryUsage, config.MemoryThreshold) {
		return &SystemOverload{Code: "system_memory_overloaded", Resource: "memory", Usage: status.MemoryUsage, Threshold: config.MemoryThreshold}
	}
	if status.DiskOverloaded && exceedsThreshold(status.DiskUsage, config.DiskThreshold) {
		return &SystemOverload{Code: "system_disk_overloaded", Resource: "disk", Usage: status.DiskUsage, Threshold: config.DiskThreshold}
	}
	return nil
}
