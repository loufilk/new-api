package model

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
)

// SpeedBillingFailures counts charges that stopped retrying on their own.
type SpeedBillingFailures struct {
	DeadLetters int64 `json:"dead_letters"`
	InboxReview int64 `json:"inbox_review"`
	Total       int64 `json:"total"`
}

type SpeedBillingReplayResult struct {
	Replayed  int64 `json:"replayed"`
	Skipped   int64 `json:"skipped"`
	Remaining int64 `json:"remaining"`
}

func speedInboxInstalled(ctx context.Context) (bool, error) {
	if DB == nil || DB.Dialector.Name() != "postgres" {
		return false, nil
	}
	var installed bool
	err := DB.WithContext(ctx).Raw("SELECT to_regclass('speed_billing_inbox') IS NOT NULL").Scan(&installed).Error
	return installed, err
}

// CountFailedSpeedBilling covers both transports. A deployment that moved to
// the PostgreSQL inbox may still hold dead letters from its Redis stream.
func CountFailedSpeedBilling(ctx context.Context) (SpeedBillingFailures, error) {
	var failures SpeedBillingFailures
	if common.RedisEnabled && common.RDB != nil {
		length, err := common.RDB.XLen(ctx, common.SpeedBillingConfigSnapshot().Stream+":dead").Result()
		if err != nil {
			return failures, err
		}
		failures.DeadLetters = length
	}
	installed, err := speedInboxInstalled(ctx)
	if err != nil {
		return failures, err
	}
	if installed {
		if err := DB.WithContext(ctx).Table("speed_billing_inbox").Where("state = 'review'").Count(&failures.InboxReview).Error; err != nil {
			return failures, err
		}
	}
	failures.Total = failures.DeadLetters + failures.InboxReview
	return failures, nil
}

// ReplayFailedSpeedBilling queues up to limit failed charges again, oldest
// first. Every event keeps its original ID, so the permanent receipt rejects a
// second charge whatever happens between queueing and removal.
func ReplayFailedSpeedBilling(ctx context.Context, limit int64) (SpeedBillingReplayResult, error) {
	var result SpeedBillingReplayResult
	limit = min(max(limit, 1), 1000)
	if common.RedisEnabled && common.RDB != nil {
		if err := replayDeadLetters(ctx, limit, &result); err != nil {
			return result, err
		}
	}
	installed, err := speedInboxInstalled(ctx)
	if err != nil {
		return result, err
	}
	if left := limit - result.Replayed; installed && left > 0 {
		update := DB.WithContext(ctx).Exec(`UPDATE speed_billing_inbox SET state='pending',attempts=0,due=now(),lease=''
WHERE state='review' AND event_id IN (SELECT event_id FROM speed_billing_inbox WHERE state='review' ORDER BY seq LIMIT ? FOR UPDATE SKIP LOCKED)`, left)
		if update.Error != nil {
			return result, update.Error
		}
		result.Replayed += update.RowsAffected
	}
	failures, err := CountFailedSpeedBilling(ctx)
	if err != nil {
		return result, err
	}
	result.Remaining = failures.Total
	return result, nil
}

// Replay transfers previously admitted work, so it may temporarily take the
// main stream over its admission limit. Never trim another charge to make
// room. Check the validated source again under the same script as the move:
// concurrent replays must not duplicate it and a failed XADD must stop XDEL.
var speedBillingReplay = redis.NewScript(`
local entry = redis.call('XRANGE', KEYS[1], ARGV[1], ARGV[1], 'COUNT', 1)[1]
if not entry then return 0 end
local fields = entry[2]
for i = 1, #fields, 2 do
  if fields[i] == 'event' and fields[i+1] == ARGV[2] then
    redis.call('XADD', KEYS[2], '*', 'event', ARGV[2])
    return redis.call('XDEL', KEYS[1], ARGV[1])
  end
end
return 0`)

func moveSpeedBillingDeadLetter(ctx context.Context, stream, id, payload string) (bool, error) {
	moved, err := speedBillingReplay.Run(ctx, common.RDB, []string{stream + ":dead", stream}, id, payload).Int64()
	return moved == 1, err
}

func replayDeadLetters(ctx context.Context, limit int64, result *SpeedBillingReplayResult) error {
	cfg := common.SpeedBillingConfigSnapshot()
	dead, cursor := cfg.Stream+":dead", "-"
	// A failed retry gets a new stream ID. Do not follow the moving tail or
	// spend the rest of this replay on the same event again.
	tail, err := common.RDB.XRevRangeN(ctx, dead, "+", "-", 1).Result()
	if err != nil || len(tail) == 0 {
		return err
	}
	lastID := tail[0].ID
	for result.Replayed < limit {
		messages, err := common.RDB.XRangeN(ctx, dead, cursor, lastID, min(limit-result.Replayed, 200)).Result()
		if err != nil {
			return err
		}
		if len(messages) == 0 {
			return nil
		}
		for _, message := range messages {
			cursor = "(" + message.ID
			payload, ok := message.Values["event"].(string)
			var event SpeedBillingEvent
			if !ok || common.UnmarshalJsonStr(payload, &event) != nil || event.normalize() != nil {
				// Unreadable payloads stay for manual inspection.
				result.Skipped++
				continue
			}
			moved, err := moveSpeedBillingDeadLetter(ctx, cfg.Stream, message.ID, payload)
			if err != nil {
				return err
			}
			if moved {
				result.Replayed++
			}
		}
	}
	return nil
}

// speedBillingDatabaseReachable separates an outage from a bad event. Only the
// latter may consume an event's retry budget.
func speedBillingDatabaseReachable() bool {
	if DB == nil {
		return false
	}
	pool, err := DB.DB()
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), min(2*time.Second, common.SpeedBillingConfigSnapshot().DBTimeout))
	defer cancel()
	return pool.PingContext(ctx) == nil
}
