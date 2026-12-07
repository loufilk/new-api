package model

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/redis/go-redis/v9"
)

// An expiry index and aggregate counters keep a hot account's reservation O(1)
// except when expired holds are removed; active streams are never scanned.
var speedBillingReserveScript = redis.NewScript(`
local now, ttl = tonumber(ARGV[1]), tonumber(ARGV[2])
local request, amount, pool, token = ARGV[3], tonumber(ARGV[4]), ARGV[5], ARGV[6]
local function remove(id)
  local record = redis.call('HGET', KEYS[1], id)
  if record then
    local old, p, t = string.match(record, '^(%d+)|([^|]+)|(%d+)$')
    if old then
      redis.call('HINCRBY', KEYS[3], p, -tonumber(old))
      if t ~= '0' then redis.call('HINCRBY', KEYS[3], 'token:' .. t, -tonumber(old)) end
    end
    redis.call('HDEL', KEYS[1], id)
  end
  redis.call('ZREM', KEYS[2], id)
end
for _, id in ipairs(redis.call('ZRANGEBYSCORE', KEYS[2], '-inf', now)) do remove(id) end
local old = 0
local record = redis.call('HGET', KEYS[1], request)
if record then
  local a, p, t = string.match(record, '^(%d+)|([^|]+)|(%d+)$')
  if not a or p ~= pool or t ~= token then return -3 end
  old = tonumber(a)
end
amount = math.max(amount, old)
local increase = amount - old
local held = tonumber(redis.call('HGET', KEYS[3], pool) or '0')
if tonumber(ARGV[7]) - held < increase then return -1 end
if ARGV[8] ~= '1' and token ~= '0' then
  local tokenheld = tonumber(redis.call('HGET', KEYS[3], 'token:' .. token) or '0')
  if tonumber(ARGV[9]) - tokenheld < increase then return -2 end
end
redis.call('HSET', KEYS[1], request, amount .. '|' .. pool .. '|' .. token)
redis.call('ZADD', KEYS[2], now + ttl, request)
redis.call('HINCRBY', KEYS[3], pool, increase)
if token ~= '0' then redis.call('HINCRBY', KEYS[3], 'token:' .. token, increase) end
for _, key in ipairs(KEYS) do redis.call('PEXPIRE', key, ttl) end
return amount`)

var speedBillingReleaseScript = redis.NewScript(`
for _, request in ipairs(ARGV) do
  local record = redis.call('HGET', KEYS[1], request)
  if record then
    local amount, pool, token = string.match(record, '^(%d+)|([^|]+)|(%d+)$')
    if amount then
      redis.call('HINCRBY', KEYS[3], pool, -tonumber(amount))
      if token ~= '0' then redis.call('HINCRBY', KEYS[3], 'token:' .. token, -tonumber(amount)) end
    end
    redis.call('HDEL', KEYS[1], request)
  end
  redis.call('ZREM', KEYS[2], request)
end
if redis.call('HLEN', KEYS[1]) == 0 then redis.call('DEL', KEYS[1], KEYS[2], KEYS[3]) end
return 1`)

func speedBillingHoldKeys(userID int) []string {
	prefix := fmt.Sprintf("newapi:speed:hold:{user:%d}:", userID)
	return []string{prefix + "amounts", prefix + "expiry", prefix + "totals"}
}

func SpeedBillingReserve(ctx context.Context, req SpeedBillingReserveRequest) (SpeedBillingHold, error) {
	hold := SpeedBillingHold{RequestID: req.RequestID, UserID: req.UserID, TokenID: req.TokenID, Quota: req.Quota, SubscriptionID: req.SubscriptionID}
	if req.UserID <= 0 || req.RequestID == "" || len(req.RequestID) > 64 || req.Quota < 0 || req.Quota > common.MaxQuota ||
		req.TokenID < 0 || req.Balance > common.MaxWalletQuota || req.TokenBalance > common.MaxWalletQuota {
		return hold, errors.New("invalid speed billing reservation")
	}
	if req.Quota == 0 {
		return hold, nil
	}
	if req.Balance <= 0 || req.Quota > req.Balance {
		return hold, ErrSpeedBillingInsufficientBalance
	}
	if !req.TokenUnlimited && req.TokenID != 0 && (req.TokenBalance <= 0 || req.Quota > req.TokenBalance) {
		return hold, ErrSpeedBillingInsufficientToken
	}
	if !common.RedisEnabled || common.RDB == nil {
		speedBillingCounters.holdFailOpen.Add(1)
		return hold, nil
	}
	cfg := common.SpeedBillingConfigSnapshot()
	ctx, cancel := context.WithTimeout(ctx, cfg.RedisTimeout)
	defer cancel()
	pool := "wallet"
	if req.SubscriptionID > 0 {
		pool = "subscription:" + strconv.Itoa(req.SubscriptionID)
	}
	unlimited := 0
	if req.TokenUnlimited {
		unlimited = 1
	}
	quota, err := speedBillingReserveScript.Run(ctx, common.RDB, speedBillingHoldKeys(req.UserID), time.Now().UnixMilli(),
		cfg.HoldTTL.Milliseconds(), req.RequestID, req.Quota, pool, req.TokenID, req.Balance, unlimited, req.TokenBalance).Int()
	if err != nil {
		speedBillingCounters.holdFailOpen.Add(1)
		now := time.Now().Unix()
		last := speedBillingCounters.lastHoldError.Load()
		if now-last >= 5 && speedBillingCounters.lastHoldError.CompareAndSwap(last, now) {
			common.SysError("speed billing reservation degraded: Redis unavailable; using the positive balance snapshot")
		}
		return hold, nil
	}
	switch quota {
	case -1:
		return hold, ErrSpeedBillingInsufficientBalance
	case -2:
		return hold, ErrSpeedBillingInsufficientToken
	case -3:
		return hold, errors.New("speed billing reservation identity changed")
	}
	hold.Quota, hold.Reserved = quota, true
	return hold, nil
}

func SpeedBillingRelease(ctx context.Context, hold SpeedBillingHold) error {
	if hold.UserID <= 0 || hold.RequestID == "" || !common.RedisEnabled || common.RDB == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, common.SpeedBillingConfigSnapshot().RedisTimeout)
	defer cancel()
	return speedBillingReleaseScript.Run(ctx, common.RDB, speedBillingHoldKeys(hold.UserID), hold.RequestID).Err()
}

func releaseSpeedBillingCommittedHolds(userID int, events []SpeedBillingEvent) {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	requests := make([]any, 0, len(events))
	for _, event := range events {
		if event.Hold.UserID == userID && event.Hold.RequestID != "" {
			requests = append(requests, event.Hold.RequestID)
		}
	}
	if len(requests) == 0 {
		return
	}
	// The commit has succeeded. An expired PG/request context must not prevent
	// the independent, bounded release of this whole user's microbatch.
	ctx, cancel := context.WithTimeout(context.Background(), common.SpeedBillingConfigSnapshot().RedisTimeout)
	defer cancel()
	if err := speedBillingReleaseScript.Run(ctx, common.RDB, speedBillingHoldKeys(userID), requests...).Err(); err != nil {
		speedBillingCounters.releaseErrors.Add(int64(len(requests)))
	}
}
