package model

import (
	"context"
	"math"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

type speedUsageSchemaEntry struct {
	available bool
	expires   time.Time
}

var speedUsageSchema = struct {
	sync.Mutex
	entries map[*gorm.DB]speedUsageSchemaEntry
}{entries: make(map[*gorm.DB]speedUsageSchemaEntry)}

func InvalidateSpeedBillingUsageSchemaCache(db *gorm.DB) {
	speedUsageSchema.Lock()
	delete(speedUsageSchema.entries, db)
	speedUsageSchema.Unlock()
}

// Schema availability follows the database, not the new-request billing mode:
// strict gateways must still show previously committed speed accounting.
func SpeedBillingUsageAvailable(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	db := DB
	if db == nil {
		return false, nil
	}
	speedUsageSchema.Lock()
	cached, ok := speedUsageSchema.entries[db]
	speedUsageSchema.Unlock()
	if ok && time.Now().Before(cached.expires) {
		return cached.available, nil
	}
	var exists bool
	var err error
	switch db.Dialector.Name() {
	case "postgres":
		err = db.WithContext(ctx).Raw("SELECT to_regclass(?) IS NOT NULL", "speed_billing_usage_buckets").Scan(&exists).Error
	case "mysql":
		err = db.WithContext(ctx).Raw("SELECT COUNT(*) > 0 FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?", "speed_billing_usage_buckets").Scan(&exists).Error
	case "sqlite":
		err = db.WithContext(ctx).Raw("SELECT COUNT(*) > 0 FROM sqlite_master WHERE type = 'table' AND name = ?", "speed_billing_usage_buckets").Scan(&exists).Error
	default:
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	ttl := 30 * time.Second
	if !exists {
		ttl = 2 * time.Second
	}
	speedUsageSchema.Lock()
	if len(speedUsageSchema.entries) >= 128 {
		speedUsageSchema.entries = make(map[*gorm.DB]speedUsageSchemaEntry)
	}
	speedUsageSchema.entries[db] = speedUsageSchemaEntry{available: exists, expires: time.Now().Add(ttl)}
	speedUsageSchema.Unlock()
	return exists, nil
}

func speedUsageDetails(query *gorm.DB, alias string) *gorm.DB {
	return query.Where("(" + alias + ".token_id <> 0 OR " + alias + ".channel_id <> 0 OR " + alias + ".model_name <> '' OR " + alias + ".use_group <> '' OR " + alias + ".node_name <> '')")
}

// Historical hourly quota_data and current 15-minute accounting buckets are
// disjoint producers. Only detail buckets enter the projection; the worker also
// writes an all-zero dimension total which must never be added a second time.
func quotaDataReadTable(ctx context.Context) *gorm.DB {
	legacy := DB.WithContext(ctx).Table("quota_data")
	available, err := SpeedBillingUsageAvailable(ctx)
	if err != nil {
		legacy.AddError(err)
		return legacy
	}
	if !available {
		return legacy
	}
	columns := "user_id, username, model_name, created_at, use_group, token_id, channel_id, node_name, token_used, count, quota, cache_read_tokens, cache_creation_tokens"
	legacy = legacy.Select(columns)
	current := speedUsageDetails(DB.WithContext(ctx).Table("speed_billing_usage_buckets AS b"), "b").
		Joins("LEFT JOIN users AS speed_usage_user ON speed_usage_user.id = b.user_id").
		Select("b.user_id, COALESCE(speed_usage_user.username, '') AS username, b.model_name, b.bucket_at AS created_at, b.use_group, b.token_id, b.channel_id, b.node_name, b.prompt_tokens + b.completion_tokens AS token_used, b.request_count AS count, b.quota, b.cache_read_tokens, b.cache_creation_tokens")
	return DB.WithContext(ctx).Table("(?) AS quota_data", DB.WithContext(ctx).Raw("? UNION ALL ?", legacy, current))
}

type speedUsageTotal struct {
	Quota            int64
	RequestCount     int64
	PromptTokens     int64
	CompletionTokens int64
}

func speedUsageFilter(query *gorm.DB, alias string, filter LogFilter) *gorm.DB {
	if filter.UserId != 0 {
		query = query.Where(alias+".user_id = ?", filter.UserId)
	}
	if filter.Username != "" {
		query = query.Joins("JOIN users AS speed_stat_user ON speed_stat_user.id = "+alias+".user_id").Where("speed_stat_user.username = ?", filter.Username)
	}
	if filter.ModelName != "" {
		query = query.Where(alias+".model_name = ?", filter.ModelName)
	}
	if filter.Channel != 0 {
		query = query.Where(alias+".channel_id = ?", filter.Channel)
	}
	if filter.Group != "" {
		query = query.Where(alias+".use_group = ?", filter.Group)
	}
	return query
}

func sumSpeedUsageReceipts(ctx context.Context, filter LogFilter, start, end int64) (speedUsageTotal, error) {
	var result speedUsageTotal
	query := speedUsageFilter(DB.WithContext(ctx).Table("speed_billing_receipts AS r"), "r", filter)
	if start != 0 {
		query = query.Where("r.created_at >= ?", start)
	}
	if end != 0 {
		query = query.Where("r.created_at <= ?", end)
	}
	err := query.Select("COALESCE(SUM(r.quota), 0) AS quota, COALESCE(SUM(CASE WHEN r.adjustment THEN 0 ELSE 1 END), 0) AS request_count, COALESCE(SUM(r.prompt_tokens), 0) AS prompt_tokens, COALESCE(SUM(r.completion_tokens), 0) AS completion_tokens").Scan(&result).Error
	return result, err
}

// Whole 15-minute intervals use compact buckets. At most two partial intervals
// use their indexed receipts, preserving the log API's exact timestamp bounds.
func sumSpeedUsageQuota(ctx context.Context, filter LogFilter) (int64, error) {
	value, err := sumSpeedUsage(ctx, filter)
	return value.Quota, err
}

func sumSpeedUsage(ctx context.Context, filter LogFilter) (speedUsageTotal, error) {
	// Detail dimensions have a finite retention window. Their permanent
	// receipts retain exact historical answers after old detail buckets retire.
	var archived speedUsageTotal
	if filter.ModelName != "" || filter.Channel != 0 || filter.Group != "" {
		cutoff := time.Now().UTC().AddDate(0, -24, 0).Unix()
		cutoff = ((cutoff + 899) / 900) * 900
		if filter.StartTimestamp < cutoff {
			end := cutoff - 1
			if filter.EndTimestamp != 0 {
				end = min(end, filter.EndTimestamp)
			}
			old, err := sumSpeedUsageReceipts(ctx, filter, filter.StartTimestamp, end)
			if err != nil {
				return speedUsageTotal{}, err
			}
			if filter.EndTimestamp != 0 && filter.EndTimestamp < cutoff {
				return old, nil
			}
			archived, filter.StartTimestamp = old, cutoff
		}
	}
	total, err := sumRetainedSpeedUsage(ctx, filter)
	total.Quota += archived.Quota
	total.RequestCount += archived.RequestCount
	return total, err
}

func sumRetainedSpeedUsage(ctx context.Context, filter LogFilter) (speedUsageTotal, error) {
	start, end := filter.StartTimestamp, filter.EndTimestamp
	if end != 0 && (end < start || end < 0) {
		return speedUsageTotal{}, nil
	}
	fullStart := int64(0)
	if start > 0 {
		if start > math.MaxInt64-899 {
			value, err := sumSpeedUsageReceipts(ctx, filter, start, end)
			return value, err
		}
		fullStart = ((start + 899) / 900) * 900
	}
	fullEnd := int64(0)
	if end != 0 {
		fullEnd = end - end%900
		if end%900 == 899 {
			fullEnd += 900
		}
		if fullEnd <= fullStart {
			value, err := sumSpeedUsageReceipts(ctx, filter, start, end)
			return value, err
		}
	}
	query := DB.WithContext(ctx).Table("speed_billing_usage_buckets AS b")
	if filter.ModelName == "" && filter.Channel == 0 && filter.Group == "" {
		// Account totals survive detail retention. Select one representation.
		query = query.Where("b.token_id = 0 AND b.channel_id = 0 AND b.model_name = '' AND b.use_group = '' AND b.node_name = ''")
	} else {
		query = speedUsageDetails(query, "b")
	}
	query = speedUsageFilter(query, "b", filter)
	if fullStart > 0 {
		query = query.Where("b.bucket_at >= ?", fullStart)
	}
	if fullEnd > 0 {
		query = query.Where("b.bucket_at < ?", fullEnd)
	}
	var total speedUsageTotal
	if err := query.Select("COALESCE(SUM(b.quota), 0) AS quota, COALESCE(SUM(b.request_count),0) AS request_count").Scan(&total).Error; err != nil {
		return speedUsageTotal{}, err
	}
	if start > 0 && start < fullStart {
		edge, err := sumSpeedUsageReceipts(ctx, filter, start, fullStart-1)
		if err != nil {
			return speedUsageTotal{}, err
		}
		total.Quota += edge.Quota
		total.RequestCount += edge.RequestCount
	}
	if end != 0 && fullEnd <= end {
		edge, err := sumSpeedUsageReceipts(ctx, filter, fullEnd, end)
		if err != nil {
			return speedUsageTotal{}, err
		}
		total.Quota += edge.Quota
		total.RequestCount += edge.RequestCount
	}
	return total, nil
}

// Detailed request IDs, upstream IDs, historical token names and wildcard
// searches retain the display-log contract. Exact dimensions use authoritative
// speed accounting plus the historical strict logs, excluding speed displays.
func sumSpeedBillingStatAt(logDB *gorm.DB, filter LogFilter, sampledAt time.Time, ratesOnly bool) (Stat, bool, error) {
	if filter.RequestId != "" || filter.UpstreamRequestId != "" || filter.TokenName != "" || strings.Contains(filter.ModelName, "%") || strings.Contains(filter.Username, "%") {
		return Stat{}, false, nil
	}
	ctx := logDB.Statement.Context
	if ctx == nil {
		ctx = context.Background()
	}
	available, err := SpeedBillingUsageAvailable(ctx)
	if err != nil || !available {
		return Stat{}, err != nil, err
	}
	legacyDB := logDB.Where("(logs.type <> ? OR COALESCE(logs.other, '') NOT LIKE ?)", LogTypeConsume, "%\"accounting_mode\":\"speed_first\"%").Session(&gorm.Session{})
	var legacy Stat
	if ratesOnly {
		legacy, err = sumRecentDisplayLogRateAt(legacyDB, filter, sampledAt)
	} else {
		legacy, err = sumDisplayLogQuotaAt(legacyDB, filter, sampledAt)
	}
	if err != nil {
		return Stat{}, true, err
	}
	if !ratesOnly {
		total, err := sumSpeedUsage(ctx, filter)
		if err != nil {
			return Stat{}, true, err
		}
		legacy.Quota += int(total.Quota)
		if filter.IncludeSelfCounts && filter.UserId > 0 {
			legacy.Requests += total.RequestCount
		}
	}
	recent, err := sumSpeedUsageReceipts(ctx, filter, sampledAt.Add(-time.Minute).Unix(), 0)
	if err != nil {
		return Stat{}, true, err
	}
	legacy.Rpm += int(recent.RequestCount)
	legacy.Tpm += int(recent.PromptTokens + recent.CompletionTokens)
	if err := ctx.Err(); err != nil {
		return Stat{}, true, err
	}
	return legacy, true, nil
}
