#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../../.."; pwd)
[[ ${QA_RUN_AUTHORIZED:-} = yes ]] || { echo 'No authorization to launch this test batch.' >&2; exit 2; }
: "${QA_RUNTIME:?runtime directory required}"
: "${QA_BINARY:?exact gateway executable required}"
: "${QA_BINARY_REVISION:?full build source SHA required}"
: "${QA_EVIDENCE:?new durable evidence directory required}"
[[ "$QA_BINARY" = /* && -x "$QA_BINARY" && "$QA_BINARY_REVISION" =~ ^[0-9a-f]{40}$ && ! -e "$QA_EVIDENCE" ]] || exit 2
if [[ -n ${QA_BOOTSTRAP_BINARY:-} ]]; then [[ "$QA_BOOTSTRAP_BINARY" = /* && -x "$QA_BOOTSTRAP_BINARY" && ${QA_BOOTSTRAP_REVISION:-} =~ ^[0-9a-f]{40}$ ]] || exit 2; fi
mkdir -p "$QA_EVIDENCE/home" "$QA_EVIDENCE/redis"
export PATH="$QA_RUNTIME/go/bin:$QA_RUNTIME/pg18/usr/lib/postgresql/18/bin:$QA_RUNTIME/redis-oci/usr/local/bin:$PATH"
export LD_LIBRARY_PATH="$QA_RUNTIME/pg18/usr/lib/x86_64-linux-gnu${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
export PGPASSFILE="$QA_EVIDENCE/no-pgpass" PGSERVICEFILE="$QA_EVIDENCE/no-service" PGSYSCONFDIR="$QA_EVIDENCE"
unset PGSERVICE PGOPTIONS PGPASSWORD PGHOSTADDR PGHOST PGPORT PGDATABASE PGUSER
# Before initdb or any service, bind source, actual binary, versions and seed.
# A baseline binary may have another SHA; the common harness must still be exact.
python "$ROOT/ops/qa/core-upgrade/preflight.py" source --root "$ROOT" --evidence "$QA_EVIDENCE" > "$QA_EVIDENCE/preflight.json"
SQL_DSN='postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable'
A=0 M=0 S=0 R=0 P=0
cleanup(){
 for pid in "$S" "$A" "$M"; do if [[ "$pid" != 0 ]]; then kill -TERM "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi; done
 if [[ "$R" = 1 ]]; then redis-cli -p 56562 shutdown >/dev/null 2>&1 || true; fi
 if [[ "$P" = 1 ]]; then pg_ctl -D "$QA_EVIDENCE/pgdata" -m fast stop >>"$QA_EVIDENCE/pg-stop.log" 2>&1 || true; fi
}
trap cleanup EXIT
python - <<'PY'
import socket
s=[]
for port in (56561,56562,56563,56564):
 q=socket.socket();q.bind(('127.0.0.1',port));s.append(q)
PY
postgres --version > "$QA_EVIDENCE/versions.txt";redis-server --version >> "$QA_EVIDENCE/versions.txt";go version >> "$QA_EVIDENCE/versions.txt"
sha256sum "$QA_BINARY" "$ROOT/ops/qa/core-upgrade/"*.py "$ROOT/ops/qa/core-upgrade/"*.go "$0" > "$QA_EVIDENCE/source-sha256.txt"
printf '%s\n' "$QA_BINARY_REVISION" > "$QA_EVIDENCE/binary-source-commit.txt"
env -u VERSION "$QA_BINARY" --version > "$QA_EVIDENCE/binary-version.txt"
git -C "$ROOT" rev-parse HEAD > "$QA_EVIDENCE/source-commit.txt";git -C "$ROOT" diff --binary > "$QA_EVIDENCE/working.patch"
tar --exclude=__pycache__ -czf "$QA_EVIDENCE/harness-source.tar.gz" -C "$ROOT" ops/qa/core-upgrade
initdb -D "$QA_EVIDENCE/pgdata" -L "$QA_RUNTIME/pg18/usr/share/postgresql/18" -U qa -A trust --no-locale --encoding=UTF8 > "$QA_EVIDENCE/initdb.log"
pg_ctl -D "$QA_EVIDENCE/pgdata" -l "$QA_EVIDENCE/pg.log" -o '-p 56561 -h 127.0.0.1 -c unix_socket_directories= -c max_connections=100 -c shared_buffers=128MB -c log_lock_waits=on' -w start;P=1
createdb -h127.0.0.1 -p56561 -Uqa coreupgrade
redis-server --port 56562 --bind 127.0.0.1 --protected-mode yes --appendonly yes --appendfsync everysec --dir "$QA_EVIDENCE/redis" --daemonize yes --pidfile "$QA_EVIDENCE/redis.pid" --logfile "$QA_EVIDENCE/redis.log";R=1
psql "$SQL_DSN" -XAt -c 'show server_version; show fsync; show synchronous_commit; show full_page_writes; show max_connections;' > "$QA_EVIDENCE/pg-settings.txt"
secret=$(openssl rand -hex 32)
start_app(){
 local binary="${1:-$QA_BINARY}"
 local revision="${2:-$QA_BINARY_REVISION}" version="${3:-$QA_BINARY_VERSION}"
 (cd "$QA_EVIDENCE";exec env -i PATH="$PATH" HOME="$QA_EVIDENCE/home" LD_LIBRARY_PATH="$LD_LIBRARY_PATH" SQL_DSN="$SQL_DSN" LOG_SQL_DSN='' REDIS_CONN_STRING='redis://127.0.0.1:56562/0' SESSION_SECRET="$secret" NODE_TYPE=master HTTP_BIND_ADDRESS=127.0.0.1 PORT=56563 SQL_MAX_OPEN_CONNS=50 SQL_MAX_IDLE_CONNS=20 GOMAXPROCS=4 GIN_MODE=release GLOBAL_API_RATE_LIMIT=12000 GLOBAL_API_RATE_LIMIT_DURATION=60 TRUSTED_PROXIES=none MEMORY_CACHE_ENABLED=true "$binary" --port 56563 --log-dir "$QA_EVIDENCE/logs") >> "$QA_EVIDENCE/gateway.log" 2>&1 & A=$!
 for i in $(seq 1 120);do if curl --noproxy '*' -fsS http://127.0.0.1:56563/api/status > "$QA_EVIDENCE/status.json" 2>/dev/null;then
  python "$ROOT/ops/qa/core-upgrade/preflight.py" status --file "$QA_EVIDENCE/status.json" --version "$version" --revision "$revision" > "$QA_EVIDENCE/status-verified.json"; return
 fi;kill -0 "$A" || return 1;sleep 1;done;return 1
}
start_app "${QA_BOOTSTRAP_BINARY:-$QA_BINARY}" "${QA_BOOTSTRAP_REVISION:-$QA_BINARY_REVISION}" "${QA_BOOTSTRAP_VERSION:-$QA_BINARY_VERSION}";kill -TERM "$A";wait "$A";A=0
cp "$QA_EVIDENCE/status.json" "$QA_EVIDENCE/bootstrap-status.json"
cd "$ROOT"
if [[ -n ${QA_SEED_BINARY:-} ]];then
 [[ "$QA_SEED_BINARY" = /* && -x "$QA_SEED_BINARY" && ${QA_SEED_REVISION:-} =~ ^[0-9a-f]{40}$ ]] || exit 2
 printf '%s\n' "$QA_SEED_REVISION" > "$QA_EVIDENCE/seed-source-commit.txt";sha256sum "$QA_SEED_BINARY" > "$QA_EVIDENCE/seed-binary-sha256.txt"
 SQL_DSN="$SQL_DSN" "$QA_SEED_BINARY" "$QA_EVIDENCE/fixture.private.json" > "$QA_EVIDENCE/seed.log" 2>&1
else echo 'Build and pin QA_SEED_BINARY before this run.' >&2;exit 2;fi
snapshot_fixture(){ psql "$SQL_DSN" -XAt -c "SELECT json_build_object('users',(SELECT json_agg(t) FROM (SELECT id,quota,quota_paid,quota_bonus,quota_reward,used_quota,auth_version FROM users WHERE id IN (5301,5302) ORDER BY id)t),'tokens',(SELECT json_agg(t) FROM (SELECT id,user_id,remain_quota,used_quota,status FROM tokens WHERE id IN (5401,5402) ORDER BY id)t))"; }
snapshot_fixture > "$QA_EVIDENCE/fixture-before-target-start.json"
if [[ -n ${QA_BOOTSTRAP_BINARY:-} ]];then
 printf '%s\n' "$QA_BOOTSTRAP_REVISION" > "$QA_EVIDENCE/bootstrap-source-commit.txt";sha256sum "$QA_BOOTSTRAP_BINARY" > "$QA_EVIDENCE/bootstrap-binary-sha256.txt"
 pg_dump "$SQL_DSN" --schema-only --no-owner --no-privileges > "$QA_EVIDENCE/schema-before.sql"
fi
python "$ROOT/ops/qa/core-upgrade/harness.py" mock --output "$QA_EVIDENCE/upstream.jsonl" --stream-seconds "${QA_STREAM_SECONDS:-120}" > "$QA_EVIDENCE/mock.log" 2>&1 & M=$!
start_app;snapshot_fixture > "$QA_EVIDENCE/fixture-after-target-start.json";cmp "$QA_EVIDENCE/fixture-before-target-start.json" "$QA_EVIDENCE/fixture-after-target-start.json"
if [[ -n ${QA_BOOTSTRAP_BINARY:-} ]];then pg_dump "$SQL_DSN" --schema-only --no-owner --no-privileges > "$QA_EVIDENCE/schema-after.sql";diff -u "$QA_EVIDENCE/schema-before.sql" "$QA_EVIDENCE/schema-after.sql" > "$QA_EVIDENCE/schema-upgrade.diff" || [[ $? = 1 ]];fi
balance_snapshot(){ psql "$SQL_DSN" -XAt -c 'SELECT id,quota,quota_paid,quota_bonus,quota_reward,used_quota FROM users WHERE id IN (5301,5302) ORDER BY id'; }
token_snapshot(){ psql "$SQL_DSN" -XAt -c 'SELECT row_to_json(t) FROM (SELECT id,user_id,remain_quota,used_quota FROM tokens WHERE id IN (5401,5402) ORDER BY id)t'; }
balance_snapshot > "$QA_EVIDENCE/balances-before.csv";token_snapshot > "$QA_EVIDENCE/tokens-before.jsonl"
pricing_snapshot(){ psql "$SQL_DSN" -XAt -c "SELECT row_to_json(t) FROM (SELECT key,value FROM options WHERE key IN ('ModelRatio','CompletionRatio','GroupRatio','GroupGroupRatio','ModelPrice','billing_setting.billing_mode') ORDER BY key)t"; }
pricing_snapshot > "$QA_EVIDENCE/pricing-options-before.jsonl"
python "$ROOT/ops/qa/core-upgrade/sample.py" "$QA_EVIDENCE/resources.jsonl" "$A" "$M" > "$QA_EVIDENCE/sampler.log" 2>&1 & S=$!
printf '%s\n' 'gateway_gomaxprocs=4 sql_pool_open=50 sql_pool_idle=20 pg_max_connections=100 redis_appendfsync=everysec memory_cache=true global_api_rpm=12000 log_db=shared mock_delay_ms=20 replicas=1' "reservation_mode=${QA_RESERVATION_MODE:-off}" > "$QA_EVIDENCE/runtime-config.txt"
cat /proc/meminfo > "$QA_EVIDENCE/meminfo.txt";ulimit -a > "$QA_EVIDENCE/limits.txt";df -h "$QA_EVIDENCE" > "$QA_EVIDENCE/disk.txt"
python "$ROOT/ops/qa/core-upgrade/harness.py" load --fixture "$QA_EVIDENCE/fixture.private.json" --output "$QA_EVIDENCE/client.jsonl" --rpm "${QA_RPM:-3000}" --seconds "${QA_SECONDS:-1800}" --stream-seconds "${QA_STREAM_SECONDS:-120}" --control-rpm "${QA_CONTROL_RPM:-60}" --stop-file "$QA_EVIDENCE/STOP_REQUESTED"
sleep 5
psql "$SQL_DSN" -XAt -c 'SELECT row_to_json(t) FROM (SELECT request_id,user_id,token_id,state,actual_quota,pre_consumed,source_held,token_held,last_error_code FROM billing_finalizations WHERE user_id IN (5301,5302))t' > "$QA_EVIDENCE/receipts.jsonl"
psql "$SQL_DSN" -XAt -c 'SELECT row_to_json(t) FROM (SELECT l.request_id,l.user_id,l.account,l.delta,o.operation,l.reference_id,l.reason FROM balance_ledger l LEFT JOIN balance_ledger_operations o ON l.operation_id=o.id WHERE l.user_id IN (5301,5302))t' > "$QA_EVIDENCE/ledger.jsonl"
psql "$SQL_DSN" -XAt -c 'SELECT row_to_json(t) FROM (SELECT request_id,user_id,quota,prompt_tokens,completion_tokens,type,model_name,"group",other FROM logs WHERE user_id IN (5301,5302))t' > "$QA_EVIDENCE/usage.jsonl"
pricing_snapshot > "$QA_EVIDENCE/pricing-options-after.jsonl"
balance_snapshot > "$QA_EVIDENCE/balances-after.csv";token_snapshot > "$QA_EVIDENCE/tokens-after.jsonl";redis-cli -p 56562 info persistence > "$QA_EVIDENCE/redis-persistence.txt"
rc=0;python "$ROOT/ops/qa/core-upgrade/reconcile.py" "$QA_EVIDENCE" || rc=$?
python "$ROOT/ops/qa/core-upgrade/summarize.py" "$QA_EVIDENCE" > "$QA_EVIDENCE/result-print.json"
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
