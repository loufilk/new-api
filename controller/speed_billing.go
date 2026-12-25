package controller

import (
	"context"
	"errors"
	"mime"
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

type billingModeStatus struct {
	model.BillingModeControl
	Enabled    bool                                `json:"enabled"`
	State      string                              `json:"state"`
	Ready      bool                                `json:"ready"`
	CanSwitch  bool                                `json:"can_switch"`
	NodesReady bool                                `json:"nodes_ready"`
	Reason     string                              `json:"reason,omitempty"`
	Local      model.BillingModeNodeAcknowledgment `json:"local"`
	Nodes      []model.BillingModeNodeStatus       `json:"nodes"`
	Accounts   *model.BillingModeGateSummary       `json:"accounts"`
}

func billingModeAdmissionAvailable(accounts model.BillingModeGateSummary) bool {
	switch accounts.Reason {
	case "", "accounts_waiting_for_existing_work", "account_reconciliation_required":
		return true
	default:
		return false
	}
}

func GetBillingModeStatus(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	control, err := model.GetBillingModeControl(ctx)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusServiceUnavailable, common.NewMessage("Billing mode status is temporarily unavailable."))
		return
	}
	nodes, nodesReady, err := model.GetBillingModeNodes(ctx, control)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusServiceUnavailable, common.NewMessage("Billing mode status is temporarily unavailable."))
		return
	}
	status := billingModeStatus{BillingModeControl: control, Enabled: common.BillingHotSwitchEnabled(), State: "pending",
		Nodes: nodes, NodesReady: nodesReady, Local: model.BillingModeRuntimeStatus()}
	status.CanSwitch = status.Enabled && status.Local.RuntimeReady && nodesReady &&
		status.Local.ControlRevision == control.Revision && status.Local.TargetMode == control.TargetMode
	if !status.Enabled {
		status.State, status.Reason = "disabled", "Billing mode switching is not enabled on this node."
	} else if !status.Local.RuntimeReady {
		status.State, status.Reason = "blocked", "Billing mode switching is not ready on this node."
	}
	for _, node := range nodes {
		if status.Enabled && (!node.Online || !node.Capable || !node.RuntimeReady) {
			status.State, status.Reason = "blocked", "Billing mode switching requires ready gateways and workers on every active node."
		}
	}
	if status.Enabled {
		accounts, err := model.BillingModeGateStatusForControl(ctx, control)
		if err != nil {
			status.State, status.Reason, status.CanSwitch = "blocked", "Account transition status is temporarily unavailable.", false
		} else {
			status.Accounts = &accounts
			if !billingModeAdmissionAvailable(accounts) {
				status.State, status.Reason, status.CanSwitch = "blocked", "Account transition status is temporarily unavailable.", false
			} else if accounts.Blocked > 0 {
				status.State, status.Reason = "blocked", "Some accounts need attention before their billing mode can change."
			} else if status.CanSwitch && accounts.Ready {
				status.State, status.Ready = "ready", true
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": status})
}

func UpdateBillingMode(c *gin.Context) {
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "application/json" {
		common.ApiErrorStatus(c, http.StatusUnsupportedMediaType, common.NewMessage("A JSON request is required"))
		return
	}
	if c.GetHeader("Sec-Fetch-Site") == "cross-site" {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("request origin is not allowed"))
		return
	}
	var request struct {
		TargetMode       string `json:"target_mode"`
		ExpectedRevision *int64 `json:"expected_revision"`
	}
	if common.DecodeJsonStrict(http.MaxBytesReader(c.Writer, c.Request.Body, 2048), &request) != nil ||
		request.ExpectedRevision == nil || *request.ExpectedRevision < 0 || *request.ExpectedRevision > common.MaxWalletQuota ||
		(request.TargetMode != common.BillingModeStrict && request.TargetMode != common.BillingModeSpeedFirst) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid billing mode configuration."))
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if common.BillingHotSwitchEnabled() {
		accounts, err := model.BillingModeGateStatus(ctx)
		if err != nil || !billingModeAdmissionAvailable(accounts) {
			common.ApiErrorStatus(c, http.StatusServiceUnavailable, common.NewMessage("Account transition status is temporarily unavailable."))
			return
		}
	}
	control, err := model.UpdateBillingModeControl(ctx, request.TargetMode, *request.ExpectedRevision, c.GetInt("id"))
	if err != nil {
		status, message := http.StatusServiceUnavailable, "Billing mode status is temporarily unavailable."
		switch {
		case errors.Is(err, model.ErrBillingModeRevisionConflict):
			status, message = http.StatusConflict, model.ErrBillingModeRevisionConflict.Error()
		case errors.Is(err, model.ErrBillingModeClusterNotReady):
			status, message = http.StatusConflict, model.ErrBillingModeClusterNotReady.Error()
		case errors.Is(err, model.ErrBillingModeUnavailable):
			message = model.ErrBillingModeUnavailable.Error()
		case errors.Is(err, model.ErrBillingModeControlInvalid):
			status, message = http.StatusBadRequest, model.ErrBillingModeControlInvalid.Error()
		}
		common.ApiErrorStatus(c, status, common.NewMessage(message))
		return
	}
	common.ApiSuccessT(c, "Billing mode change requested.", control)
}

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
	// Null when unknown: a failed read must not look like an empty queue.
	var failed *model.SpeedBillingFailures
	failedCtx, failedCancel := context.WithTimeout(c.Request.Context(), time.Second)
	defer failedCancel()
	if counts, err := model.CountFailedSpeedBilling(failedCtx); err == nil {
		failed = &counts
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"failed": failed, "node_name": common.NodeName, "sampled_at": time.Now().Unix(),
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

// ReplayFailedSpeedBilling requeues failed charges in bulk after an outage. A
// call handles a bounded number; the caller repeats it while some remain.
func ReplayFailedSpeedBilling(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	result, err := model.ReplayFailedSpeedBilling(ctx, 1000)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, result)
}
