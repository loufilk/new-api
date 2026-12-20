package common

import (
	"errors"
	"sync"
	"sync/atomic"
)

// DiskCacheConfig 磁盘缓存配置（由 performance_setting 包更新）
type DiskCacheConfig struct {
	// Enabled 是否启用磁盘缓存
	Enabled bool
	// ThresholdMB 触发磁盘缓存的请求体大小阈值（MB）
	ThresholdMB int
	// MaxSizeMB 磁盘缓存最大总大小（MB）
	MaxSizeMB int
	// Path 磁盘缓存目录
	Path string
	// MemoryBudgetMB limits the request and upstream bodies held in memory, in
	// MB. Zero derives the limit from the process memory limit; a negative
	// value removes it.
	MemoryBudgetMB int
	// OutboundBodyReplaySeconds keeps an outbound memory body available for
	// transport replay after its first send. Zero keeps disk-backed behavior.
	OutboundBodyReplaySeconds int
	// MemoryFirst admits bodies at or above the disk threshold to memory when
	// the large-body admission limit has room.
	MemoryFirst bool
}

// 全局磁盘缓存配置
var diskCacheConfig = DiskCacheConfig{
	Enabled:     false,
	ThresholdMB: 10,
	MaxSizeMB:   1024,
	Path:        "",
}
var diskCacheConfigMu sync.RWMutex

// GetDiskCacheConfig 获取磁盘缓存配置
func GetDiskCacheConfig() DiskCacheConfig {
	diskCacheConfigMu.RLock()
	defer diskCacheConfigMu.RUnlock()
	return diskCacheConfig
}

// SetDiskCacheConfig 设置磁盘缓存配置
func SetDiskCacheConfig(config DiskCacheConfig) {
	diskCacheConfigMu.Lock()
	defer diskCacheConfigMu.Unlock()
	diskCacheConfig = config
}

// IsDiskCacheEnabled 是否启用磁盘缓存
func IsDiskCacheEnabled() bool {
	diskCacheConfigMu.RLock()
	defer diskCacheConfigMu.RUnlock()
	return diskCacheConfig.Enabled
}

// GetDiskCacheThresholdBytes 获取磁盘缓存阈值（字节）
func GetDiskCacheThresholdBytes() int64 {
	diskCacheConfigMu.RLock()
	defer diskCacheConfigMu.RUnlock()
	return int64(diskCacheConfig.ThresholdMB) << 20
}

// GetDiskCacheMaxSizeBytes 获取磁盘缓存最大大小（字节）
func GetDiskCacheMaxSizeBytes() int64 {
	diskCacheConfigMu.RLock()
	defer diskCacheConfigMu.RUnlock()
	return int64(diskCacheConfig.MaxSizeMB) << 20
}

// GetDiskCachePath 获取磁盘缓存目录
func GetDiskCachePath() string {
	diskCacheConfigMu.RLock()
	defer diskCacheConfigMu.RUnlock()
	return diskCacheConfig.Path
}

// ErrBodyMemoryExhausted refuses a request body that neither fits the body
// memory budget nor can go to the disk cache.
var ErrBodyMemoryExhausted = errors.New("request body memory is exhausted")

// Body memory admission policy.
//   - Count every inbound and outbound body held in memory, including uploads
//     in progress. Memory-first checks a declared large body against its whole
//     length, while reservation follows bytes received; a declaration alone
//     holds at most the initial 64 KiB allocation.
//   - A body below the threshold, or any inbound body when memory-first does
//     not apply, uses the whole budget, then the disk cache when enabled and
//     available, else 503 with Retry-After. A large inbound body under
//     memory-first uses budget-budget/16, then the disk cache as before,
//     when memory-first is disabled. An outbound
//     body uses the whole budget under memory-first and three quarters otherwise,
//     then the disk cache. Bytes already in memory are charged past the limit.
//   - Outbound bodies last only for the replay window, large inbound bodies for
//     the whole request, so the avoided disk write costs less memory-time for
//     outbound data. Total-usage limits therefore stop large inbound bodies
//     first and do not refuse outbound bodies because of them. A slow upload
//     holds what it has reserved so far until the 408 cutoff from
//     body_read_grace_seconds and body_read_min_rate_kb. Reservation equals
//     allocation for memory bodies: a declared large body grows by factor
//     eight while its buffer is below 1 MiB, then doubles, holding at most
//     eight times what it has sent up to about 4 MiB and at most twice beyond.
//   - The automatic value is half of GOMEMLIMIT, leaving 35% under the default
//     85% monitor_go_memory_threshold for non-body memory, above the measured
//     0.7 GiB at 7,400 in-flight requests. Without GOMEMLIMIT, collection can
//     reach twice live heap, so the container fallback is a quarter. The GC heap
//     floor is a quarter and remains below this budget.
var automaticBodyMemoryBudget = sync.OnceValue(func() int64 {
	if limit := goMemoryLimit(); limit > 0 {
		return int64(limit / 2)
	}
	if limit, ok := newContainerUsage().memoryLimit(); ok {
		return int64(limit / 4)
	}
	return 0
})

