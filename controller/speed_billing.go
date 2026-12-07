package controller

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// These routes use the existing administrator authentication and audit chain.
// Counters describe this process; queue length is sampled by the worker.
func GetSpeedBillingStatus(c *gin.Context) {
	cfg := common.SpeedBillingConfigSnapshot()
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"node_name": common.NodeName, "sampled_at": time.Now().Unix(),
		"accounting": model.SpeedBillingStatus(), "display_logs": model.SpeedLogMetrics(),
		"tasks": service.SpeedTaskBillingStatus(),
		"configuration": gin.H{"workers": cfg.Workers, "batch_size": cfg.BatchSize,
			"flush_interval_ms": cfg.FlushInterval.Milliseconds(), "stream_max_length": cfg.StreamMaxLen,
			"balance_cache_ms": cfg.BalanceCacheTTL.Milliseconds(), "hold_ttl_seconds": cfg.HoldTTL.Seconds()},
		"main_pool": speedBillingPoolStatus(model.DB), "log_pool": speedBillingPoolStatus(model.LOG_DB),
	}})
}

func speedBillingPoolStatus(db *gorm.DB) any {
	if db == nil {
		return nil
	}
	pool, err := db.DB()
	if err != nil {
		return nil
	}
	s := pool.Stats()
	return gin.H{"max_open": s.MaxOpenConnections, "open": s.OpenConnections, "in_use": s.InUse, "idle": s.Idle,
		"wait_count": s.WaitCount, "wait_duration_ms": s.WaitDuration.Milliseconds()}
}

func GetSpeedBillingDeadLetters(c *gin.Context) {
	limit := 50
	if raw := c.Query("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 200 {
			common.ApiErrorMsg(c, "limit must be between 1 and 200")
			return
		}
		limit = value
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	rows, err := model.ListSpeedBillingDeadLetters(ctx, limit)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rows})
}

func ReplaySpeedBillingDeadLetter(c *gin.Context) {
	id := c.Param("id")
	if len(id) == 0 || len(id) > 64 {
		common.ApiErrorMsg(c, "invalid event id")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	if err := model.ReplaySpeedBillingDeadLetter(ctx, id); err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "event queued for replay"})
}
