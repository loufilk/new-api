package model

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"golang.org/x/sync/singleflight"

	"gorm.io/gorm"
)

// ---------------------------------------------------------------------------
// 模型赠金资格（TokenMix P0-5）
//
// IsModelBonusEligible 采用 fail-closed 语义：只有 models 表中显式配置为
// true 的模型才可使用赠金消费；false / NULL / 模型不存在 / 缓存缺失一律返回
// false。资格映射来自定价缓存（与 /api/pricing 展示同源，含前缀/后缀/包含
// 规则匹配），并在模型元数据变更时由 InvalidateModelBonusEligibleCache
// 立即失效，最长延迟一个刷新周期。
// ---------------------------------------------------------------------------

const modelBonusEligibleCacheTTL = 60 * time.Second

var (
	modelBonusEligibleMap        = make(map[string]bool)
	modelBonusEligibleLock       sync.RWMutex
	modelBonusEligibleTime       time.Time
	modelBonusEligibleOnce       sync.Mutex
	modelBonusEligibleGeneration uint64
	modelBonusEligibleExactLoads singleflight.Group
)

// IsModelBonusEligible 返回模型是否允许使用赠金消费（fail-closed）。
// 显式 true 才允许赠金；速度模式同时缓存不允许赠金的结果，避免普通付费
// 请求因 false/NULL/未配置模型而逐笔回到主库。
func IsModelBonusEligible(modelName string) bool {
	if modelName == "" {
		return false
	}
	modelBonusEligibleLock.RLock()
	fresh := modelBonusEligibleCacheFresh()
	eligible, known := modelBonusEligibleMap[modelName]
	eligible = fresh && eligible
	modelBonusEligibleLock.RUnlock()
	if !fresh {
		loadModelBonusEligible()
		modelBonusEligibleLock.RLock()
		fresh = modelBonusEligibleCacheFresh()
		eligible, known = modelBonusEligibleMap[modelName]
		eligible = fresh && eligible
		modelBonusEligibleLock.RUnlock()
	}
	if eligible {
		return true
	}
	if common.SpeedBillingEnabled() {
		if fresh && known {
			return false
		}
		return speedModelBonusEligibleExact(modelName)
	}

	// 定价缓存未覆盖的模型（如暂无可启用渠道）：回退精确名查询，
	// 同样 fail-closed，仅显式 true 视为可用。
	var row struct {
		BonusEligible *bool
	}
	if err := DB.Model(&Model{}).
		Where("model_name = ?", modelName).
		Select("bonus_eligible").
		First(&row).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			common.SysError("query model bonus_eligible failed: " + err.Error())
		}
		return false
	}
	return row.BonusEligible != nil && *row.BonusEligible
}

// Missing and explicitly ineligible models are common paid-wallet requests.
// Cache both answers in speed mode, with the same pricing TTL and invalidation
// generation as positive eligibility. A database error remains ineligible.
func speedModelBonusEligibleExact(modelName string) bool {
	if DB == nil {
		return false
	}
	database := DB
	modelBonusEligibleLock.RLock()
	generation := modelBonusEligibleGeneration
	modelBonusEligibleLock.RUnlock()
	key := fmt.Sprintf("%p/%d/%s", database, generation, modelName)
	value, _, _ := modelBonusEligibleExactLoads.Do(key, func() (any, error) {
		modelBonusEligibleLock.RLock()
		eligible, known := modelBonusEligibleMap[modelName]
		fresh := modelBonusEligibleCacheFresh() && generation == modelBonusEligibleGeneration
		modelBonusEligibleLock.RUnlock()
		if fresh && known {
			return eligible, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var row struct{ BonusEligible *bool }
		err := database.WithContext(ctx).Model(&Model{}).Where("model_name = ?", modelName).Select("bonus_eligible").First(&row).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		eligible = row.BonusEligible != nil && *row.BonusEligible
		modelBonusEligibleLock.Lock()
		if generation == modelBonusEligibleGeneration && modelBonusEligibleCacheFresh() && len(modelBonusEligibleMap) < 16384 {
			modelBonusEligibleMap[modelName] = eligible
		}
		modelBonusEligibleLock.Unlock()
		return eligible, nil
	})
	return value.(bool)
}

// Caller must hold modelBonusEligibleLock (read or write).
func modelBonusEligibleCacheFresh() bool {
	return !modelBonusEligibleTime.IsZero() && time.Since(modelBonusEligibleTime) < modelBonusEligibleCacheTTL
}

// loadModelBonusEligible 从定价缓存重建资格映射（与 /api/pricing 同源）。
func loadModelBonusEligible() {
	modelBonusEligibleOnce.Lock()
	defer modelBonusEligibleOnce.Unlock()

	// 双检：另一个 goroutine 可能已刷新
	modelBonusEligibleLock.RLock()
	fresh := modelBonusEligibleCacheFresh()
	generation := modelBonusEligibleGeneration
	modelBonusEligibleLock.RUnlock()
	if fresh {
		return
	}

	pricingSnapshot, snapshotTime := getPricingSnapshot()
	loaded := make(map[string]bool)
	for _, pricing := range pricingSnapshot {
		loaded[pricing.ModelName] = pricing.BonusEligible != nil && *pricing.BonusEligible
	}

	modelBonusEligibleLock.Lock()
	// An invalidation after the query began wins over this older snapshot.
	// Do not acquire modelBonusEligibleOnce from invalidation: pricing refresh
	// already holds the pricing lock while this loader may be waiting for it.
	if generation == modelBonusEligibleGeneration {
		modelBonusEligibleMap = loaded
		// Reusing a pricing snapshot must not extend its original TTL.
		modelBonusEligibleTime = snapshotTime
	}
	modelBonusEligibleLock.Unlock()
}

// InvalidateModelBonusEligibleCache 使赠金资格缓存立即失效，下次查询重建。
// 模型元数据（bonus_eligible）发生变更时必须调用，避免资格判定使用旧值。
func InvalidateModelBonusEligibleCache() {
	modelBonusEligibleLock.Lock()
	modelBonusEligibleGeneration++
	modelBonusEligibleMap = make(map[string]bool)
	modelBonusEligibleTime = time.Time{}
	modelBonusEligibleLock.Unlock()
}
