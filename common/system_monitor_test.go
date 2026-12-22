package common

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManagedSystemMonitorClearsDisabledStatusAndStopsOnDrain(t *testing.T) {
	previousConfig, previousStatus := GetPerformanceMonitorConfig(), GetSystemStatus()
	t.Cleanup(func() {
		SetPerformanceMonitorConfig(previousConfig)
		latestSystemStatus.Store(previousStatus)
	})
	SetPerformanceMonitorConfig(PerformanceMonitorConfig{})
	synctest.Test(t, func(t *testing.T) {
		latestSystemStatus.Store(SystemStatus{CPUUsage: 100, CPUOverloaded: true, SampledAt: time.Now()})
		schedule, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			RunSystemMonitor(schedule, context.Background())
		}()
		synctest.Wait()
		status := GetSystemStatus()
		assert.False(t, status.CPUOverloaded, "disabled monitoring must not retain an old overload")
		assert.Zero(t, status.CPUUsage)
		assert.Equal(t, time.Now(), status.SampledAt)
		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("the managed monitor must stop when scheduling is drained")
		}
	})
}

// newTestContainerUsage 在临时目录中构造 cgroup 文件，避免依赖运行环境的真实 cgroup。
func newTestContainerUsage(t *testing.T, schedulableCPUs float64, files map[string]string) *containerUsage {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		writeTestCgroupFile(t, filepath.Join(root, name), content)
	}
	return &containerUsage{cgroupRoot: root, schedulableCPUs: schedulableCPUs}
}

func writeTestCgroupFile(t *testing.T, path string, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func TestContainerCPUSaturation(t *testing.T) {
	tests := []struct {
		name            string
		schedulableCPUs float64
		files           map[string]string
		usageFile       string
		usageAfter      string
		want            float64
	}{
		{
			name:            "cgroup v2 quota",
			schedulableCPUs: 4,
			files:           map[string]string{"cpu.max": "200000 100000\n", "cpu.stat": "usage_usec 1000000\nuser_usec 900000\n"},
			usageFile:       "cpu.stat",
			usageAfter:      "usage_usec 6000000\n", // 5 秒用 1 核，配额 2 核
			want:            50,
		},
		{
			name:            "fractional quota",
			schedulableCPUs: 4,
			files:           map[string]string{"cpu.max": "50000 100000\n", "cpu.stat": "usage_usec 1000000\n"},
			usageFile:       "cpu.stat",
			usageAfter:      "usage_usec 3500000\n", // 5 秒用 0.5 核，配额 0.5 核
			want:            100,
		},
		{
			name:            "quota above schedulable CPUs",
			schedulableCPUs: 1,
			files:           map[string]string{"cpu.max": "200000 100000\n", "cpu.stat": "usage_usec 1000000\n"},
			usageFile:       "cpu.stat",
			usageAfter:      "usage_usec 6000000\n", // cpuset 只有 1 核，已打满
			want:            100,
		},
		{
			name:            "cgroup v1 quota",
			schedulableCPUs: 4,
			files: map[string]string{
				"cpu/cpu.cfs_quota_us":  "200000\n",
				"cpu/cpu.cfs_period_us": "100000\n",
				"cpuacct/cpuacct.usage": "1000000000\n",
			},
			usageFile:  "cpuacct/cpuacct.usage",
			usageAfter: "11000000000\n", // 纳秒：5 秒用 2 核
			want:       100,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			usage := newTestContainerUsage(t, tt.schedulableCPUs, tt.files)
			base := time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC)
			_, ok := usage.cpuSaturation(base)
			assert.False(t, ok, "首次采样只建立基线")

			writeTestCgroupFile(t, filepath.Join(usage.cgroupRoot, tt.usageFile), tt.usageAfter)
			got, ok := usage.cpuSaturation(base.Add(5 * time.Second))
			require.True(t, ok)
			assert.InDelta(t, tt.want, got, 0.01)
		})
	}
}