// GetBodyMemoryBudgetBytes returns the body memory budget in bytes, zero when
// bodies in memory are not limited.
func GetBodyMemoryBudgetBytes() int64 {
	diskCacheConfigMu.RLock()
	configured := diskCacheConfig.MemoryBudgetMB
	diskCacheConfigMu.RUnlock()
	switch {
	case configured > 0:
		return int64(configured) << 20
	case configured < 0:
		return 0
	default:
		return automaticBodyMemoryBudget()
	}
}

func bodyMemoryFits(size int64) bool {
	budget := GetBodyMemoryBudgetBytes()
	return budget <= 0 || atomic.LoadInt64(&diskCacheStats.CurrentMemoryUsageBytes)+size <= budget
}

func bodyMemoryFirstEnabled() bool {
	config := GetDiskCacheConfig()
	return config.Enabled && config.MemoryFirst && GetBodyMemoryBudgetBytes() > 0
}

func largeBodyMemoryLimit(budget int64) int64 {
	return budget - budget/16
}

func reserveBodyMemoryWithLimit(size, limit int64) bool {
	if size <= 0 {
		return true
	}
	for {
		current := atomic.LoadInt64(&diskCacheStats.CurrentMemoryUsageBytes)
		if limit > 0 && current+size > limit {
			return false
		}
		if atomic.CompareAndSwapInt64(&diskCacheStats.CurrentMemoryUsageBytes, current, current+size) {
			return true
		}
	}
}

// reserveBodyMemory charges size bytes to the budget, or charges nothing and
// reports false when they do not fit.
func reserveBodyMemory(size int64) bool {
	budget := GetBodyMemoryBudgetBytes()
	return reserveBodyMemoryWithLimit(size, budget)
}

func releaseBodyMemory(size int64) {
	atomic.AddInt64(&diskCacheStats.CurrentMemoryUsageBytes, -size)
}

// DiskCacheStats 磁盘缓存统计信息
type DiskCacheStats struct {
	// 当前活跃的磁盘缓存文件数
	ActiveDiskFiles int64 `json:"active_disk_files"`
	// 当前磁盘缓存总大小（字节）
	CurrentDiskUsageBytes int64 `json:"current_disk_usage_bytes"`
	// 当前内存缓存数量
	ActiveMemoryBuffers int64 `json:"active_memory_buffers"`
	// 当前内存缓存总大小（字节）
	CurrentMemoryUsageBytes int64 `json:"current_memory_usage_bytes"`
	// 磁盘缓存命中次数
	DiskCacheHits int64 `json:"disk_cache_hits"`
	// 内存缓存命中次数
	MemoryCacheHits int64 `json:"memory_cache_hits"`
	// 磁盘缓存最大限制（字节）
	DiskCacheMaxBytes int64 `json:"disk_cache_max_bytes"`
	// 磁盘缓存阈值（字节）
	DiskCacheThresholdBytes int64 `json:"disk_cache_threshold_bytes"`
	// 内存中请求体的预算（字节），0 表示不限制
	MemoryBudgetBytes int64 `json:"memory_budget_bytes"`
	// 进程启动以来写入缓存文件的数量
	DiskWrittenFiles int64 `json:"disk_written_files"`
	// 进程启动以来写入缓存文件的字节数
	DiskWrittenBytes int64 `json:"disk_written_bytes"`
}

var diskCacheStats DiskCacheStats

// GetDiskCacheStats 获取缓存统计信息
func GetDiskCacheStats() DiskCacheStats {
	stats := DiskCacheStats{
		ActiveDiskFiles:         atomic.LoadInt64(&diskCacheStats.ActiveDiskFiles),
		CurrentDiskUsageBytes:   atomic.LoadInt64(&diskCacheStats.CurrentDiskUsageBytes),
		ActiveMemoryBuffers:     atomic.LoadInt64(&diskCacheStats.ActiveMemoryBuffers),
		CurrentMemoryUsageBytes: atomic.LoadInt64(&diskCacheStats.CurrentMemoryUsageBytes),
		DiskCacheHits:           atomic.LoadInt64(&diskCacheStats.DiskCacheHits),
		MemoryCacheHits:         atomic.LoadInt64(&diskCacheStats.MemoryCacheHits),
		DiskWrittenFiles:        atomic.LoadInt64(&diskCacheStats.DiskWrittenFiles),
		DiskWrittenBytes:        atomic.LoadInt64(&diskCacheStats.DiskWrittenBytes),
		DiskCacheMaxBytes:       GetDiskCacheMaxSizeBytes(),
		DiskCacheThresholdBytes: GetDiskCacheThresholdBytes(),
		MemoryBudgetBytes:       GetBodyMemoryBudgetBytes(),
	}
	return stats
}

