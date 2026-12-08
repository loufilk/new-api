package model

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

// Every responsibility and its counters live in ONE non-expiring hash. A lost
// key is not an empty account: PostgreSQL retains its nonce and the request path
// refuses to recreate it. INFO runs in this same Lua invocation, so a restored
// Redis snapshot or a different primary cannot admit an old generation between
// a background health check and registration.
var billingModeGateScript = redis.NewScript(`
local live = string.match(redis.call('INFO', 'server'), 'run_id:([^\r\n]+)')
local action, run, nonce = ARGV[1], ARGV[2], ARGV[3]
local function result(code, reason)
  return {code, redis.call('HGET', KEYS[1], '_mode') or '',
    redis.call('HGET', KEYS[1], '_generation') or '0',
    redis.call('HGET', KEYS[1], '_requests') or '0',
    redis.call('HGET', KEYS[1], '_pending') or '0',
    redis.call('HGET', KEYS[1], '_unknown') or '0',
    redis.call('HGET', KEYS[1], '_phase') or '', reason or ''}
end
if not live or live ~= run then return result(-1, 'redis_continuity_lost') end
if action == 'initialize' and redis.call('EXISTS', KEYS[1]) == 0 then
  redis.call('HSET', KEYS[1], '_nonce', nonce, '_run', run, '_mode', ARGV[4],
    '_generation', ARGV[5], '_phase', 'active', '_transition', '',
    '_requests', 0, '_pending', 0, '_unknown', 0)
end
if redis.call('EXISTS', KEYS[1]) == 0 then return result(-1, 'gate_state_missing') end
if redis.call('PTTL', KEYS[1]) ~= -1 or redis.call('HGET', KEYS[1], '_nonce') ~= nonce
  or redis.call('HGET', KEYS[1], '_run') ~= run then
  return result(-1, 'gate_identity_changed')
end
local requests = tonumber(redis.call('HGET', KEYS[1], '_requests'))
local pending = tonumber(redis.call('HGET', KEYS[1], '_pending'))
local unknown = tonumber(redis.call('HGET', KEYS[1], '_unknown'))
local mode = redis.call('HGET', KEYS[1], '_mode')
local generation = redis.call('HGET', KEYS[1], '_generation')
local phase = redis.call('HGET', KEYS[1], '_phase')
if not requests or not pending or not unknown or requests < 0 or pending < 0
  or unknown < 0 or unknown > requests or redis.call('HLEN', KEYS[1]) ~= 9 + requests + pending
  or (mode ~= 'strict' and mode ~= 'speed_first') or not tonumber(generation)
  or (phase ~= 'active' and phase ~= 'checking') then
  return result(-1, 'gate_state_corrupt')
end
if action == 'initialize' or action == 'peek' then return result(0) end
if action == 'register' then
  if phase ~= 'active' then return result(1, 'switch_in_progress') end
  local field = 'request:' .. ARGV[4]
  if redis.call('HEXISTS', KEYS[1], field) == 1 then return result(-1, 'request_owner_exists') end
  redis.call('HSET', KEYS[1], field, 'live:' .. ARGV[5])
  redis.call('HINCRBY', KEYS[1], '_requests', 1)
  return result(0)
end
if action == 'release' or action == 'unknown' then
  if mode ~= ARGV[6] or generation ~= ARGV[7] then return result(-1, 'request_generation_changed') end
  local field = 'request:' .. ARGV[4]
  local owner = redis.call('HGET', KEYS[1], field)
  if not owner and action == 'release' then return result(0) end
  if owner == 'unknown:' .. ARGV[5] then return result(2, 'request_outcome_unknown') end
  if owner ~= 'live:' .. ARGV[5] then return result(-1, 'request_owner_changed') end
  if action == 'unknown' then
    redis.call('HSET', KEYS[1], field, 'unknown:' .. ARGV[5])
    redis.call('HINCRBY', KEYS[1], '_unknown', 1)
    return result(2, 'request_outcome_unknown')
  end
  redis.call('HDEL', KEYS[1], field)
  redis.call('HINCRBY', KEYS[1], '_requests', -1)
  return result(0)
end
if action == 'track' or action == 'settled' then
  local field = 'event:' .. ARGV[4]
  local previous = redis.call('HGET', KEYS[1], field)
  if previous and previous ~= ARGV[5] then return result(-1, 'event_identity_changed') end
  if action == 'track' then
    if phase ~= 'active' then return result(1, 'switch_in_progress') end
    if not previous then
      redis.call('HSET', KEYS[1], field, ARGV[5])
      redis.call('HINCRBY', KEYS[1], '_pending', 1)
    end
  elseif previous then
    redis.call('HDEL', KEYS[1], field)
    redis.call('HINCRBY', KEYS[1], '_pending', -1)
  end
  return result(0)
end
if action == 'prepare' then
  if mode ~= ARGV[4] or generation ~= ARGV[5] then return result(-1, 'gate_generation_changed') end
  if unknown > 0 then return result(2, 'request_outcome_unknown') end
  if requests > 0 then return result(2, 'active_requests') end
  if pending > 0 then return result(2, 'speed_settlement_pending') end
  redis.call('HSET', KEYS[1], '_phase', 'checking', '_transition', ARGV[6])
  return result(0)
end
if action == 'resume' then
  if mode ~= ARGV[4] or generation ~= ARGV[5] then return result(-1, 'gate_generation_changed') end
  if phase == 'active' then return result(0) end
  if redis.call('HGET', KEYS[1], '_transition') ~= ARGV[6] then return result(-1, 'transition_owner_changed') end
  redis.call('HSET', KEYS[1], '_phase', 'active', '_transition', '')
  return result(0)
end
if action == 'publish' then
  if mode == ARGV[4] and generation == ARGV[5] and phase == 'active' then return result(0) end
  if phase ~= 'checking' or tonumber(generation) + 1 ~= tonumber(ARGV[5])
    or redis.call('HGET', KEYS[1], '_transition') ~= ARGV[6]
    or requests ~= 0 or pending ~= 0 then return result(-1, 'transition_owner_changed') end
  redis.call('HSET', KEYS[1], '_mode', ARGV[4], '_generation', ARGV[5], '_phase', 'active', '_transition', '')
  return result(0)
end
return result(-1, 'gate_operation_invalid')`)

