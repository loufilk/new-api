package controller

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// These routes use the existing administrator authentication and audit chain.
// Counters describe this process. Queue observations are read independently so
// admin-only nodes do not present their uninitialized worker counters as zero.
func GetSpeedBillingStatus(c *gin.Context) {
	cfg := common.SpeedBillingConfigSnapshot()
	queue := gin.H{"available": false, "sampled_at": time.Now().Unix(), "stream_length": nil, "pending": nil, "dead_letters": nil}
	if !common.RedisEnabled || common.RDB == nil {
		queue["error"] = "redis_disabled"
	} else {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 500*time.Millisecond)
		defer cancel()
		pipe := common.RDB.Pipeline()
		length := pipe.XLen(ctx, cfg.Stream)
		pending := pipe.XPending(ctx, cfg.Stream, cfg.Group)
		dead := pipe.XLen(ctx, cfg.Stream+":dead")
		_, err := pipe.Exec(ctx)
		if err == nil {
			queue["available"] = true
			queue["stream_length"] = length.Val()
			queue["pending"] = pending.Val().Count
			queue["dead_letters"] = dead.Val()
		} else if pending.Err() != nil && strings.HasPrefix(pending.Err().Error(), "NOGROUP") && length.Err() == nil && dead.Err() == nil {
			queue["error"] = "consumer_group_missing"
		} else {
			queue["error"] = "redis_queue_unavailable"
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"node_name": common.NodeName, "sampled_at": time.Now().Unix(),
		"accounting": model.SpeedBillingStatus(), "display_logs": model.SpeedLogMetrics(),
		"tasks": service.SpeedTaskBillingStatus(),
		"queue": queue,
		"storage": gin.H{"main_database_type": common.MainDatabaseType(), "log_database_type": common.LogDatabaseType(),
			"log_database_separate": model.LOG_DB != nil && model.LOG_DB != model.DB,
			"redis_enabled":         common.RedisEnabled, "shadow_projection_enabled": os.Getenv("BILLING_SHADOW_PROJECTION_ENABLED") == "true"},
		"configuration": gin.H{"workers": cfg.Workers, "batch_size": cfg.BatchSize,
			"flush_interval_ms": cfg.FlushInterval.Milliseconds(), "stream_max_length": cfg.StreamMaxLen,
			"balance_cache_ms": cfg.BalanceCacheTTL.Milliseconds(), "hold_ttl_seconds": cfg.HoldTTL.Seconds(),
			"output_estimate_tokens": cfg.OutputEstimateTokens},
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
