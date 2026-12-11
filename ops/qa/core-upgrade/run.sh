#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../../.."; pwd)
[[ ${QA_RUN_AUTHORIZED:-} = yes ]] || { echo 'No authorization to launch this test batch.' >&2; exit 2; }
: "${QA_RUNTIME:?runtime directory required}"
: "${QA_BINARY:?exact gateway executable required}"
: "${QA_BINARY_REVISION:?full build source SHA required}"
: "${QA_EVIDENCE:?new durable evidence directory required}"
[[ "$QA_BINARY" = /* && -x "$QA_BINARY" && "$QA_BINARY_REVISION" =~ ^[0-9a-f]{40}$ && "$QA_EVIDENCE" = /* && ! -e "$QA_EVIDENCE" ]] || exit 2
# Legacy and formal CORE use strict; speed is a fresh combined diagnostic only.
CORE_PROFILE=${QA_CORE_PROFILE:-off}
ACCOUNTING_MODE=${QA_ACCOUNTING_MODE-strict}
case $ACCOUNTING_MODE in
 strict) ;;
 speed_first)
  if [[ -n ${QA_BOOTSTRAP_BINARY:-} || $CORE_PROFILE != off || ${QA_RESERVATION_MODE:-off} != off ]]; then
   echo 'speed_first requires fresh combined QA with reservation_mode=off and no bootstrap binary' >&2;exit 2
  fi ;;
 *) echo 'unsupported QA accounting mode' >&2;exit 2 ;;
esac
if [[ -n ${QA_BOOTSTRAP_BINARY:-} ]]; then [[ "$QA_BOOTSTRAP_BINARY" = /* && -x "$QA_BOOTSTRAP_BINARY" && ${QA_BOOTSTRAP_REVISION:-} =~ ^[0-9a-f]{40}$ ]] || exit 2; fi
LOAD_PROFILE=${QA_LOAD_PROFILE:-standard-v1}
HOT_RPM=${QA_RPM:-3000};CONTROL_RPM=${QA_CONTROL_RPM:-60}
LOAD_SECONDS=${QA_SECONDS:-1800};STREAM_SECONDS=${QA_STREAM_SECONDS:-120}
[[ $LOAD_SECONDS =~ ^[1-9][0-9]{0,4}$ && $STREAM_SECONDS =~ ^(0|[1-9][0-9]{0,3})$ ]] && (( LOAD_SECONDS<=14400 && STREAM_SECONDS<=3600 )) || exit 2
case $LOAD_PROFILE in
 standard-v1) [[ $HOT_RPM =~ ^[1-9][0-9]*$ ]] || exit 2 ;;
 control-only-diagnostic-v1)
  [[ $HOT_RPM = 0 && $CONTROL_RPM = 60 && $LOAD_SECONDS = 1800 && $STREAM_SECONDS = 120
     && -z ${QA_BOOTSTRAP_BINARY:-} && ${QA_REDIS_FAULT_MODE:-off} = off && ${QA_ANALYTICS_PROFILE:-off} = off ]] || {
   echo 'control-only diagnostic requires a fresh 0/60 RPM run for 30 minutes, 120-second stream configuration, and no Redis fault injection or analytics' >&2;exit 2
  } ;;
 *) echo 'unsupported QA load profile' >&2;exit 2 ;;
esac
umask 077
mkdir -p -- "$(dirname -- "$QA_EVIDENCE")"
mkdir -- "$QA_EVIDENCE"
mkdir -- "$QA_EVIDENCE/home" "$QA_EVIDENCE/redis"
export PATH="$QA_RUNTIME/go/bin:$QA_RUNTIME/pg18/usr/lib/postgresql/18/bin:$QA_RUNTIME/redis-oci/usr/local/bin:$PATH"
export LD_LIBRARY_PATH="$QA_RUNTIME/pg18/usr/lib/x86_64-linux-gnu${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
export PGPASSFILE="$QA_EVIDENCE/no-pgpass" PGSERVICEFILE="$QA_EVIDENCE/no-service" PGSYSCONFDIR="$QA_EVIDENCE"
unset PGSERVICE PGOPTIONS PGPASSWORD PGHOSTADDR PGHOST PGPORT PGDATABASE PGUSER
export PGCONNECT_TIMEOUT=3
command -v timeout >/dev/null
DRAIN_SECONDS=${QA_POST_CLIENT_DRAIN_SECONDS:-90}
[[ $DRAIN_SECONDS =~ ^[1-9][0-9]{0,2}$ ]] && (( DRAIN_SECONDS <= 300 )) || exit 2
ACCOUNT_CAP=${QA_ACCOUNT_CAP:-0}
ANALYTICS_PROFILE=${QA_ANALYTICS_PROFILE:-off}
SPEED_STREAM='newapi:speed:settle:pending'
SPEED_GROUP='settle-workers'
SPEED_DLQ="$SPEED_STREAM:dead"
[[ $CORE_PROFILE = off || $CORE_PROFILE = core-v1 ]] || exit 2
[[ $ACCOUNT_CAP = 0 || ( $ACCOUNT_CAP = 1 && $CORE_PROFILE = core-v1 ) ]] || exit 2
[[ $ANALYTICS_PROFILE = off || ( $ANALYTICS_PROFILE = pg-ch-v1 && $CORE_PROFILE = core-v1 && $ACCOUNT_CAP = 1 ) ]] || exit 2
export QA_ANALYTICS_PROFILE="$ANALYTICS_PROFILE"
PROJECTION_ENABLED=false
if [[ $ANALYTICS_PROFILE = pg-ch-v1 ]]; then PROJECTION_ENABLED=true; fi
LOCK_SAMPLE=${QA_WALLET_LOCK_TIMING_SAMPLE_PERMILLE:-0}
[[ $LOCK_SAMPLE =~ ^(0|[1-9][0-9]{0,3})$ ]] && (( LOCK_SAMPLE <= 1000 )) || exit 2
printf '{"schema":1,"mode":"%s"}\n' "$ACCOUNTING_MODE" > "$QA_EVIDENCE/accounting-mode.json"
timed(){ timeout -k 2s "$@"; }
# Before initdb or any service, bind source, actual binary, versions and seed.
# A baseline binary may have another SHA; the common harness must still be exact.
timed 120s python "$ROOT/ops/qa/core-upgrade/preflight.py" source --root "$ROOT" --evidence "$QA_EVIDENCE" > "$QA_EVIDENCE/preflight.json"
SQL_DSN='postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable'
A=0 M=0 S=0 R=0 P=0 F=0 W=0 D=0 N=0
APP_SQL_DSN=$SQL_DSN
APP_ADMISSION_CONFIG=''
qpsql(){ local budget=$1;shift; PGOPTIONS='-c statement_timeout=8000 -c lock_timeout=1500' timed "$budget" psql "$SQL_DSN" -XqAt -v ON_ERROR_STOP=1 "$@"; }
loopback_http(){ curl --disable --noproxy '*' --connect-timeout 2 --max-time 3 -fsS "$1"; }
stop_owned(){
 local pid=$1 deadline=$((SECONDS+$2))
 if [[ $pid = 0 ]]; then
  [[ ${4:-optional} != require_signal ]];return
 fi
 if ! kill -TERM "$pid" 2>/dev/null && [[ ${4:-optional} = require_signal ]]; then
  wait "$pid" || true
  return 1
 fi
 while kill -0 "$pid" 2>/dev/null; do
  if (( SECONDS >= deadline )); then
   kill -KILL "$pid" 2>/dev/null || true
   printf 'forced_stop=%s\n' "$3" >> "$QA_EVIDENCE/shutdown.txt"
   return 124
  fi
  sleep 0.2
 done
 wait "$pid"
}
cleanup(){
 stop_owned "$F" 5 fault-controller || true
 stop_owned "$S" 5 sampler || true
 stop_owned "$A" 195 gateway || true
 stop_owned "$W" 195 worker || true
 stop_owned "$D" 195 admin || true
 stop_owned "$N" 90 analytics-controller || true
 stop_owned "$M" 5 mock || true
 stop_owned "$R" 10 redis || true
 if [[ "$P" = 1 ]]; then timed 30s pg_ctl -D "$QA_EVIDENCE/pgdata" -m fast -w -t 28 stop >>"$QA_EVIDENCE/pg-stop.log" 2>&1 || true; fi
}
trap cleanup EXIT
python - <<'PY'
import socket
s=[]
for port in (56561,56562,56563,56564,56565,56566,56568):
 q=socket.socket();q.bind(('127.0.0.1',port));s.append(q)
PY
postgres --version > "$QA_EVIDENCE/versions.txt";redis-server --version >> "$QA_EVIDENCE/versions.txt";go version >> "$QA_EVIDENCE/versions.txt"
sha256sum "$QA_BINARY" "$ROOT/ops/qa/core-upgrade/"*.py "$ROOT/ops/qa/core-upgrade/"*.go "$ROOT/ops/qa/core-upgrade/export.sql" "$0" > "$QA_EVIDENCE/source-sha256.txt"
printf '%s\n' "$QA_BINARY_REVISION" > "$QA_EVIDENCE/binary-source-commit.txt"
timed 15s env -u VERSION "$QA_BINARY" --version > "$QA_EVIDENCE/binary-version.txt"
git -C "$ROOT" rev-parse HEAD > "$QA_EVIDENCE/source-commit.txt";git -C "$ROOT" diff --binary > "$QA_EVIDENCE/working.patch"
tar --exclude=__pycache__ -czf "$QA_EVIDENCE/harness-source.tar.gz" -C "$ROOT" ops/qa/core-upgrade
timed 60s initdb -D "$QA_EVIDENCE/pgdata" -L "$QA_RUNTIME/pg18/usr/share/postgresql/18" -U qa -A trust --no-locale --encoding=UTF8 > "$QA_EVIDENCE/initdb.log"
P=1;timed 45s pg_ctl -D "$QA_EVIDENCE/pgdata" -l "$QA_EVIDENCE/pg.log" -o '-p 56561 -h 127.0.0.1 -c unix_socket_directories= -c max_connections=100 -c shared_buffers=128MB -c log_lock_waits=on' -w -t 40 start
if [[ $CORE_PROFILE = core-v1 ]]; then
 timed 15s psql 'postgres://qa@127.0.0.1:56561/postgres?sslmode=disable' -XqAt -v ON_ERROR_STOP=1 -c 'CREATE ROLE newapi_legacy_runtime LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOREPLICATION'
 timed 15s createdb -h127.0.0.1 -p56561 -Uqa -O newapi_legacy_runtime coreupgrade
 APP_SQL_DSN='postgres://newapi_legacy_runtime@127.0.0.1:56561/coreupgrade?sslmode=disable'
else
 timed 15s createdb -h127.0.0.1 -p56561 -Uqa coreupgrade
fi
redis-server --port 56562 --bind 127.0.0.1 --protected-mode yes --appendonly yes --appendfsync everysec --dir "$QA_EVIDENCE/redis" --daemonize no --pidfile "$QA_EVIDENCE/redis.pid" --logfile "$QA_EVIDENCE/redis.log" & R=$!
redis_ready=0;REDIS_RUN_ID=''
for i in $(seq 1 20); do
 if redis_info=$(timed 2s redis-cli -e -h 127.0.0.1 -p 56562 --raw info server 2>/dev/null | tr -d '\r') &&
    grep -Fx "process_id:$R" <<< "$redis_info" >/dev/null; then
  if [[ $ACCOUNTING_MODE = speed_first ]]; then
   REDIS_RUN_ID=$(sed -n 's/^run_id:\([0-9a-f]\{40\}\)$/\1/p' <<< "$redis_info")
   [[ $REDIS_RUN_ID =~ ^[0-9a-f]{40}$ ]] || exit 2
  fi
  redis_ready=1;break
 fi
 kill -0 "$R" || exit 2;sleep 0.2
done
[[ $redis_ready = 1 ]] || exit 2
speed_queue(){
 # Identity and the three fixed read-only observations are from one Redis
 # invocation. Missing group, socket failure or unexpected identity is invalid.
 local raw
 kill -0 "$R" || return 1
 raw=$(timed "$1" redis-cli -e --json -h 127.0.0.1 -p 56562 EVAL_RO \
  'local i=redis.call("INFO","server"); local p=redis.call("XPENDING",KEYS[1],ARGV[1]); return {i:match("\r\nprocess_id:(%d+)\r\n"),i:match("\r\nrun_id:([a-f0-9]+)\r\n"),redis.call("XLEN",KEYS[1]),p[1],redis.call("XLEN",KEYS[2])}' \
  2 "$SPEED_STREAM" "$SPEED_DLQ" "$SPEED_GROUP" 2>/dev/null) || return 1
 kill -0 "$R" || return 1
 timed 2s python - "$ROOT/ops/qa/core-upgrade" "$raw" "$R" "$REDIS_RUN_ID" "$2" <<'PY'
import json,sys
sys.path.insert(0,sys.argv[1])
from reconcile import speed_witness,strict_json
try:
    witness=speed_witness(strict_json(sys.argv[2]),int(sys.argv[3]),sys.argv[4],sys.argv[5])
except (TypeError,ValueError):
    raise SystemExit(1)
print(json.dumps(witness,separators=(',',':')))
PY
}
qpsql 12s -c 'show server_version; show fsync; show synchronous_commit; show full_page_writes; show max_connections;' > "$QA_EVIDENCE/pg-settings.txt"
secret=$(openssl rand -hex 32)
start_app(){
 local binary="${1:-$QA_BINARY}"
 local revision="${2:-$QA_BINARY_REVISION}" version="${3:-$QA_BINARY_VERSION}"
 (cd "$QA_EVIDENCE";exec env -i PATH="$PATH" HOME="$QA_EVIDENCE/home" LD_LIBRARY_PATH="$LD_LIBRARY_PATH" SQL_DSN="$APP_SQL_DSN" LOG_SQL_DSN='' REDIS_CONN_STRING='redis://127.0.0.1:56562/0' SESSION_SECRET="$secret" NODE_TYPE=master NODE_NAME=coreqa-combined BILLING_MODE="$ACCOUNTING_MODE" BILLING_HOT_SWITCH_ENABLED=false SPEED_BILLING_STREAM="$SPEED_STREAM" SPEED_BILLING_GROUP="$SPEED_GROUP" HTTP_BIND_ADDRESS=127.0.0.1 PORT=56563 SQL_MAX_OPEN_CONNS=50 SQL_MAX_IDLE_CONNS=20 GOMAXPROCS=4 GIN_MODE=release GLOBAL_API_RATE_LIMIT=12000 GLOBAL_API_RATE_LIMIT_DURATION=60 TRUSTED_PROXIES=none MEMORY_CACHE_ENABLED=true WALLET_LOCK_TIMING_SAMPLE_PERMILLE="$LOCK_SAMPLE" SHUTDOWN_TIMEOUT_SECONDS=180 "$binary" --port 56563 --log-dir "$QA_EVIDENCE/logs") >> "$QA_EVIDENCE/gateway.log" 2>&1 & A=$!
 local deadline=$((SECONDS+120))
 while (( SECONDS < deadline ));do if loopback_http http://127.0.0.1:56563/api/status > "$QA_EVIDENCE/status.json" 2>/dev/null && kill -0 "$A";then
  timed 10s python "$ROOT/ops/qa/core-upgrade/preflight.py" status --file "$QA_EVIDENCE/status.json" --version "$version" --revision "$revision" > "$QA_EVIDENCE/status-verified.json"; return
 fi;kill -0 "$A" || return 1;sleep 1;done;return 1
}
start_core(){
 local role=$1 port=$2 pid_slot=$3 max_open=10 max_idle=5
 if [[ $role = gateway ]]; then max_open=50;max_idle=20;fi
 (cd "$QA_EVIDENCE";exec env -i PATH="$PATH" HOME="$QA_EVIDENCE/home" LD_LIBRARY_PATH="$LD_LIBRARY_PATH" SQL_DSN="$APP_SQL_DSN" LOG_SQL_DSN='' REDIS_CONN_STRING='redis://127.0.0.1:56562/0' SESSION_SECRET="$secret" NODE_TYPE=slave NODE_NAME="coreqa-$role" BILLING_MODE=strict BILLING_HOT_SWITCH_ENABLED=false NEWAPI_PROCESS_PROFILE=core-v1 NEWAPI_PROCESS_ROLE="$role" CORE_IM21_MIGRATION_MODE=serve CORE_IM21_ROLLOUT_MODE=active CORE_IM21_RELEASE_ID="$CORE_RELEASE" BILLING_ACCOUNT_ADMISSION_CONFIG_JSON="$APP_ADMISSION_CONFIG" BILLING_SHADOW_PROJECTION_ENABLED="$PROJECTION_ENABLED" HTTP_BIND_ADDRESS=127.0.0.1 PORT="$port" SQL_MAX_OPEN_CONNS="$max_open" SQL_MAX_IDLE_CONNS="$max_idle" GOMAXPROCS=4 GIN_MODE=release GLOBAL_API_RATE_LIMIT=12000 GLOBAL_API_RATE_LIMIT_DURATION=60 TRUSTED_PROXIES=none MEMORY_CACHE_ENABLED=true WALLET_LOCK_TIMING_SAMPLE_PERMILLE="$LOCK_SAMPLE" SHUTDOWN_TIMEOUT_SECONDS=180 "$QA_BINARY" --port "$port" --log-dir "$QA_EVIDENCE/$role-logs") >> "$QA_EVIDENCE/$role.log" 2>&1 &
 local pid=$! deadline=$((SECONDS+120))
 printf -v "$pid_slot" '%s' "$pid"
 while (( SECONDS < deadline )); do
  if loopback_http "http://127.0.0.1:$port/api/readyz" > "$QA_EVIDENCE/$role-ready.json" 2>/dev/null && kill -0 "$pid";then
   if [[ $ANALYTICS_PROFILE = pg-ch-v1 ]]; then timed 10s python "$ROOT/ops/qa/core-upgrade/analytics_runtime.py" "$QA_EVIDENCE" --witness-role "$role" --pid "$pid"; fi
   return
  fi
  kill -0 "$pid" || return 1;sleep 0.2
 done
 return 1
}
start_target(){
 if [[ $CORE_PROFILE = core-v1 ]]; then
  start_core gateway 56563 A
  loopback_http http://127.0.0.1:56565/api/status > "$QA_EVIDENCE/status.json"
  timed 10s python "$ROOT/ops/qa/core-upgrade/preflight.py" status --file "$QA_EVIDENCE/status.json" --version "$QA_BINARY_VERSION" --revision "$QA_BINARY_REVISION" > "$QA_EVIDENCE/status-verified.json"
 else start_app;fi
}
start_app "${QA_BOOTSTRAP_BINARY:-$QA_BINARY}" "${QA_BOOTSTRAP_REVISION:-$QA_BINARY_REVISION}" "${QA_BOOTSTRAP_VERSION:-$QA_BINARY_VERSION}"
if stop_owned "$A" 165 bootstrap; then A=0;else A=0;exit 2;fi
cp "$QA_EVIDENCE/status.json" "$QA_EVIDENCE/bootstrap-status.json"
cd "$ROOT"
if [[ -n ${QA_SEED_BINARY:-} ]];then
 [[ "$QA_SEED_BINARY" = /* && -x "$QA_SEED_BINARY" && ${QA_SEED_REVISION:-} =~ ^[0-9a-f]{40}$ ]] || exit 2
 printf '%s\n' "$QA_SEED_REVISION" > "$QA_EVIDENCE/seed-source-commit.txt";sha256sum "$QA_SEED_BINARY" > "$QA_EVIDENCE/seed-binary-sha256.txt"
 SQL_DSN="$SQL_DSN" timed 60s "$QA_SEED_BINARY" "$QA_EVIDENCE/fixture.private.json" > "$QA_EVIDENCE/seed.log" 2>&1
else echo 'Build and pin QA_SEED_BINARY before this run.' >&2;exit 2;fi
snapshot_fixture(){ qpsql 12s -c "SELECT json_build_object('users',(SELECT json_agg(t) FROM (SELECT id,quota,quota_paid,quota_bonus,quota_reward,used_quota,auth_version FROM users WHERE id IN (5301,5302) ORDER BY id)t),'tokens',(SELECT json_agg(t) FROM (SELECT id,user_id,remain_quota,used_quota,status FROM tokens WHERE id IN (5401,5402) ORDER BY id)t))"; }
snapshot_fixture > "$QA_EVIDENCE/fixture-before-target-start.json"
if [[ -n ${QA_BOOTSTRAP_BINARY:-} ]];then
 printf '%s\n' "$QA_BOOTSTRAP_REVISION" > "$QA_EVIDENCE/bootstrap-source-commit.txt";sha256sum "$QA_BOOTSTRAP_BINARY" > "$QA_EVIDENCE/bootstrap-binary-sha256.txt"
 timed 60s pg_dump "$SQL_DSN" --schema-only --no-owner --no-privileges > "$QA_EVIDENCE/schema-before.sql"
fi
if [[ $CORE_PROFILE = core-v1 ]]; then
 CORE_RELEASE=$(openssl rand -hex 16)
 for migration_pass in 1 2;do
  (cd "$QA_EVIDENCE"; timed 180s env -i PATH="$PATH" HOME="$QA_EVIDENCE/home" LD_LIBRARY_PATH="$LD_LIBRARY_PATH" SQL_DSN="$APP_SQL_DSN" LOG_SQL_DSN='' SESSION_SECRET="$secret" NODE_TYPE=master BILLING_MODE=strict BILLING_HOT_SWITCH_ENABLED=false CORE_IM21_MIGRATION_MODE=migrate CORE_IM21_ROLLOUT_MODE=active CORE_IM21_RELEASE_ID="$CORE_RELEASE" GOMAXPROCS=4 GIN_MODE=release SQL_MAX_OPEN_CONNS=10 SQL_MAX_IDLE_CONNS=2 "$QA_BINARY" --log-dir "$QA_EVIDENCE/migrator-logs") > "$QA_EVIDENCE/migration-$migration_pass.log" 2>&1
  snapshot_fixture > "$QA_EVIDENCE/fixture-after-migration-$migration_pass.json"
  cmp "$QA_EVIDENCE/fixture-before-target-start.json" "$QA_EVIDENCE/fixture-after-migration-$migration_pass.json"
 done
 if [[ $ANALYTICS_PROFILE = pg-ch-v1 ]]; then
  SQL_DSN="$SQL_DSN" QA_SEED_ACTION=projection-prepare timed 100s "$QA_SEED_BINARY" "$QA_EVIDENCE/projection-prepare.json" > "$QA_EVIDENCE/projection-prepare.log" 2>&1
 fi
 if [[ $ACCOUNT_CAP = 1 ]]; then
  SQL_DSN="$SQL_DSN" QA_SEED_ACTION=admission QA_SOURCE_ROOT="$ROOT" timed 90s "$QA_SEED_BINARY" "$QA_EVIDENCE/admission-runtime.json" > "$QA_EVIDENCE/admission-install.log" 2>&1
  APP_ADMISSION_CONFIG=$(cat "$QA_EVIDENCE/admission-runtime.json")
  APP_SQL_DSN='postgres://newapi_core_runtime@127.0.0.1:56561/coreupgrade?sslmode=disable'
 fi
 if [[ $ANALYTICS_PROFILE = pg-ch-v1 ]]; then
  SQL_DSN="$SQL_DSN" QA_SEED_ACTION=projection-runtime timed 100s "$QA_SEED_BINARY" "$QA_EVIDENCE/projection-runtime.json" > "$QA_EVIDENCE/projection-runtime.log" 2>&1
  python "$ROOT/ops/qa/core-upgrade/analytics_runtime.py" "$QA_EVIDENCE" --source "$ROOT" > "$QA_EVIDENCE/analytics-controller.log" 2>&1 & N=$!
  analytics_deadline=$((SECONDS+120))
  while [[ ! -f "$QA_EVIDENCE/analytics/ready.json" ]]; do
   kill -0 "$N" || exit 3
   (( SECONDS < analytics_deadline )) || exit 3
   sleep 0.2
  done
 fi
fi
python "$ROOT/ops/qa/core-upgrade/harness.py" mock --record-runtime-startup --output "$QA_EVIDENCE/upstream.jsonl" --stream-seconds "${QA_STREAM_SECONDS:-120}" 3>"$QA_EVIDENCE/mock-runtime-startup.json" > "$QA_EVIDENCE/mock.log" 2>&1 & M=$!
mock_ready=0
for i in $(seq 1 20); do
 if loopback_http http://127.0.0.1:56564/state > "$QA_EVIDENCE/mock-startup.json" 2>/dev/null && kill -0 "$M" && python -c 'import json,sys; s=json.load(sys.stdin); raise SystemExit(0 if s=={"kind":"coreqa-mock-v1","pid":int(sys.argv[1]),"active":0,"peak":0,"accepted":0,"received":0} else 1)' "$M" < "$QA_EVIDENCE/mock-startup.json"; then mock_ready=1;break;fi
 kill -0 "$M" || exit 2;sleep 0.2
done
[[ $mock_ready = 1 ]] || exit 2
if [[ $CORE_PROFILE = core-v1 ]];then start_core worker 56566 W;start_core admin 56565 D;fi
start_target;snapshot_fixture > "$QA_EVIDENCE/fixture-after-target-start.json";cmp "$QA_EVIDENCE/fixture-before-target-start.json" "$QA_EVIDENCE/fixture-after-target-start.json"
if [[ ${QA_VERIFY_RESTART:-0} = 1 ]]; then
 if stop_owned "$A" 195 restart-verification; then A=0;else A=0;exit 2;fi
 start_target
 snapshot_fixture > "$QA_EVIDENCE/fixture-after-second-target-start.json"
 cmp "$QA_EVIDENCE/fixture-before-target-start.json" "$QA_EVIDENCE/fixture-after-second-target-start.json"
fi
if [[ -n ${QA_BOOTSTRAP_BINARY:-} ]];then timed 60s pg_dump "$SQL_DSN" --schema-only --no-owner --no-privileges > "$QA_EVIDENCE/schema-after.sql";diff -u "$QA_EVIDENCE/schema-before.sql" "$QA_EVIDENCE/schema-after.sql" > "$QA_EVIDENCE/schema-upgrade.diff" || [[ $? = 1 ]];fi
balance_snapshot(){ qpsql 12s -c 'SELECT id,quota,quota_paid,quota_bonus,quota_reward,used_quota FROM users WHERE id IN (5301,5302) ORDER BY id'; }
token_snapshot(){ qpsql 12s -c 'SELECT row_to_json(t) FROM (SELECT id,user_id,remain_quota,used_quota FROM tokens WHERE id IN (5401,5402) ORDER BY id)t'; }
balance_snapshot > "$QA_EVIDENCE/balances-before.csv";token_snapshot > "$QA_EVIDENCE/tokens-before.jsonl"
pricing_snapshot(){ qpsql 12s -c "SELECT row_to_json(t) FROM (SELECT key,value FROM options WHERE key IN ('ModelRatio','CompletionRatio','GroupRatio','GroupGroupRatio','ModelPrice','billing_setting.billing_mode') ORDER BY key)t"; }
pricing_snapshot > "$QA_EVIDENCE/pricing-options-before.jsonl"
if [[ $ACCOUNT_CAP = 1 ]]; then
 qpsql 12s < "$ROOT/ops/qa/core-upgrade/admission_snapshot.sql" > "$QA_EVIDENCE/admission-before.json"
fi
python "$ROOT/ops/qa/core-upgrade/sample.py" "$QA_EVIDENCE/resources.jsonl" "$A" "$M" > "$QA_EVIDENCE/sampler.log" 2>&1 & S=$!
printf '%s\n' 'gateway_gomaxprocs=4 sql_pool_open=50 sql_pool_idle=20 pg_max_connections=100 redis_appendfsync=everysec memory_cache=true global_api_rpm=12000 log_db=shared mock_delay_ms=20 replicas=1 shadow_sink=disabled' "reservation_mode=${QA_RESERVATION_MODE:-off} post_client_drain_limit_seconds=$DRAIN_SECONDS" > "$QA_EVIDENCE/runtime-config.txt"
printf 'core_profile=%s account_cap=%s worker_pool_open=10 admin_pool_open=10\n' "$CORE_PROFILE" "$ACCOUNT_CAP" >> "$QA_EVIDENCE/runtime-config.txt"
printf 'wallet_lock_sample_per_mille=%s\n' "$LOCK_SAMPLE" >> "$QA_EVIDENCE/runtime-config.txt"
if [[ $ANALYTICS_PROFILE = pg-ch-v1 ]]; then
 python - "$QA_EVIDENCE/runtime-config.txt" <<'PY'
import pathlib,sys
p=pathlib.Path(sys.argv[1]);p.write_text(p.read_text().replace('shadow_sink=disabled','shadow_sink=pg-ch-v1'))
PY
 printf 'analytics_profile=pg-ch-v1 projection_pool_open=2 exporter_pool_open=2 clickhouse_max_threads=2 clickhouse_memory_bytes=1073741824\n' >> "$QA_EVIDENCE/runtime-config.txt"
fi
printf 'accounting_mode=%s\n' "$ACCOUNTING_MODE" >> "$QA_EVIDENCE/runtime-config.txt"
if [[ $ACCOUNTING_MODE = speed_first ]]; then
 # App, not QA, must create the real group before any offered load.
 if ! speed_ready=$(speed_queue 5s before_load); then
  echo 'speed settlement preflight unavailable: owned Redis identity or consumer group not confirmed' >&2;exit 2
 fi
 printf '%s\n' "$speed_ready" > "$QA_EVIDENCE/speed-redis-ready.json"
fi
cat /proc/meminfo > "$QA_EVIDENCE/meminfo.txt";ulimit -a > "$QA_EVIDENCE/limits.txt";df -h "$QA_EVIDENCE" > "$QA_EVIDENCE/disk.txt"
load_status=0
fault_status=0
fault_mode=${QA_REDIS_FAULT_MODE:-off}
if [[ $fault_mode = off ]]; then
 printf '%s\n' '{"mode":"off"}' > "$QA_EVIDENCE/faults-plan.json"
 printf '%s\n' '{"mode":"off","completed":true}' > "$QA_EVIDENCE/faults-result.json"
 : > "$QA_EVIDENCE/faults.jsonl"
elif [[ $fault_mode = pause ]]; then
 python "$ROOT/ops/qa/core-upgrade/redis_pause.py" --pid "$R" --binary "$(command -v redis-server)" --output "$QA_EVIDENCE" --load-clock "$QA_EVIDENCE/load-clock.json" --duration "$LOAD_SECONDS" --at-seconds "${QA_REDIS_PAUSE_AT_SECONDS:-600,1200}" > "$QA_EVIDENCE/faults.log" 2>&1 & F=$!
else
 echo 'unsupported isolated Redis fault mode' >&2;exit 2
fi
timed "$((LOAD_SECONDS+STREAM_SECONDS+90))s" python "$ROOT/ops/qa/core-upgrade/harness.py" load --record-runtime-startup --fixture "$QA_EVIDENCE/fixture.private.json" --output "$QA_EVIDENCE/client.jsonl" --load-clock "$QA_EVIDENCE/load-clock.json" --load-profile "$LOAD_PROFILE" --rpm "$HOT_RPM" --seconds "$LOAD_SECONDS" --stream-seconds "$STREAM_SECONDS" --control-rpm "$CONTROL_RPM" --stop-file "$QA_EVIDENCE/STOP_REQUESTED" 3>"$QA_EVIDENCE/load-runtime-startup.json" || load_status=$?
if [[ $F != 0 ]]; then
 if (( load_status != 0 )); then kill -TERM "$F" 2>/dev/null || true; fi
 wait "$F" || fault_status=$?
 F=0
fi

# Idle HTTP sockets alone prove nothing. Poll the owned mock and the exact
# durable settlement/refund/log queues; an unobserved/unknown owner overrides
# mock idleness. Stop the writers, then capture one consistent final evidence
# snapshot. No queue is deleted, rerun or force-completed by this harness.
queue_count_sql="SELECT count(*) FROM billing_finalizations WHERE state NOT IN ('settled','refunded','released') OR next_retry_at<>0 OR settlement_log_retry_at<>0"
projection_count(){
 qpsql "$1" <<'SQL'
SELECT to_regclass('public.billing_projection_events') IS NOT NULL AS has_projection \gset
\if :has_projection
SELECT count(*) FROM public.billing_projection_events WHERE delivered_at=0;
\else
SELECT 0;
\endif
SQL
}
ready_windows=0; prev_accepted=-1; drain_status=timeout
deadline=$((SECONDS+DRAIN_SECONDS))
while (( SECONDS < deadline ));do
 remaining=$((deadline-SECONDS));sample_budget=$((remaining<12?remaining:12))
 (( sample_budget > 0 )) || break # GNU timeout 0s disables the deadline.
 pending=$(qpsql "${sample_budget}s" -c "$queue_count_sql") || pending=unknown
 projection=unknown;mock_sample='null';speed_sample='null'
 if (( SECONDS < deadline )); then
  remaining=$((deadline-SECONDS));sample_budget=$((remaining<12?remaining:12))
  (( sample_budget > 0 )) && projection=$(projection_count "${sample_budget}s") || projection=unknown
 fi
 if (( SECONDS < deadline )); then mock_sample=$(loopback_http http://127.0.0.1:56564/state) || mock_sample='null';fi
 if [[ $ACCOUNTING_MODE = speed_first ]] && (( SECONDS < deadline )); then
  remaining=$((deadline-SECONDS));sample_budget=$((remaining<5?remaining:5))
  (( sample_budget > 0 )) && speed_sample=$(speed_queue "${sample_budget}s" pre_shutdown) || speed_sample=null
 fi
 if values=$(python - "$pending" "$projection" "$mock_sample" "$M" "$QA_EVIDENCE/drain.jsonl" "$ACCOUNTING_MODE" "$speed_sample" <<'PY'
import json,sys,time
pending,projection,raw,mock_pid,path,mode,redis_raw=sys.argv[1:]
try:
    mock=json.loads(raw)
except ValueError:
    mock=None
try:
    speed=json.loads(redis_raw)
except ValueError:
    speed=None
valid_speed=isinstance(speed,dict)  # speed_queue validates and normalizes its reply
valid=isinstance(mock,dict) and mock.get('kind')=='coreqa-mock-v1' and mock.get('pid')==int(mock_pid) and all(type(mock.get(k)) is int and mock[k]>=0 for k in ('active','accepted','peak','received'))
record={'wall':time.time(),'financial_and_log_pending':int(pending) if pending.isdecimal() else None,'projection_pending':int(projection) if projection.isdecimal() else None,'mock':mock if valid else None}
if mode == "speed_first":
    record['speed_settlement']=speed if valid_speed else None
with open(path,'a') as output:
    output.write(json.dumps(record)+'\n')
if not valid or not pending.isdecimal() or not projection.isdecimal() or (mode == "speed_first" and not valid_speed):
    raise SystemExit(2)
quiet=(mock['received']==mock['accepted'] and mock['active']==0 and int(pending)==0 and int(projection)==0
       and (mode == "strict" or not any(speed['counts'].values())))
print(mock['accepted'],int(quiet))
PY
 ); then
  read -r accepted quiet <<< "$values"
  if (( SECONDS < deadline )) && [[ $quiet = 1 ]] && kill -0 "$A" && kill -0 "$M"; then
   if [[ $accepted = "$prev_accepted" ]]; then ((ready_windows+=1));else ready_windows=1;fi
   prev_accepted=$accepted
   if (( ready_windows>=2 )); then drain_status=quiet_before_shutdown;break;fi
  else ready_windows=0;prev_accepted=-1;fi
 else ready_windows=0;prev_accepted=-1;fi
 if [[ $ACCOUNTING_MODE = speed_first && $speed_sample = null ]]; then
  drain_status=speed_settlement_unobserved;break
 fi
 sleep 1
done
stop_owned "$S" 5 sampler || true;S=0
gateway_status=0
if [[ $ACCOUNTING_MODE = speed_first ]]; then
 stop_owned "$A" 195 gateway require_signal || gateway_status=$?
else
 stop_owned "$A" 195 gateway || gateway_status=$?
fi
A=0
worker_status=0;admin_status=0
stop_owned "$W" 195 worker || worker_status=$?;W=0
stop_owned "$D" 195 admin || admin_status=$?;D=0
printf '{"profile":"%s","account_cap":%s,"gateway_exit":%s,"worker_exit":%s,"admin_exit":%s}\n' "$CORE_PROFILE" "$ACCOUNT_CAP" "$gateway_status" "$worker_status" "$admin_status" > "$QA_EVIDENCE/roles-status.json"
mock_final=$(loopback_http http://127.0.0.1:56564/state) || mock_final='null'
printf '%s\n' "$mock_final" > "$QA_EVIDENCE/mock-final.json"
mock_pid=$M
stop_owned "$M" 8 mock || true;M=0

export_status=0
(cd "$QA_EVIDENCE"; qpsql 120s -v qa_accounting_mode="$ACCOUNTING_MODE" < "$ROOT/ops/qa/core-upgrade/export.sql") || export_status=$?
if [[ $ACCOUNTING_MODE = speed_first && $export_status = 0 ]]; then
 if [[ $drain_status != quiet_before_shutdown || $gateway_status != 0 ]] ||
    ! speed_final=$(speed_queue 5s post_shutdown); then
  export_status=3
 fi
fi
if [[ $ACCOUNT_CAP = 1 ]]; then
 qpsql 12s < "$ROOT/ops/qa/core-upgrade/admission_snapshot.sql" > "$QA_EVIDENCE/admission-after.json" || export_status=$?
fi
analytics_status=0
if [[ $ANALYTICS_PROFILE = pg-ch-v1 ]]; then
 : > "$QA_EVIDENCE/analytics-drain.request"
 analytics_deadline=$((SECONDS+300))
 while kill -0 "$N" 2>/dev/null; do
  if (( SECONDS >= analytics_deadline )); then analytics_status=124;break;fi
  sleep 0.2
 done
 if (( analytics_status == 0 )); then wait "$N" || analytics_status=$?;N=0;fi
fi
timed 5s redis-cli -h 127.0.0.1 -p 56562 info persistence > "$QA_EVIDENCE/redis-persistence.txt" || true

rc=0
(( fault_status == 0 )) || rc=3
(( worker_status == 0 && admin_status == 0 )) || rc=3
(( analytics_status == 0 )) || rc=3
printf 'pre_shutdown=%s\nload_exit=%s\ngateway_exit=%s\nexport_exit=%s\n' "$drain_status" "$load_status" "$gateway_status" "$export_status" > "$QA_EVIDENCE/drain-status.txt"
if [[ $drain_status = quiet_before_shutdown && $load_status = 0 && $gateway_status = 0 && $export_status = 0 && ! -s "$QA_EVIDENCE/shutdown.txt" && -f "$QA_EVIDENCE/unresolved-owners.jsonl" && ! -s "$QA_EVIDENCE/unresolved-owners.jsonl" && -f "$QA_EVIDENCE/pending-projection.jsonl" && ! -s "$QA_EVIDENCE/pending-projection.jsonl" ]] && python - "$QA_EVIDENCE" "$prev_accepted" "$mock_pid" <<'PY'
import json,pathlib,sys
p=pathlib.Path(sys.argv[1]);accepted=int(sys.argv[2]);pid=int(sys.argv[3]);mock=json.loads((p/'mock-final.json').read_text());client=json.loads((p/'client.summary.json').read_text())
with (p/'upstream.jsonl').open() as evidence:
    rows=sum(bool(line.strip()) for line in evidence)
raise SystemExit(0 if client.get('active_after_drain')==0 and isinstance(mock,dict) and mock.get('kind')=='coreqa-mock-v1' and mock.get('pid')==pid and mock.get('active')==0 and mock.get('received')==mock.get('accepted')==accepted==rows else 1)
PY
then
 if [[ $ACCOUNTING_MODE = speed_first ]]; then
  printf '%s\n' "$speed_final" > "$QA_EVIDENCE/speed-drain-final.json"
 fi
 printf 'gate=drained\n' >> "$QA_EVIDENCE/drain-status.txt"
else
 printf 'gate=not_drained\n' >> "$QA_EVIDENCE/drain-status.txt";rc=3
fi
if (( export_status != 0 )); then echo "Partial evidence: $QA_EVIDENCE";exit 3;fi
timed 120s python "$ROOT/ops/qa/core-upgrade/reconcile.py" "$QA_EVIDENCE" "$ACCOUNTING_MODE" || rc=3
timed 120s python "$ROOT/ops/qa/core-upgrade/summarize.py" "$QA_EVIDENCE" > "$QA_EVIDENCE/result-print.json"
if [[ $ANALYTICS_PROFILE = pg-ch-v1 ]]; then
 timed 120s python "$ROOT/ops/qa/core-upgrade/analytics_evidence.py" "$QA_EVIDENCE" > "$QA_EVIDENCE/analytics-reconciliation.json" || rc=3
fi
# A clean ledger for a partial/cancelled run is not completion of the load gate.
python - "$QA_EVIDENCE" "$ROOT/ops/qa/core-upgrade" <<'PY' || rc=3
import json,sys
sys.path.insert(0,sys.argv[2])
from gates import evidence_findings
s=json.load(open(sys.argv[1]+'/result.json'))
findings=evidence_findings(sys.argv[1],s)
if findings:
 print(json.dumps({'load_gate_passed':False,'blocking_findings':findings}))
 raise SystemExit(1)
PY
echo "Evidence: $QA_EVIDENCE";exit "$rc"
