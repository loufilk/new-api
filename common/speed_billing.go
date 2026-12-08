package common

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// SpeedBillingConfig selects the postpaid, asynchronous gateway accounting
// model. Configuration is installed once at startup; package users and old
// regression fixtures remain on the strict path until explicitly configured.
type SpeedBillingConfig struct {
	Enabled              bool
	HotSwitchEnabled     bool
	Stream               string
	Group                string
	Consumer             string
	Workers              int
	BatchSize            int
	LocalBuffer          int
	StreamMaxLen         int64
	MaxRetries           int
	FlushInterval        time.Duration
	RedisTimeout         time.Duration
	DBTimeout            time.Duration
	HoldTTL              time.Duration
	BalanceCacheTTL      time.Duration
	ClaimInterval        time.Duration
	ClaimMinIdle         time.Duration
	RetentionInterval    time.Duration
	RetentionBatchSize   int
	RetentionBatches     int
	OutputEstimateTokens int
}

var speedBillingConfig atomic.Pointer[SpeedBillingConfig]

func DefaultSpeedBillingConfig() SpeedBillingConfig {
	host, _ := os.Hostname()
	if host == "" {
		host = "gateway"
	}
	return SpeedBillingConfig{Enabled: true, Stream: "newapi:speed:settle:pending", Group: "settle-workers",
		Consumer: "settle-" + host, Workers: 4, BatchSize: 256, LocalBuffer: 16384,
		StreamMaxLen: 100000, MaxRetries: 5, FlushInterval: 100 * time.Millisecond,
		RedisTimeout: 100 * time.Millisecond, DBTimeout: 5 * time.Second, HoldTTL: 30 * time.Minute,
		BalanceCacheTTL: 5 * time.Second, ClaimInterval: time.Minute, ClaimMinIdle: 5 * time.Minute,
		RetentionInterval: time.Hour, RetentionBatchSize: 1000, RetentionBatches: 16,
		OutputEstimateTokens: 128 * 1024}
}

func ConfigureSpeedBillingFromEnv() error {
	cfg := DefaultSpeedBillingConfig()
	switch strings.ToLower(strings.TrimSpace(os.Getenv("BILLING_MODE"))) {
	case "", "speed_first":
	case "strict":
		cfg.Enabled = false
	default:
		return fmt.Errorf("BILLING_MODE must be speed_first or strict")
	}
	if raw := os.Getenv("BILLING_HOT_SWITCH_ENABLED"); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("BILLING_HOT_SWITCH_ENABLED must be a boolean")
		}
		cfg.HotSwitchEnabled = enabled
	}
	if cfg.HotSwitchEnabled && cfg.Enabled {
		return fmt.Errorf("billing hot switching requires BILLING_MODE=strict as its startup baseline")
	}
	for name, dst := range map[string]*string{"SPEED_BILLING_STREAM": &cfg.Stream, "SPEED_BILLING_GROUP": &cfg.Group, "SPEED_BILLING_CONSUMER": &cfg.Consumer} {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			*dst = value
		}
	}
	for name, dst := range map[string]*int{"SPEED_BILLING_WORKERS": &cfg.Workers, "SPEED_BILLING_BATCH_SIZE": &cfg.BatchSize,
		"SPEED_BILLING_LOCAL_BUFFER": &cfg.LocalBuffer, "SPEED_BILLING_MAX_RETRIES": &cfg.MaxRetries,
		"SPEED_BILLING_RETENTION_BATCH_SIZE": &cfg.RetentionBatchSize, "SPEED_BILLING_RETENTION_BATCHES": &cfg.RetentionBatches,
		"SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS": &cfg.OutputEstimateTokens} {
		if raw := os.Getenv(name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			*dst = n
		}
	}
	if raw := os.Getenv("SPEED_BILLING_STREAM_MAX_LEN"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return fmt.Errorf("SPEED_BILLING_STREAM_MAX_LEN: %w", err)
		}
		cfg.StreamMaxLen = n
	}
	for name, dst := range map[string]*time.Duration{"SPEED_BILLING_FLUSH_INTERVAL": &cfg.FlushInterval,
		"SPEED_BILLING_REDIS_TIMEOUT": &cfg.RedisTimeout, "SPEED_BILLING_DB_TIMEOUT": &cfg.DBTimeout,
		"SPEED_BILLING_HOLD_TTL": &cfg.HoldTTL, "SPEED_BILLING_BALANCE_CACHE_TTL": &cfg.BalanceCacheTTL,
		"SPEED_BILLING_CLAIM_INTERVAL": &cfg.ClaimInterval, "SPEED_BILLING_CLAIM_MIN_IDLE": &cfg.ClaimMinIdle,
		"SPEED_BILLING_RETENTION_INTERVAL": &cfg.RetentionInterval} {
		if raw := os.Getenv(name); raw != "" {
			v, err := time.ParseDuration(raw)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			*dst = v
		}
	}
	return SetSpeedBillingConfig(cfg)
}

func SetSpeedBillingConfig(cfg SpeedBillingConfig) error {
	// Strict mode may still start a consumer for persisted speed events. Keep
	// recovery configuration valid independently of the new-request mode.
	if cfg.Stream == "" || cfg.Group == "" || cfg.Consumer == "" || cfg.Workers < 1 || cfg.Workers > 64 ||
		cfg.BatchSize < 1 || cfg.BatchSize > 2000 || cfg.LocalBuffer < cfg.BatchSize || cfg.StreamMaxLen < 1 ||
		cfg.MaxRetries < 1 || cfg.MaxRetries > 100 || cfg.FlushInterval < time.Millisecond || cfg.FlushInterval > time.Second ||
		cfg.RedisTimeout <= 0 || cfg.DBTimeout <= 0 || cfg.HoldTTL < time.Millisecond || cfg.BalanceCacheTTL <= 0 || cfg.ClaimInterval <= 0 || cfg.ClaimMinIdle <= 0 ||
		cfg.RetentionInterval < time.Minute || cfg.RetentionBatchSize < 1 || cfg.RetentionBatchSize > 5000 || cfg.RetentionBatches < 1 || cfg.RetentionBatches > 100 ||
		cfg.OutputEstimateTokens < 1 || cfg.OutputEstimateTokens > MaxRequestTokens {
		return fmt.Errorf("invalid speed billing configuration")
	}
	speedBillingConfig.Store(&cfg)
	return nil
}

func SpeedBillingEnabled() bool {
	cfg := speedBillingConfig.Load()
	return cfg != nil && cfg.Enabled
}

// BillingHotSwitchEnabled is a process capability, never the effective mode of
// an individual request. The control plane changes account generations without
// replacing the startup configuration or stopping either settlement engine.
func BillingHotSwitchEnabled() bool {
	cfg := speedBillingConfig.Load()
	return cfg != nil && cfg.HotSwitchEnabled
}

func SpeedBillingRuntimeEnabled() bool {
	return SpeedBillingEnabled() || BillingHotSwitchEnabled()
}

func SpeedBillingConfigSnapshot() SpeedBillingConfig {
	if cfg := speedBillingConfig.Load(); cfg != nil {
		return *cfg
	}
	cfg := DefaultSpeedBillingConfig()
	cfg.Enabled = false
	return cfg
}