// IncrementDiskFiles 增加磁盘文件计数
func IncrementDiskFiles(size int64) {
	atomic.AddInt64(&diskCacheStats.ActiveDiskFiles, 1)
	atomic.AddInt64(&diskCacheStats.CurrentDiskUsageBytes, size)
}

func recordDiskCacheBytesWritten(size int) {
	if size > 0 {
		atomic.AddInt64(&diskCacheStats.DiskWrittenBytes, int64(size))
	}
}

// DecrementDiskFiles 减少磁盘文件计数
func DecrementDiskFiles(size int64) {
	if atomic.AddInt64(&diskCacheStats.ActiveDiskFiles, -1) < 0 {
		atomic.StoreInt64(&diskCacheStats.ActiveDiskFiles, 0)
	}
	if atomic.AddInt64(&diskCacheStats.CurrentDiskUsageBytes, -size) < 0 {
		atomic.StoreInt64(&diskCacheStats.CurrentDiskUsageBytes, 0)
	}
}

func reserveDiskCacheBytes(size int64) bool {
	if size <= 0 {
		return true
	}
	maxBytes := GetDiskCacheMaxSizeBytes()
	for {
		current := atomic.LoadInt64(&diskCacheStats.CurrentDiskUsageBytes)
		if maxBytes <= 0 || current+size > maxBytes {
			return false
		}
		if atomic.CompareAndSwapInt64(&diskCacheStats.CurrentDiskUsageBytes, current, current+size) {
			return true
		}
	}
}

func releaseDiskCacheBytes(size int64) {
	if size > 0 {
		atomic.AddInt64(&diskCacheStats.CurrentDiskUsageBytes, -size)
	}
}

func incrementDiskFileCount() {
	atomic.AddInt64(&diskCacheStats.ActiveDiskFiles, 1)
}

// IncrementMemoryBuffers 增加内存缓存计数
func IncrementMemoryBuffers(size int64) {
	atomic.AddInt64(&diskCacheStats.ActiveMemoryBuffers, 1)
	atomic.AddInt64(&diskCacheStats.CurrentMemoryUsageBytes, size)
}

// DecrementMemoryBuffers 减少内存缓存计数
func DecrementMemoryBuffers(size int64) {
	atomic.AddInt64(&diskCacheStats.ActiveMemoryBuffers, -1)
	atomic.AddInt64(&diskCacheStats.CurrentMemoryUsageBytes, -size)
}

// IncrementDiskCacheHits 增加磁盘缓存命中次数
func IncrementDiskCacheHits() {
	atomic.AddInt64(&diskCacheStats.DiskCacheHits, 1)
}

// IncrementMemoryCacheHits 增加内存缓存命中次数
func IncrementMemoryCacheHits() {
	atomic.AddInt64(&diskCacheStats.MemoryCacheHits, 1)
}

// ResetDiskCacheStats 重置命中统计信息（不重置当前使用量和进程累计写入量）
func ResetDiskCacheStats() {
	atomic.StoreInt64(&diskCacheStats.DiskCacheHits, 0)
	atomic.StoreInt64(&diskCacheStats.MemoryCacheHits, 0)
}

// ResetDiskCacheUsage 重置磁盘缓存使用量统计（用于清理缓存后）
func ResetDiskCacheUsage() {
	atomic.StoreInt64(&diskCacheStats.ActiveDiskFiles, 0)
	atomic.StoreInt64(&diskCacheStats.CurrentDiskUsageBytes, 0)
}

// SyncDiskCacheStats 从实际磁盘状态同步统计信息
// 用于修正统计与实际不符的情况
func SyncDiskCacheStats() {
	fileCount, totalSize, err := GetDiskCacheInfo()
	if err != nil {
		return
	}
	atomic.StoreInt64(&diskCacheStats.ActiveDiskFiles, int64(fileCount))
	atomic.StoreInt64(&diskCacheStats.CurrentDiskUsageBytes, totalSize)
}

// IsDiskCacheAvailable 检查是否可以创建新的磁盘缓存
func IsDiskCacheAvailable(requestSize int64) bool {
	if !IsDiskCacheEnabled() {
		return false
	}
	maxBytes := GetDiskCacheMaxSizeBytes()
	currentUsage := atomic.LoadInt64(&diskCacheStats.CurrentDiskUsageBytes)
	return currentUsage+requestSize <= maxBytes
}