func TestContainerCPUSaturationFallsBackWithoutQuota(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
	}{
		{name: "cgroup v2 unlimited", files: map[string]string{"cpu.max": "max 100000\n", "cpu.stat": "usage_usec 1000000\n"}},
		{name: "cgroup v1 unlimited", files: map[string]string{"cpu/cpu.cfs_quota_us": "-1\n", "cpu/cpu.cfs_period_us": "100000\n", "cpuacct/cpuacct.usage": "1000\n"}},
		{name: "no cgroup files"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			usage := newTestContainerUsage(t, 4, tt.files)
			base := time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC)
			usage.cpuSaturation(base)
			_, ok := usage.cpuSaturation(base.Add(5 * time.Second))
			assert.False(t, ok, "没有配额时交由调用方回退宿主机口径")
		})
	}
}

func TestContainerMemoryUsageUsesWorkingSet(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  float64
	}{
		{
			name: "cgroup v2 excludes inactive file cache",
			files: map[string]string{
				"memory.current": "266338304\n",
				"memory.max":     "268435456\n",
				"memory.stat":    "anon 4435968\nfile 253362176\ninactive_file 251662336\n",
			},
			want: 5.4672,
		},
		{
			name: "cgroup v2 high working set keeps protection",
			files: map[string]string{
				"memory.current": "255852544\n",
				"memory.max":     "268435456\n",
				"memory.stat":    "anon 254803968\ninactive_file 1048576\n",
			},
			want: 94.9219,
		},
		{
			name: "cgroup v1 uses hierarchical inactive file cache",
			files: map[string]string{
				"memory/memory.usage_in_bytes": "805306368\n",
				"memory/memory.limit_in_bytes": "1610612736\n",
				"memory/memory.stat":           "inactive_file 999\ntotal_inactive_file 268435456\n",
			},
			want: 33.3333,
		},
		{
			name: "cache larger than usage does not underflow",
			files: map[string]string{
				"memory.current": "1000\n",
				"memory.max":     "268435456\n",
				"memory.stat":    "inactive_file 2000\n",
			},
			want: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := newTestContainerUsage(t, 4, tt.files).memoryUsage()
			require.True(t, ok)
			assert.InDelta(t, tt.want, got, 0.001)
		})
	}
}

func TestContainerMemoryUsageFallsBackWhenUnavailable(t *testing.T) {
	limited := map[string]string{"memory.current": "266338304\n", "memory.max": "268435456\n"}
	tests := []struct {
		name  string
		files map[string]string
		stat  string
	}{
		{name: "cgroup v2 unlimited", files: map[string]string{"memory.current": "1000\n", "memory.max": "max\n"}, stat: "inactive_file 0\n"},
		{name: "cgroup v1 unlimited", files: map[string]string{
			"memory/memory.usage_in_bytes": "1000\n",
			"memory/memory.limit_in_bytes": "9223372036854771712\n",
			"memory/memory.stat":           "total_inactive_file 0\n",
		}},
		{name: "memory.stat missing", files: limited},
		{name: "inactive file field missing", files: limited, stat: "anon 4435968\n"},
		{name: "inactive file field corrupt", files: limited, stat: "inactive_file abc\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			usage := newTestContainerUsage(t, 4, tt.files)
			if tt.stat != "" {
				writeTestCgroupFile(t, filepath.Join(usage.cgroupRoot, "memory.stat"), tt.stat)
			}
			_, ok := usage.memoryUsage()
			assert.False(t, ok, "拿不到可信工作集时交由调用方回退宿主机口径")
		})
	}
}

func TestLinuxHostMemoryFallbackPreservesOverloadThreshold(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses Linux procfs data")
	}
	proc := t.TempDir()
	t.Setenv("HOST_PROC", proc)
	// Without cgroup data, the original host threshold excludes reclaimable cache.
	// MemAvailable alone would report 95% and trip this administrator's 90% threshold.
	require.NoError(t, os.WriteFile(filepath.Join(proc, "meminfo"), []byte(
		"MemTotal: 1000 kB\nMemFree: 80 kB\nBuffers: 20 kB\nCached: 170 kB\nSReclaimable: 30 kB\nMemAvailable: 50 kB\n",
	), 0600))
	status := collectSystemStatus(newTestContainerUsage(t, 4, nil), newGoRuntimeUsage(), 0)
	require.InDelta(t, 70, status.MemoryUsage, 0.001)

	config := PerformanceMonitorConfig{Enabled: true, MemoryThreshold: 90}
	var detector overloadDetector
	for range overloadConsecutiveSamples {
		detector.mark(&status, config)
	}
	assert.Nil(t, CheckSystemOverload(status, config, status.SampledAt))
}