// The qualification probe uses the same command permissions as every warm
// admission. ACLs/proxies that forbid INFO inside Lua fail before traffic starts.
var billingModeRedisRunScript = redis.NewScript(`
local run = string.match(redis.call('INFO', 'server'), 'run_id:([^\r\n]+)')
if not run then return redis.error_reply('billing mode Redis identity unavailable') end
return run`)

type billingModeRedisState struct {
	Code       int64
	Mode       string
	Generation int64
	Requests   int64
	Pending    int64
	Unknown    int64
	Phase      string
	Reason     string
}

func (r *billingModeGateRuntime) key(userID int) string {
	return fmt.Sprintf("newapi:billing:mode:{%s:user:%d}", r.namespace, userID)
}

func (r *billingModeGateRuntime) operate(ctx context.Context, account BillingModeAccount, action string, args ...any) (billingModeRedisState, error) {
	arguments := []any{action, r.runID, account.GateNonce}
	arguments = append(arguments, args...)
	values, err := billingModeGateScript.Run(ctx, r.redis, []string{r.key(account.UserID)}, arguments...).Slice()
	if err != nil {
		return billingModeRedisState{}, fmt.Errorf("%w: redis_unavailable", ErrBillingModeGateUnavailable)
	}
	if len(values) != 8 {
		return billingModeRedisState{}, fmt.Errorf("%w: gate_reply_invalid", ErrBillingModeGateUnavailable)
	}
	var state billingModeRedisState
	for index, destination := range map[int]*int64{0: &state.Code, 2: &state.Generation, 3: &state.Requests, 4: &state.Pending, 5: &state.Unknown} {
		value, err := strconv.ParseInt(fmt.Sprint(values[index]), 10, 64)
		if err != nil {
			return billingModeRedisState{}, fmt.Errorf("%w: gate_reply_invalid", ErrBillingModeGateUnavailable)
		}
		*destination = value
	}
	state.Mode, state.Phase, state.Reason = fmt.Sprint(values[1]), fmt.Sprint(values[6]), fmt.Sprint(values[7])
	if state.Code < 0 {
		return state, fmt.Errorf("%w: %s", ErrBillingModeGateUnavailable, state.Reason)
	}
	return state, nil
}

func billingModeRedisIdentity(ctx context.Context, client *redis.Client) (string, error) {
	run, err := billingModeRedisRunScript.Run(ctx, client, nil).Text()
	if err != nil || len(run) != 40 || strings.Trim(run, "0123456789abcdef") != "" {
		return "", fmt.Errorf("%w: redis_identity_unavailable", ErrBillingModeGateUnavailable)
	}
	return run, nil
}
