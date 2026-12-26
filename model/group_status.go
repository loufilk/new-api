package model

import (
	"context"
	"maps"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GroupStatusScope is built by the server, never from a group name supplied
// by a visitor. Published lines are restricted to the named model and may
// not reveal measurements from before health publication.
type GroupStatusScope struct {
	FirstConfiguredAt   int64
	HistoryKnown        bool
	RepresentativeModel string
	ObservedSince       int64
}

type GroupStatusResult struct {
	Available        bool
	MetricsAvailable bool
	Rows             []GroupHealthCounters
}

func QueryGroupStatuses(ctx context.Context, scopes map[string]GroupStatusScope, start, end int64, metrics bool) (map[string]*GroupStatusResult, error) {
	results := make(map[string]*GroupStatusResult, len(scopes))
	if len(scopes) == 0 {
		return results, nil
	}
	bounded, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	db := DB.WithContext(bounded)
	names := slices.Sorted(maps.Keys(scopes))
	var enabled []string
	nameCol := db.Statement.Quote(clause.Column{Table: "abilities", Name: "group"})
	if err := liveChannelAbilities().WithContext(bounded).Distinct(nameCol).Where(nameCol+" IN ?", names).Pluck(nameCol, &enabled).Error; err != nil {
		return nil, err
	}
	for _, name := range names {
		results[name] = &GroupStatusResult{}
	}
	for _, name := range enabled {
		if row := results[name]; row != nil {
			row.Available = true
		}
	}
	if !metrics {
		return results, nil
	}
	aliases, err := loadGroupRenameAliasesTx(db)
	if err != nil {
		return results, nil
	}
	windows := map[string]int64{}
	for name, scope := range scopes {
		if !scope.HistoryKnown || scope.FirstConfiguredAt > end {
			continue
		}
		rename, known := groupHealthLineage(db, aliases, name)
		if !known || rename > end {
			continue
		}
		since := start
		if changed := max(rename, scope.FirstConfiguredAt); changed > 0 {
			hour := changed - changed%3600
			var prior struct{ ID int }
			prev := db.Model(&PerfMetric{}).Select("id").Where(clause.Eq{Column: clause.Column{Name: "group"}, Value: name}).Where("bucket_ts < ? AND request_count > 0", hour).Limit(1).Find(&prior)
			if prev.Error != nil || prev.RowsAffected > 0 {
				continue
			}
			since = max(since, hour+3600)
		}
		if scope.ObservedSince > 0 {
			since = max(since, (scope.ObservedSince+3599)/3600*3600)
		}
		windows[name] = since
	}
	if len(windows) == 0 {
		return results, nil
	}
	groups := slices.Sorted(maps.Keys(windows))
	if !readStatusBuckets(db, groups, scopes, windows, results, start, end) {
		// Narrow the failed query only on error, under the original overall
		// deadline. Never turn a missing measurement into a failed channel.
		for _, name := range groups {
			if bounded.Err() != nil {
				break
			}
			readStatusBuckets(db, []string{name}, scopes, windows, results, start, end)
		}
	}
	return results, nil
}

func readStatusBuckets(db *gorm.DB, groups []string, scopes map[string]GroupStatusScope, windows map[string]int64, results map[string]*GroupStatusResult, start, end int64) bool {
	const hour = "(bucket_ts - (bucket_ts % 3600))"
	col := db.Statement.Quote(clause.Column{Name: "group"})
	query := db.Model(&PerfMetric{}).Where("bucket_ts >= ? AND bucket_ts <= ? AND request_count > 0", start, end)
	public := scopes[groups[0]].RepresentativeModel != ""
	if public {
		pairs := make([][]any, 0, len(groups))
		for _, group := range groups {
			pairs = append(pairs, []any{scopes[group].RepresentativeModel, group})
		}
		query = query.Where("(model_name, "+col+") IN ?", pairs)
	} else {
		query = query.Where(col+" IN ?", groups)
	}
	var rows []struct {
		Group               string
		GroupHealthCounters `gorm:"embedded"`
	}
	err := query.Select(col + ", " + hour + " AS bucket_ts, SUM(request_count) AS request_count, SUM(success_count) AS success_count, SUM(ttft_sum_ms) AS ttft_sum_ms, SUM(ttft_count) AS ttft_count, SUM(cache_sample_count) AS cache_sample_count, SUM(cache_hit_count) AS cache_hit_count").Group(col + ", " + hour).Order("bucket_ts ASC").Scan(&rows).Error
	if err != nil {
		return false
	}
	for _, name := range groups {
		results[name].MetricsAvailable = true
	}
	for _, r := range rows {
		if since, ok := windows[r.Group]; !ok || r.BucketTs < since {
			continue
		}
		result := results[r.Group]
		result.Rows = append(result.Rows, r.GroupHealthCounters)
	}
	return true
}
