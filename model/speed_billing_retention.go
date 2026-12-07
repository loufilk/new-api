package model

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// PruneSpeedBillingDetailBuckets removes one bounded batch older than 24 UTC
// calendar months. Undimensioned user totals and durable request receipts are
// permanent. This is indexed DELETE retention, not partition replacement.
func PruneSpeedBillingDetailBuckets(ctx context.Context, now time.Time, limit int) (int64, error) {
	if DB == nil {
		return 0, ErrSpeedBillingUnavailable
	}
	limit = min(max(limit, 1), 5000)
	cutoff := now.UTC().AddDate(0, -24, 0).Unix()
	var rows []SpeedBillingUsageBucket
	err := DB.WithContext(ctx).Select("user_id", "bucket_at", "token_id", "channel_id", "model_name", "use_group", "node_name").
		Where("bucket_at < ? AND (token_id <> 0 OR channel_id <> 0 OR model_name <> '' OR use_group <> '' OR node_name <> '')", cutoff).
		Order("bucket_at").Limit(limit).Find(&rows).Error
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	result := DB.WithContext(ctx).Delete(&rows)
	return result.RowsAffected, result.Error
}

func (r *speedBillingRuntime) runRetention(ctx context.Context) {
	ticker := time.NewTicker(r.config.RetentionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			cycle, cancel := context.WithTimeout(ctx, 30*time.Second)
			for range r.config.RetentionBatches {
				n, err := PruneSpeedBillingDetailBuckets(cycle, now, r.config.RetentionBatchSize)
				if err != nil {
					if ctx.Err() == nil {
						common.SysError("speed billing detail retention deferred: " + common.MaskSensitiveLogInfo(err.Error()))
					}
					break
				}
				if n < int64(r.config.RetentionBatchSize) {
					break
				}
			}
			cancel()
		}
	}
}
