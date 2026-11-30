#!/usr/bin/env bash
# Intended as run-native.sh -- smoke-native.sh. All targets come from that runner.
set -euo pipefail
: "${LAB_ROOT:?} ${LAB_PG_BIN:?} ${LAB_POSTGRES_DSN:?} ${LAB_REDIS_BIN:?} ${LAB_REDIS_PORT:?}"
[[ -f $LAB_ROOT/ISOLATED_ONLY ]] || exit 2
"$LAB_PG_BIN/psql" "$LAB_POSTGRES_DSN" -X -v ON_ERROR_STOP=1 <<'SQL' > "$LAB_ROOT/smoke-pg.txt"
BEGIN;
CREATE TEMP TABLE primitive_probe (request_id text PRIMARY KEY, quota bigint NOT NULL);
INSERT INTO primitive_probe VALUES ('synthetic-only',9007199254740991);
SELECT * FROM primitive_probe;
ROLLBACK;
SQL
"$LAB_REDIS_BIN/redis-cli" -p "$LAB_REDIS_PORT" SET isolated-probe retained > "$LAB_ROOT/smoke-redis.txt"
[[ $("$LAB_REDIS_BIN/redis-cli" --raw -p "$LAB_REDIS_PORT" GET isolated-probe) == retained ]]
"$LAB_REDIS_BIN/redis-cli" -p "$LAB_REDIS_PORT" DEL isolated-probe >> "$LAB_ROOT/smoke-redis.txt"
for pair in appendonly:yes appendfsync:always maxmemory-policy:noeviction; do
  key=${pair%%:*}; expected=${pair#*:}
  actual=$("$LAB_REDIS_BIN/redis-cli" --raw -p "$LAB_REDIS_PORT" CONFIG GET "$key" | tail -1)
  [[ $actual == "$expected" ]]
done
echo 'PostgreSQL + Redis native primitive smoke PASS (not application performance acceptance)'