func TestSystemOverloadRequiresConsecutiveSamples(t *testing.T) {
	config := PerformanceMonitorConfig{Enabled: true, CPUThreshold: 90, MemoryThreshold: 90, DiskThreshold: 95}
	now := time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC)
	cpuSamples := []struct {
		usage        float64
		wantOverload bool
	}{
		{usage: 95, wantOverload: false},
		{usage: 95, wantOverload: false},
		{usage: 95, wantOverload: true},
		{usage: 95, wantOverload: true},
		{usage: 50, wantOverload: false}, // 回落即恢复
		{usage: 95, wantOverload: false}, // 重新累计
		{usage: 95, wantOverload: false},
		{usage: 95, wantOverload: true},
	}

	var detector overloadDetector
	for i, sample := range cpuSamples {
		status := SystemStatus{CPUUsage: sample.usage, SampledAt: now}
		detector.mark(&status, config)
		overload := CheckSystemOverload(status, config, now)
		if !sample.wantOverload {
			assert.Nil(t, overload, "sample %d", i+1)
			continue
		}
		require.NotNil(t, overload, "sample %d", i+1)
		assert.Equal(t, "system_cpu_overloaded", overload.Code)
	}
}

func TestCheckSystemOverload(t *testing.T) {
	now := time.Date(2026, 9, 11, 3, 0, 0, 0, time.UTC)
	enabled := PerformanceMonitorConfig{Enabled: true, CPUThreshold: 90, MemoryThreshold: 90, DiskThreshold: 95}
	cpuOverloaded := SystemStatus{CPUUsage: 99.5, CPUOverloaded: true, SampledAt: now}
	tests := []struct {
		name        string
		status      SystemStatus
		config      PerformanceMonitorConfig
		wantCode    string
		wantMessage string
	}{
		{
			name:        "fresh cpu overload",
			status:      cpuOverloaded,
			config:      enabled,
			wantCode:    "system_cpu_overloaded",
			wantMessage: "system cpu overloaded (current: 99.5%, threshold: 90%)",
		},
		{
			name:        "fresh memory overload",
			status:      SystemStatus{MemoryUsage: 96.2, MemoryOverloaded: true, SampledAt: now},
			config:      enabled,
			wantCode:    "system_memory_overloaded",
			wantMessage: "system memory overloaded (current: 96.2%, threshold: 90%)",
		},
		{
			name:        "fresh disk overload",
			status:      SystemStatus{DiskUsage: 97, DiskOverloaded: true, SampledAt: now},
			config:      enabled,
			wantCode:    "system_disk_overloaded",
			wantMessage: "system disk overloaded (current: 97.0%, threshold: 95%)",
		},
		{
			name:        "lowered threshold reports the active threshold",
			status:      cpuOverloaded,
			config:      PerformanceMonitorConfig{Enabled: true, CPUThreshold: 80},
			wantCode:    "system_cpu_overloaded",
			wantMessage: "system cpu overloaded (current: 99.5%, threshold: 80%)",
		},
		{name: "monitor disabled", status: cpuOverloaded, config: PerformanceMonitorConfig{Enabled: false, CPUThreshold: 90}},
		{name: "cpu threshold disabled at runtime", status: cpuOverloaded, config: PerformanceMonitorConfig{Enabled: true, CPUThreshold: 0}},
		{name: "cpu threshold raised above usage", status: cpuOverloaded, config: PerformanceMonitorConfig{Enabled: true, CPUThreshold: 100}},
		{name: "stale sample", status: SystemStatus{CPUUsage: 99.5, CPUOverloaded: true, SampledAt: now.Add(-31 * time.Second)}, config: enabled},
		{name: "missing sample", status: SystemStatus{CPUUsage: 99.5, CPUOverloaded: true}, config: enabled},
		{name: "usage above threshold without consecutive samples", status: SystemStatus{CPUUsage: 99.5, SampledAt: now}, config: enabled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			overload := CheckSystemOverload(tt.status, tt.config, now)
			if tt.wantCode == "" {
				assert.Nil(t, overload)
				return
			}
			require.NotNil(t, overload)
			assert.Equal(t, tt.wantCode, overload.Code)
			assert.Equal(t, tt.wantMessage, overload.Error())
		})
	}
}

