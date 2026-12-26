package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

func usablePerfMetricGroups(c *gin.Context) ([]string, bool) {
	_, previouslyAdmitted := c.Get(model.GroupConfigVersionContextKey)
	guard, ok := beginPublicGroupConfigRead(c)
	if !ok {
		return nil, false
	}
	defer guard.Close()
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	userID := c.GetInt("id")
	if !previouslyAdmitted && userID > 0 {
		// Optional authentication may have read identity before a remote rename.
		user, err := model.GetUserCache(userID)
		if err != nil {
			groupConfigReadFailure(c)
			return nil, false
		}
		userGroup = user.Group
	}
	usableGroups, err := service.GetUserUsableGroupsForUser(c.Request.Context(), userID, userGroup)
	if err != nil {
		groupConfigReadFailure(c)
		return nil, false
	}
	// A non-nil empty list restricts the metrics query to zero groups.
	groups := make([]string, 0, len(usableGroups))
	for group := range usableGroups {
		if group == "auto" || ratio_setting.ContainsGroupRatio(group) {
			groups = append(groups, group)
		}
	}
	return groups, finishControllerGroupConfigRead(c, guard)
}

func GetPerfMetricsSummary(c *gin.Context) {
	if groups, ok := usablePerfMetricGroups(c); ok {
		getPerfMetricsSummary(c, groups, true)
	}
}

func GetDashboardPerfMetricsSummary(c *gin.Context) {
	getPerfMetricsSummary(c, append(lo.Keys(ratio_setting.GetGroupRatioCopy()), "auto"), false)
}

func getPerfMetricsSummary(c *gin.Context, groups []string, verifyGroupScope bool) {
	hours := 24
	if rawHours := c.Query("hours"); rawHours != "" {
		if parsed, err := strconv.Atoi(rawHours); err == nil {
			hours = parsed
		}
	}

	recentModels := c.QueryArray("recent_model")
	if len(recentModels) > perfmetrics.MaxRecentModels {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	result, err := perfmetrics.QuerySummaryAll(hours, groups, recentModels...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	if verifyGroupScope {
		if !metricGroupScopeStillCurrent(c) {
			return
		}
		common.ApiSuccess(c, pricingSummary(result))
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    result,
	})
}

func GetPerfMetrics(c *gin.Context) {
	modelName := c.Query("model")
	if modelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "model is required",
		})
		return
	}

	hours := 24
	if rawHours := c.Query("hours"); rawHours != "" {
		if parsed, err := strconv.Atoi(rawHours); err == nil {
			hours = parsed
		}
	}

	groups, ok := usablePerfMetricGroups(c)
	if !ok {
		return
	}
	result, err := perfmetrics.Query(perfmetrics.QueryParams{
		Model:         modelName,
		Group:         c.Query("group"),
		Hours:         hours,
		AllowedGroups: groups,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	if !metricGroupScopeStillCurrent(c) {
		return
	}
	groupsView := make([]gin.H, 0, len(result.Groups))
	for _, g := range result.Groups {
		row := pricingMeasurement(g.Summary)
		row["group"] = g.Group
		row["series"] = pricingSeries(g.Series)
		groupsView = append(groupsView, row)
	}
	common.ApiSuccess(c, gin.H{"model_name": result.ModelName, "series_schema": result.SeriesSchema,
		"summary": pricingTotal(result.Summary), "series": pricingSeries(result.Series), "window_start": result.WindowStart, "window_end": result.WindowEnd, "groups": groupsView})
}

// Do not hold the policy lock across a potentially slow metrics query. Before
// emitting its rows, check that the groups used for the query are still current.
func metricGroupScopeStillCurrent(c *gin.Context) bool {
	guard, ok := beginControllerGroupConfigRead(c)
	if ok {
		guard.Close()
	}
	return ok
}

// Keep administrative and internal routing rates intact. Marketplace users
// receive no exact counts, including for the per-model sparkline.
func pricingMeasurement(s perfmetrics.Summary) gin.H {
	var rate *float64
	if s.Samples >= publicHealthMinSamples {
		rate = &s.SuccessRate
	}
	return gin.H{"sample": sampleLevel(s.Samples), "success_rate": rate, "has_ttft": s.HasTtft, "has_latency": s.HasLatency, "has_tps": s.HasTps, "avg_ttft_ms": s.AvgTtftMs, "avg_latency_ms": s.AvgLatencyMs, "avg_tps": s.AvgTps}
}

func pricingTotal(s *perfmetrics.Summary) gin.H {
	if s == nil {
		return nil
	}
	return pricingMeasurement(*s)
}

func pricingSeries(series []perfmetrics.BucketPoint) []gin.H {
	points := make([]gin.H, 0, len(series))
	for _, point := range series {
		view := pricingMeasurement(point.Summary)
		view["ts"] = point.Ts
		points = append(points, view)
	}
	return points
}

func pricingSuccessSeries(series []perfmetrics.SuccessRatePoint) []gin.H {
	points := make([]gin.H, 0, len(series))
	for _, point := range series {
		var rate *float64
		if point.Samples >= publicHealthMinSamples {
			rate = &point.SuccessRate
		}
		points = append(points, gin.H{"ts": point.Ts, "success_rate": rate, "sample": sampleLevel(point.Samples)})
	}
	return points
}

func pricingSummary(result perfmetrics.SummaryAllResult) gin.H {
	models := make([]gin.H, 0, len(result.Models))
	for _, m := range result.Models {
		view := pricingMeasurement(m.Summary)
		view["model_name"] = m.ModelName
		if len(m.RecentSuccessSeries) > 0 {
			view["recent_success_series"] = pricingSuccessSeries(m.RecentSuccessSeries)
		}
		models = append(models, view)
	}
	response := gin.H{"summary": pricingTotal(result.Summary), "models": models, "window_start": result.WindowStart, "window_end": result.WindowEnd}
	if len(result.RecentSuccessSeries) > 0 {
		recent := make(map[string][]gin.H, len(result.RecentSuccessSeries))
		for name, series := range result.RecentSuccessSeries {
			recent[name] = pricingSuccessSeries(series)
		}
		response["recent_success_series"] = recent
	}
	return response
}
