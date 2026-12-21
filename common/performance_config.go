package common

import (
	"sync/atomic"
	"time"
)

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

// SpeedBillingPerformanceConfig contains request-path tuning knobs for the
// durable speed-billing inbox. Values are read atomically at their point of
// use so an option change affects newly accepted work without restarting the
// process.
type SpeedBillingPerformanceConfig struct {
	InboxGroupCommitMs int
	SettleLingerMs     int
}

var speedBillingPerformanceConfig atomic.Value

func init() {
	// 初始化默认配置
	performanceMonitorConfig.Store(PerformanceMonitorConfig{
		Enabled:         true,
		CPUThreshold:    90,
		MemoryThreshold: 90,
		DiskThreshold:   90,

		GoMemoryThreshold: 85,
	})
	speedBillingPerformanceConfig.Store(SpeedBillingPerformanceConfig{})
}

// GetPerformanceMonitorConfig 获取性能监控配置
func GetPerformanceMonitorConfig() PerformanceMonitorConfig {
	return performanceMonitorConfig.Load().(PerformanceMonitorConfig)
}

// SetPerformanceMonitorConfig 设置性能监控配置
func SetPerformanceMonitorConfig(config PerformanceMonitorConfig) {
	performanceMonitorConfig.Store(config)
}

func GetSpeedBillingPerformanceConfig() SpeedBillingPerformanceConfig {
	return speedBillingPerformanceConfig.Load().(SpeedBillingPerformanceConfig)
}

func SetSpeedBillingPerformanceConfig(config SpeedBillingPerformanceConfig) {
	speedBillingPerformanceConfig.Store(SpeedBillingPerformanceConfig{
		InboxGroupCommitMs: min(max(config.InboxGroupCommitMs, 0), 50),
		SettleLingerMs:     min(max(config.SettleLingerMs, 0), 5000),
	})
}

// RelayAdmissionConfig holds the limits the relay applies to a request before
// it reads the body.
type RelayAdmissionConfig struct {
	// ArrearsRejectThreshold is how many requests of one user may be refused
	// for an exhausted account within ten seconds before further ones are
	// refused without reading their bodies. Zero turns the guard off.
	ArrearsRejectThreshold int
	// BodyReadGrace and BodyReadMinBytesPerSec bound the upload of a request
	// body: it may take the grace period plus the time its bytes need at the
	// minimum rate. A rate of zero does not bound it.
	BodyReadGrace          time.Duration
	BodyReadMinBytesPerSec int64
	// UserMaxInFlight is how many relay requests one user may have in
	// progress; zero does not limit. UserMaxInFlightOverrides replaces it for
	// the users it names, by ID. It is read, never written, once stored.
	UserMaxInFlight          int
	UserMaxInFlightOverrides map[int]int
	// ReleaseRequestPayload lets the relay drop the decoded messages of a
	// large request once its upstream body is built.
	ReleaseRequestPayload bool
	// ClientBodyEarlyRelease lets the relay close the stored client body and
	// detach the remaining request once the first stream event reaches the client.
	ClientBodyEarlyRelease bool
}

var relayAdmissionConfig atomic.Value

func init() {
	relayAdmissionConfig.Store(RelayAdmissionConfig{
		ArrearsRejectThreshold: 20,
		BodyReadGrace:          30 * time.Second,
		BodyReadMinBytesPerSec: 32 << 10,
		ReleaseRequestPayload:  true,
	})
}

func GetRelayAdmissionConfig() RelayAdmissionConfig {
	return relayAdmissionConfig.Load().(RelayAdmissionConfig)
}

func SetRelayAdmissionConfig(config RelayAdmissionConfig) {
	relayAdmissionConfig.Store(config)
}
