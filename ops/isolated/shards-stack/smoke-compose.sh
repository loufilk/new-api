#!/usr/bin/env bash
# Non-destructive checks; only the dedicated isolated Compose project is used.
set -euo pipefail
cd "$(dirname "$0")"
[[ ${LAB_ISOLATED_ONLY:-} == yes ]] || { echo 'Set LAB_ISOLATED_ONLY=yes for this disposable stack' >&2; exit 2; }
compose=(docker compose -p newapi-shards-lab -f compose.yaml)
out=${LAB_EVIDENCE_DIR:-$(mktemp -d /tmp/newapi-stack-evidence.XXXXXXXX)}
mkdir -p "$out"
"${compose[@]}" config --images > "$out/resolved-images.txt"
"${compose[@]}" ps --format json > "$out/containers.json"
"${compose[@]}" exec -T postgres psql -X -U lab -d runtime_compat -v ON_ERROR_STOP=1 <<'SQL' | tee "$out/postgres.txt"
SELECT version();
DO $$ BEGIN
 IF current_setting('server_version_num') <> '190000' THEN RAISE EXCEPTION 'wrong version'; END IF;
 IF current_setting('fsync') <> 'on' OR current_setting('synchronous_commit') <> 'on' OR current_setting('full_page_writes') <> 'on' THEN RAISE EXCEPTION 'durability weakened'; END IF;
END $$;
BEGIN;
CREATE TEMP TABLE stack_smoke (request_id text PRIMARY KEY, quota bigint NOT NULL);
INSERT INTO stack_smoke VALUES ('synthetic-stack-smoke',9223372036854775806);
SELECT * FROM stack_smoke;
ROLLBACK;
SQL
"${compose[@]}" exec -T redis redis-cli INFO server > "$out/redis.txt"
grep -q '^redis_version:8.12.0' "$out/redis.txt"
"${compose[@]}" exec -T redis redis-cli CONFIG GET appendonly appendfsync maxmemory-policy | tee "$out/redis-durability.txt"
for pair in appendonly:yes appendfsync:always maxmemory-policy:noeviction; do
  key=${pair%%:*}; expected=${pair#*:}
  actual=$("${compose[@]}" exec -T redis redis-cli --raw CONFIG GET "$key" | tail -1 | tr -d '\r')
  [[ $actual == "$expected" ]] || { echo "Redis durability mismatch: $key=$actual" >&2; exit 1; }
done
if [[ ${LAB_ANALYTICS:-no} == yes ]]; then
  "${compose[@]}" exec -T clickhouse sh -ec 'clickhouse-client --user lab --password "$CLICKHOUSE_PASSWORD" --query "SELECT version()"' | tee "$out/clickhouse.txt"
  grep -qx 26.9.42.15 "$out/clickhouse.txt"
fi
printf 'Infrastructure smoke only. Does not certify billing, throughput or production upgrade. Evidence: %s\n' "$out"
