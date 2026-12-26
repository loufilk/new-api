package controller

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/gin-gonic/gin"
)

func GetChannelFailures(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	hours, err := strconv.Atoi(c.DefaultQuery("hours", "24"))
	if err != nil || hours < 1 || hours > 7*24 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	end := time.Now().Unix()
	// Include the current partial half-hour. Never silently include a bucket
	// beginning before the requested window.
	start := (end - int64(hours)*3600 + 1799) / 1800 * 1800
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	data, err := model.ChannelFailures(ctx, start, end)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusServiceUnavailable, common.NewMessage("Failed to query statistics"))
		return
	}
	common.ApiSuccess(c, gin.H{"hours": hours, "window_start": start, "observed_at": end, "bucket_seconds": 1800, "metrics_available": perf_metrics_setting.GetSetting().Enabled, "channels": data})
}
