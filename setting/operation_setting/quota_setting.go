package operation_setting

import (
	"fmt"
	"math"
	"strconv"

	"github.com/QuantumNous/new-api/setting/config"
)

type QuotaSetting struct {
	OutputReserveMode         string  `json:"output_reserve_mode"`           // empty/off retains original behavior
	EnableFreeModelPreConsume bool    `json:"enable_free_model_pre_consume"` // 是否对免费模型启用预消耗
	TrustQuotaUSD             float64 `json:"trust_quota_usd"`               // 钱包免预扣门槛，0 表示禁用
	PreConsumeMultiplier      float64 `json:"pre_consume_multiplier"`        // 预计输入费用的预扣倍率，仅影响预留
}

// 默认配置
var quotaSetting = QuotaSetting{
	EnableFreeModelPreConsume: true,
	TrustQuotaUSD:             10,
	PreConsumeMultiplier:      1,
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("quota_setting", &quotaSetting)
}

func GetQuotaSetting() *QuotaSetting {
	return &quotaSetting
}

// SnapshotQuotaSetting reads all scalar quota options under the same lock used
// by ConfigManager.Update/LoadFromDB. The returned value is detached; this does
// not freeze other pricing modules or replace a previously captured request state.
func SnapshotQuotaSetting() QuotaSetting {
	return config.Snapshot(config.GlobalConfig, &quotaSetting, func(q *QuotaSetting) QuotaSetting {
		return *q
	})
}

// ValidateQuotaOption validates reservation settings before they are persisted.
func ValidateQuotaOption(key, value string) error {
	if key == "quota_setting.output_reserve_mode" {
		switch value {
		case "", "off", "observe", "enforce":
			return nil
		default:
			return fmt.Errorf("%s must be off, observe, or enforce", key)
		}
	}

	if key != "quota_setting.trust_quota_usd" && key != "quota_setting.pre_consume_multiplier" {
		return nil
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || number < 0 {
		return fmt.Errorf("%s must be a finite non-negative number", key)
	}
	if key == "quota_setting.pre_consume_multiplier" && number == 0 {
		return fmt.Errorf("%s must be greater than zero", key)
	}
	return nil
}

// InputPreConsumeMultiplier rejects invalid runtime settings as well as invalid saves.
func InputPreConsumeMultiplier() (float64, error) {
	return SnapshotQuotaSetting().InputPreConsumeMultiplier()
}

// InputPreConsumeMultiplier validates this detached option value, without a
// second live read. Validation order and the caller's minimum clamp are unchanged.
func (q QuotaSetting) InputPreConsumeMultiplier() (float64, error) {
	multiplier := q.PreConsumeMultiplier
	if multiplier <= 0 || math.IsNaN(multiplier) || math.IsInf(multiplier, 0) {
		return 0, fmt.Errorf("pre-consume multiplier must be a finite number greater than zero")
	}
	return multiplier, nil
}
