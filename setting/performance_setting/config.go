package performance_setting

import (
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

// PerformanceSetting 性能设置配置
type PerformanceSetting struct {
	// DiskCacheEnabled 是否启用磁盘缓存（磁盘换内存）
	DiskCacheEnabled bool `json:"disk_cache_enabled"`
	// DiskCacheThresholdMB 触发磁盘缓存的请求体大小阈值（MB）
	DiskCacheThresholdMB int `json:"disk_cache_threshold_mb"`
	// DiskCacheMaxSizeMB 磁盘缓存最大总大小（MB）
	DiskCacheMaxSizeMB int `json:"disk_cache_max_size_mb"`
	// DiskCachePath 磁盘缓存目录
	DiskCachePath string `json:"disk_cache_path"`
	// BodyMemoryBudgetMB 内存中请求体与上游请求体的总预算（MB）。小请求体可使用全部预算，
	// 大请求体保留十六分之一给突发流量，上游请求体可使用全部预算；超出时优先写入磁盘，
	// 无法写入则拒绝请求。0 按进程限制的一半或容器限制的四分之一自动取值，负数表示不限制。
	BodyMemoryBudgetMB int `json:"body_memory_budget_mb"`
	// OutboundBodyReplaySeconds 上游请求体发送完成后保留内存以便传输层重放，0 表示使用磁盘缓存
	OutboundBodyReplaySeconds int `json:"outbound_body_replay_seconds"`
	// BodyMemoryFirstEnabled 磁盘阈值以上的请求体有预算时优先保存在内存
	BodyMemoryFirstEnabled bool `json:"body_memory_first_enabled"`

	// MonitorEnabled 是否启用性能监控
	MonitorEnabled bool `json:"monitor_enabled"`
	// MonitorCPUThreshold CPU 使用率阈值（%）
	MonitorCPUThreshold int `json:"monitor_cpu_threshold"`
	// MonitorMemoryThreshold 内存使用率阈值（%）
	MonitorMemoryThreshold int `json:"monitor_memory_threshold"`
	// MonitorDiskThreshold 磁盘使用率阈值（%）
	MonitorDiskThreshold int `json:"monitor_disk_threshold"`
	// MonitorGoMemoryThreshold Go 运行时无法归还的内存（存活堆 + 栈与元数据）
	// 占 GOMEMLIMIT 的比例阈值（%）；未设置 GOMEMLIMIT 或为 0 时不检查
	MonitorGoMemoryThreshold int `json:"monitor_go_memory_threshold"`

	// ArrearsRejectThreshold 同一用户 10 秒内因账户无可用资金被拒绝的请求数达到该值后，
	// 后续请求不再读取请求体直接拒绝；0 表示关闭
	ArrearsRejectThreshold int `json:"arrears_reject_threshold"`
	// BodyReadGraceSeconds / BodyReadMinRateKB 请求体上传的时限：宽限秒数加上
	// 已收字节按最低速率（KB/s）所需的时间，超时返回 408；最低速率为 0 表示不限制
	BodyReadGraceSeconds int `json:"body_read_grace_seconds"`
	BodyReadMinRateKB    int `json:"body_read_min_rate_kb"`
	// UserMaxInflight 单个用户同时进行中的转发请求数上限，超出返回 429；0 表示不限制。
	// UserMaxInflightOverrides 按用户 ID 覆盖该上限（如 {"1001": 3000}，值为 0 表示该用户不限制）
	UserMaxInflight          int            `json:"user_max_inflight"`
	UserMaxInflightOverrides map[string]int `json:"user_max_inflight_overrides"`
	// ReleaseRequestPayloadEnabled 大请求（超过 1MB）的上游请求体构建完成后，释放已解码的
	// messages / input / tools；重试时从保存的请求体重新解码
	ReleaseRequestPayloadEnabled bool `json:"release_request_payload_enabled"`
	// ClientBodyEarlyReleaseEnabled 流式响应向客户端写出首个事件后，提前释放已保存的客户端请求体
	ClientBodyEarlyReleaseEnabled bool `json:"client_body_early_release_enabled"`
	// SpeedBillingInboxGroupCommitMs groups durable speed-billing inserts for a
	// short window; zero keeps one insert per request.
	SpeedBillingInboxGroupCommitMs int `json:"speed_billing_inbox_group_commit_ms"`
	// SpeedBillingSettleLingerMs waits before claiming a user's due events so
	// nearby events can settle in one wallet transaction; zero disables it.
	SpeedBillingSettleLingerMs int `json:"speed_billing_settle_linger_ms"`
}

// 默认配置
var performanceSetting = PerformanceSetting{
	DiskCacheEnabled:          false,
	DiskCacheThresholdMB:      10,   // 超过 10MB 使用磁盘缓存
	DiskCacheMaxSizeMB:        1024, // 最大 1GB 磁盘缓存
	DiskCachePath:             "",   // 空表示使用系统临时目录
	OutboundBodyReplaySeconds: 0,
	BodyMemoryFirstEnabled:    false,

	MonitorEnabled:         true,
	MonitorCPUThreshold:    90,
	MonitorMemoryThreshold: 90,
	MonitorDiskThreshold:   95,

	MonitorGoMemoryThreshold: 85,
	ArrearsRejectThreshold:   20,
	BodyReadGraceSeconds:     30,
	BodyReadMinRateKB:        32,

	ReleaseRequestPayloadEnabled:  true,
	ClientBodyEarlyReleaseEnabled: false,
	SpeedBillingSettleLingerMs:    0,
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("performance_setting", &performanceSetting)
	// 同步初始配置到 common 包
	syncToCommon()
}

// syncToCommon 将配置同步到 common 包
func syncToCommon() {
	common.SetDiskCacheConfig(common.DiskCacheConfig{
		Enabled:     performanceSetting.DiskCacheEnabled,
		ThresholdMB: performanceSetting.DiskCacheThresholdMB,
		MaxSizeMB:   performanceSetting.DiskCacheMaxSizeMB,
		Path:        performanceSetting.DiskCachePath,

		MemoryBudgetMB:            performanceSetting.BodyMemoryBudgetMB,
		OutboundBodyReplaySeconds: max(performanceSetting.OutboundBodyReplaySeconds, 0),
		MemoryFirst:               performanceSetting.BodyMemoryFirstEnabled,
	})

	common.SetPerformanceMonitorConfig(common.PerformanceMonitorConfig{
		Enabled:         performanceSetting.MonitorEnabled,
		CPUThreshold:    performanceSetting.MonitorCPUThreshold,
		MemoryThreshold: performanceSetting.MonitorMemoryThreshold,
		DiskThreshold:   performanceSetting.MonitorDiskThreshold,

		GoMemoryThreshold: performanceSetting.MonitorGoMemoryThreshold,
	})

	overrides := make(map[int]int, len(performanceSetting.UserMaxInflightOverrides))
	for user, limit := range performanceSetting.UserMaxInflightOverrides {
		if id, err := strconv.Atoi(user); err == nil && id > 0 {
			overrides[id] = limit
		}
	}
	graceSeconds := max(performanceSetting.BodyReadGraceSeconds, 0)
	if performanceSetting.BodyReadMinRateKB > 0 {
		graceSeconds = max(graceSeconds, 1)
	}
	common.SetRelayAdmissionConfig(common.RelayAdmissionConfig{
		ArrearsRejectThreshold:   performanceSetting.ArrearsRejectThreshold,
		BodyReadGrace:            time.Duration(graceSeconds) * time.Second,
		BodyReadMinBytesPerSec:   int64(performanceSetting.BodyReadMinRateKB) << 10,
		UserMaxInFlight:          performanceSetting.UserMaxInflight,
		UserMaxInFlightOverrides: overrides,
		ReleaseRequestPayload:    performanceSetting.ReleaseRequestPayloadEnabled,
		ClientBodyEarlyRelease:   performanceSetting.ClientBodyEarlyReleaseEnabled,
	})
	common.SetSpeedBillingPerformanceConfig(common.SpeedBillingPerformanceConfig{
		InboxGroupCommitMs: performanceSetting.SpeedBillingInboxGroupCommitMs,
		SettleLingerMs:     performanceSetting.SpeedBillingSettleLingerMs,
	})
}

// GetPerformanceSetting 获取性能设置
func GetPerformanceSetting() *PerformanceSetting {
	return &performanceSetting
}

// UpdateAndSync 更新配置并同步到 common 包
// 当配置从数据库加载后，需要调用此函数同步
func UpdateAndSync() {
	syncToCommon()
}

// GetCacheStats 获取缓存统计信息（代理到 common 包）
func GetCacheStats() common.DiskCacheStats {
	return common.GetDiskCacheStats()
}

// ResetStats 重置统计信息
func ResetStats() {
	common.ResetDiskCacheStats()
}
