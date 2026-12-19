package middleware

import (
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

// SystemPerformanceCheck 检查系统性能中间件
func SystemPerformanceCheck() gin.HandlerFunc {
	return func(c *gin.Context) {
		err := checkSystemPerformance()
		if err == nil {
			c.Next()
			return
		}
		// 过载判定来自连续采样，至少要等下一次采样才会恢复。
		c.Header("Retry-After", "5")
		// 仅检查 Relay 接口 (/v1, /v1beta 等)
		// 这里简单判断路径前缀，可以根据实际路由调整
		if strings.HasPrefix(c.Request.URL.Path, "/v1/messages") {
			c.JSON(err.StatusCode, gin.H{
				"error": err.ToClaudeError(),
			})
		} else {
			c.JSON(err.StatusCode, gin.H{
				"error": err.ToOpenAIError(),
			})
		}
		c.Abort()
	}
}

// checkSystemPerformance 检查系统性能是否超过阈值
func checkSystemPerformance() *types.NewAPIError {
	// 过载标记在采样侧完成：CPU / 内存按容器 cgroup 配额计算，并要求连续多次
	// 超阈值；判定时再按当前阈值复核，并忽略过期采样。
	overload := common.CheckSystemOverload(common.GetSystemStatus(), common.GetPerformanceMonitorConfig(), time.Now())
	if overload == nil {
		return nil
	}
	return types.NewErrorWithStatusCode(overload, types.ErrorCode(overload.Code), http.StatusServiceUnavailable)
}
