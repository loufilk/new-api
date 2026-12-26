package controller

import (
	"errors"
	"maps"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modules/chuanapi/console"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type statusScope struct {
	model.GroupStatusScope
	Name  string
	Label string
}

type groupStatus struct {
	Group            string                `json:"group"`
	Label            string                `json:"label,omitempty"`
	Available        bool                  `json:"available"`
	MetricsAvailable bool                  `json:"metrics_available"`
	Buckets          []channelStatusBucket `json:"buckets"`
	Notice           *model.GroupNotice    `json:"notice"`
	channelStatusMeasurement
}

func GetTokenGroupStatus(c *gin.Context)  { getGroupStatus(c, false) }
func GetPublicGroupStatus(c *gin.Context) { getGroupStatus(c, true) }

func groupStatusScopes(c *gin.Context, public bool, now int64) (map[string]statusScope, bool) {
	ctx := c.Request.Context()
	result := make(map[string]statusScope)
	if public {
		lines, err := console.PublishedLines(ctx)
		if err != nil {
			groupConfigReadFailure(c)
			return nil, false
		}
		for _, line := range healthEligibleLines(lines, now) {
			result[line.Group] = statusScope{Name: line.ID, Label: line.Label, GroupStatusScope: model.GroupStatusScope{HistoryKnown: true, RepresentativeModel: line.RepresentativeModel, ObservedSince: line.ObservedSince}}
		}
		return result, true
	}
	id := c.GetInt("id")
	if id <= 0 {
		common.ApiErrorStatus(c, http.StatusUnauthorized, common.NewMessage("Unauthorized"))
		return nil, false
	}
	guard, ok := beginControllerGroupConfigRead(c)
	if !ok {
		return nil, false
	}
	defer guard.Close()
	user, err := model.ReadGroupHealthUser(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && user.Status != common.UserStatusEnabled {
		common.ApiErrorStatus(c, http.StatusUnauthorized, common.NewMessage("Unauthorized"))
		return nil, false
	}
	if err != nil {
		groupConfigReadFailure(c)
		return nil, false
	}
	groups, err := service.GetUserUsableGroupsForUser(ctx, id, user.Group)
	if err != nil {
		groupConfigReadFailure(c)
		return nil, false
	}
	for name := range groups {
		if name == "" || name == "auto" || name == "all" {
			continue
		}
		err := service.ValidateTokenGroupForUser(ctx, id, user.Group, name)
		if errors.Is(err, service.ErrTokenGroupForbidden) || errors.Is(err, service.ErrTokenGroupDeprecated) {
			continue
		}
		if err != nil {
			groupConfigReadFailure(c)
			return nil, false
		}
		first, known := model.GroupHealthFirstConfiguredAt(guard.Version, name)
		result[name] = statusScope{Name: name, GroupStatusScope: model.GroupStatusScope{FirstConfiguredAt: first, HistoryKnown: known}}
	}
	return result, finishControllerGroupConfigRead(c, guard)
}

func getGroupStatus(c *gin.Context, public bool) {
	c.Header("Cache-Control", "private, no-store")
	now := time.Now().UTC()
	scopes, ok := groupStatusScopes(c, public, now.Unix())
	if !ok {
		return
	}
	start := now.Truncate(time.Hour).Add(-(perfmetrics.TokenGroupHistoryBuckets - 1) * time.Hour).Unix()
	query := make(map[string]model.GroupStatusScope, len(scopes))
	for name, scope := range scopes {
		query[name] = scope.GroupStatusScope
	}
	settings := perf_metrics_setting.GetSetting()
	end := now.Unix()
	if public {
		end = now.Add(-time.Duration(min(max(1, settings.FlushInterval), 59))*time.Minute).Truncate(time.Hour).Unix() - 1
		start = end + 1 - perfmetrics.TokenGroupHistoryBuckets*3600
	}
	rows, err := model.QueryGroupStatuses(c.Request.Context(), query, start, end, settings.Enabled)
	if err != nil {
		groupConfigReadFailure(c)
		return
	}
	notices, err := model.ActiveGroupNotices(c.Request.Context())
	if err != nil {
		groupConfigReadFailure(c)
		return
	}
	current, ok := groupStatusScopes(c, public, now.Unix())
	if !ok {
		return
	}
	groups := make([]groupStatus, 0, len(scopes))
	for _, name := range slices.Sorted(maps.Keys(scopes)) {
		scope := scopes[name]
		if verified, ok := current[name]; !ok || verified != scope {
			continue
		}
		data := rows[name]
		item := groupStatus{Group: scope.Name, Label: scope.Label, Available: data.Available, MetricsAvailable: data.MetricsAvailable, Buckets: make([]channelStatusBucket, perfmetrics.TokenGroupHistoryBuckets)}
		if notice, exists := notices[name]; exists && (notice.EndsAt == 0 || notice.EndsAt > common.GetTimestamp()) {
			notice.SuggestGroup = current[notice.SuggestGroup].Name
			item.Notice = &notice
		}
		for i := range item.Buckets {
			item.Buckets[i].BucketStart = start + int64(i)*3600
			item.Buckets[i].Sample = "none"
		}
		var total model.GroupHealthCounters
		for _, r := range data.Rows {
			index := (r.BucketTs - start) / 3600
			if !data.MetricsAvailable || r.BucketTs < start || index >= int64(len(item.Buckets)) {
				continue
			}
			item.Buckets[index].channelStatusMeasurement = sampledHealth(r)
			total.Add(r)
		}
		item.channelStatusMeasurement = sampledHealth(total)
		groups = append(groups, item)
	}
	common.ApiSuccess(c, gin.H{"observed_at": now.Unix(), "bucket_seconds": perfmetrics.TokenGroupHistoryBucketSeconds, "groups": groups})
}

func sampleLevel(n int64) string {
	if n <= 0 {
		return "none"
	}
	if n < publicHealthMinSamples {
		return "low"
	}
	return "enough"
}

func sampledHealth(row model.GroupHealthCounters) channelStatusMeasurement {
	out := channelStatusMeasurement{Sample: sampleLevel(row.RequestCount)}
	if out.Sample != "enough" || row.SuccessCount < 0 || row.SuccessCount > row.RequestCount {
		return out
	}
	out.SuccessRate = common.GetPointer(math.Round(float64(row.SuccessCount)*10000/float64(row.RequestCount)) / 100)
	if row.TtftCount >= publicHealthMinSamples && row.TtftCount <= row.RequestCount && row.TtftSumMs >= 0 {
		out.AverageTtftMs = common.GetPointer(math.Round(float64(row.TtftSumMs)*100/float64(row.TtftCount)) / 100)
	}
	if row.CacheSampleCount >= publicHealthMinSamples && row.CacheSampleCount <= row.SuccessCount && row.CacheHitCount >= 0 && row.CacheHitCount <= row.CacheSampleCount {
		out.CacheHitRate = common.GetPointer(math.Round(float64(row.CacheHitCount)*10000/float64(row.CacheSampleCount)) / 100)
	}
	return out
}
