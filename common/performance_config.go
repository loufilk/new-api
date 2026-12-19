package common

import "sync/atomic"

// PerformanceMonitorConfig 性能监控配置
type PerformanceMonitorConfig struct {
	Enabled         bool
	CPUThreshold    int
	MemoryThreshold int
	DiskThreshold   int
	// GoMemoryThreshold is the share of GOMEMLIMIT, in percent, that the
	// memory the Go runtime cannot give back may take. Zero does not check.
	GoMemoryThreshold int
}

var performanceMonitorConfig atomic.Value

func init() {
	// 初始化默认配置
	performanceMonitorConfig.Store(PerformanceMonitorConfig{
		Enabled:         true,
		CPUThreshold:    90,
		MemoryThreshold: 90,
		DiskThreshold:   90,

		GoMemoryThreshold: 85,
	})
}

// GetPerformanceMonitorConfig 获取性能监控配置
func GetPerformanceMonitorConfig() PerformanceMonitorConfig {
	return performanceMonitorConfig.Load().(PerformanceMonitorConfig)
}

// SetPerformanceMonitorConfig 设置性能监控配置
func SetPerformanceMonitorConfig(config PerformanceMonitorConfig) {
	performanceMonitorConfig.Store(config)
}

// RelayAdmissionConfig holds the limits the relay applies to a request before
// it reads the body.
type RelayAdmissionConfig struct {
	// ArrearsRejectThreshold is how many requests of one user may be refused
	// for an exhausted account within ten seconds before further ones are
	// refused without reading their bodies. Zero turns the guard off.
	ArrearsRejectThreshold int
}

var relayAdmissionConfig atomic.Value

func init() {
	relayAdmissionConfig.Store(RelayAdmissionConfig{ArrearsRejectThreshold: 20})
}

func GetRelayAdmissionConfig() RelayAdmissionConfig {
	return relayAdmissionConfig.Load().(RelayAdmissionConfig)
}

func SetRelayAdmissionConfig(config RelayAdmissionConfig) {
	relayAdmissionConfig.Store(config)
}