func TestGoMemoryUsageCountsWhatTheCollectorCannotFree(t *testing.T) {
	const gib = uint64(1) << 30
	// 8 GiB limit, 5 GiB live, 9 GiB mapped of which 8 GiB are heap or
	// released: 1 GiB of stacks and runtime structures.
	percent, limit := goMemoryUsage(8*gib, 5*gib, 9*gib, 8*gib)
	assert.InDelta(t, 75.0, percent, 0.001)
	assert.Equal(t, 8*gib, limit)

	// The same live heap with the limit already filled by garbage is no
	// closer to overload.
	garbage, _ := goMemoryUsage(8*gib, 5*gib, 12*gib, 11*gib)
	assert.InDelta(t, 75.0, garbage, 0.001)

	unset, limit := goMemoryUsage(math.MaxInt64, 5*gib, 9*gib, 8*gib)
	assert.Zero(t, unset, "without GOMEMLIMIT there is nothing to compare with")
	assert.Zero(t, limit)
}

func TestShouldCollectGoMemoryOnlyWhenTheOverLimitSampleIsStale(t *testing.T) {
	assert.False(t, shouldCollectGoMemory(84.9, 85, 3, 3))
	assert.True(t, shouldCollectGoMemory(86.1, 85, 3, 3))
	assert.False(t, shouldCollectGoMemory(86.1, 85, 3, 4))
}

func TestGoRuntimeUsageReadsEveryMetric(t *testing.T) {
	previous := debug.SetMemoryLimit(1 << 40)
	t.Cleanup(func() { debug.SetMemoryLimit(previous) })
	runtime.GC()

	goRuntime := newGoRuntimeUsage()
	var status SystemStatus
	goRuntime.sample(&status)
	for _, sample := range goRuntime.samples {
		assert.NotEqual(t, metrics.KindBad, sample.Value.Kind(), sample.Name)
	}
	assert.Equal(t, uint64(1<<40), status.GoMemoryLimit)
	assert.Positive(t, status.GoMemoryUsage)
	assert.Less(t, status.GoMemoryUsage, 1.0)
}

func TestSampleGoRuntimeStatusWorksWhenMonitoringIsDisabled(t *testing.T) {
	previous := debug.SetMemoryLimit(1 << 40)
	t.Cleanup(func() { debug.SetMemoryLimit(previous) })

	status := sampleGoRuntimeStatus(newGoRuntimeUsage())
	assert.Equal(t, uint64(1<<40), status.GoMemoryLimit)
	assert.NotZero(t, status.SampledAt)
}

func TestGoMemoryOverloadRefusesBeforeTheContainerIsFull(t *testing.T) {
	config := PerformanceMonitorConfig{Enabled: true, MemoryThreshold: 90, GoMemoryThreshold: 85}
	now := time.Date(2026, 12, 19, 7, 40, 0, 0, time.UTC)
	// The incident: 8 GiB GOMEMLIMIT in a 17 GiB container.
	status := SystemStatus{MemoryUsage: 52, GoMemoryUsage: 97.4, SampledAt: now}
	var detector overloadDetector
	for range overloadConsecutiveSamples - 1 {
		detector.mark(&status, config)
		assert.Nil(t, CheckSystemOverload(status, config, now))
	}
	detector.mark(&status, config)
	overload := CheckSystemOverload(status, config, now)
	require.NotNil(t, overload)
	assert.Equal(t, "system_memory_overloaded", overload.Code)
	assert.Equal(t, "system go memory overloaded (current: 97.4%, threshold: 85%)", overload.Error())

	config.GoMemoryThreshold = 0
	assert.Nil(t, CheckSystemOverload(status, config, now), "zero turns the check off at once")
}
