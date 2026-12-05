#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../../.."; pwd)
[[ ${QA_RUN_AUTHORIZED:-} = yes ]] || { echo 'No authorization to launch this test batch.' >&2; exit 2; }
: "${QA_RUNTIME:?runtime directory required}"
: "${QA_BINARY:?exact gateway executable required}"
: "${QA_BINARY_REVISION:?full build source SHA required}"
: "${QA_EVIDENCE:?new durable evidence directory required}"
[[ "$QA_BINARY" = /* && -x "$QA_BINARY" && "$QA_BINARY_REVISION" =~ ^[0-9a-f]{40}$ && "$QA_EVIDENCE" = /* && ! -e "$QA_EVIDENCE" ]] || exit 2
if [[ -n ${QA_BOOTSTRAP_BINARY:-} ]]; then [[ "$QA_BOOTSTRAP_BINARY" = /* && -x "$QA_BOOTSTRAP_BINARY" && ${QA_BOOTSTRAP_REVISION:-} =~ ^[0-9a-f]{40}$ ]] || exit 2; fi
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
timed(){ timeout -k 2s "$@"; }
# Before initdb or any service, bind source, actual binary, versions and seed.
# A baseline binary may have another SHA; the common harness must still be exact.
timed 120s python "$ROOT/ops/qa/core-upgrade/preflight.py" source --root "$ROOT" --evidence "$QA_EVIDENCE" > "$QA_EVIDENCE/preflight.json"
SQL_DSN='postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable'
A=0 M=0 S=0 R=0 P=0
qpsql(){ local budget=$1;shift; PGOPTIONS='-c statement_timeout=8000 -c lock_timeout=1500' timed "$budget" psql "$SQL_DSN" -XqAt -v ON_ERROR_STOP=1 "$@"; }
loopback_http(){ curl --disable --noproxy '*' --connect-timeout 2 --max-time 3 -fsS "$1"; }
stop_owned(){
 local pid=$1 deadline=$((SECONDS+$2))
 [[ $pid != 0 ]] || return 0
 kill -TERM "$pid" 2>/dev/null || true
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
 stop_owned "$S" 5 sampler || true
 stop_owned "$A" 165 gateway || true
 stop_owned "$M" 5 mock || true
 stop_owned "$R" 10 redis || true
 if [[ "$P" = 1 ]]; then timed 30s pg_ctl -D "$QA_EVIDENCE/pgdata" -m fast -w -t 28 stop >>"$QA_EVIDENCE/pg-stop.log" 2>&1 || true; fi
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
timed 15s env -u VERSION "$QA_BINARY" --version > "$QA_EVIDENCE/binary-version.txt"
git -C "$ROOT" rev-parse HEAD > "$QA_EVIDENCE/source-commit.txt";git -C "$ROOT" diff --binary > "$QA_EVIDENCE/working.patch"
tar --exclude=__pycache__ -czf "$QA_EVIDENCE/harness-source.tar.gz" -C "$ROOT" ops/qa/core-upgrade
timed 60s initdb -D "$QA_EVIDENCE/pgdata" -L "$QA_RUNTIME/pg18/usr/share/postgresql/18" -U qa -A trust --no-locale --encoding=UTF8 > "$QA_EVIDENCE/initdb.log"
P=1;timed 45s pg_ctl -D "$QA_EVIDENCE/pgdata" -l "$QA_EVIDENCE/pg.log" -o '-p 56561 -h 127.0.0.1 -c unix_socket_directories= -c max_connections=100 -c shared_buffers=128MB -c log_lock_waits=on' -w -t 40 start
timed 15s createdb -h127.0.0.1 -p56561 -Uqa coreupgrade
redis-server --port 56562 --bind 127.0.0.1 --protected-mode yes --appendonly yes --appendfsync everysec --dir "$QA_EVIDENCE/redis" --daemonize no --pidfile "$QA_EVIDENCE/redis.pid" --logfile "$QA_EVIDENCE/redis.log" & R=$!
redis_ready=0
for i in $(seq 1 20); do
 if timed 2s redis-cli -h 127.0.0.1 -p 56562 --raw info server 2>/dev/null | tr -d '\r' | grep -Fx "process_id:$R" >/dev/null; then redis_ready=1;break;fi
 kill -0 "$R" || exit 2;sleep 0.2
done
[[ $redis_ready = 1 ]] || exit 2
qpsql 12s -c 'show server_version; show fsync; show synchronous_commit; show full_page_writes; show max_connections;' > "$QA_EVIDENCE/pg-settings.txt"
secret=$(openssl rand -hex 32)
start_app(){
 local binary="${1:-$QA_BINARY}"
 local revision="${2:-$QA_BINARY_REVISION}" version="${3:-$QA_BINARY_VERSION}"
 (cd "$QA_EVIDENCE";exec env -i PATH="$PATH" HOME="$QA_EVIDENCE/home" LD_LIBRARY_PATH="$LD_LIBRARY_PATH" SQL_DSN="$SQL_DSN" LOG_SQL_DSN='' REDIS_CONN_STRING='redis://127.0.0.1:56562/0' SESSION_SECRET="$secret" NODE_TYPE=master HTTP_BIND_ADDRESS=127.0.0.1 PORT=56563 SQL_MAX_OPEN_CONNS=50 SQL_MAX_IDLE_CONNS=20 GOMAXPROCS=4 GIN_MODE=release GLOBAL_API_RATE_LIMIT=12000 GLOBAL_API_RATE_LIMIT_DURATION=60 TRUSTED_PROXIES=none MEMORY_CACHE_ENABLED=true "$binary" --port 56563 --log-dir "$QA_EVIDENCE/logs") >> "$QA_EVIDENCE/gateway.log" 2>&1 & A=$!
 local deadline=$((SECONDS+120))
 while (( SECONDS < deadline ));do if loopback_http http://127.0.0.1:56563/api/status > "$QA_EVIDENCE/status.json" 2>/dev/null && kill -0 "$A";then
  timed 10s python "$ROOT/ops/qa/core-upgrade/preflight.py" status --file "$QA_EVIDENCE/status.json" --version "$version" --revision "$revision" > "$QA_EVIDENCE/status-verified.json"; return
 fi;kill -0 "$A" || return 1;sleep 1;done;return 1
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
python "$ROOT/ops/qa/core-upgrade/harness.py" mock --output "$QA_EVIDENCE/upstream.jsonl" --stream-seconds "${QA_STREAM_SECONDS:-120}" > "$QA_EVIDENCE/mock.log" 2>&1 & M=$!
mock_ready=0
for i in $(seq 1 20); do
 if loopback_http http://127.0.0.1:56564/state > "$QA_EVIDENCE/mock-startup.json" 2>/dev/null && kill -0 "$M" && python -c 'import json,sys; s=json.load(sys.stdin); raise SystemExit(0 if s=={"kind":"coreqa-mock-v1","pid":int(sys.argv[1]),"active":0,"peak":0,"accepted":0,"received":0} else 1)' "$M" < "$QA_EVIDENCE/mock-startup.json"; then mock_ready=1;break;fi
 kill -0 "$M" || exit 2;sleep 0.2
done
[[ $mock_ready = 1 ]] || exit 2
start_app;snapshot_fixture > "$QA_EVIDENCE/fixture-after-target-start.json";cmp "$QA_EVIDENCE/fixture-before-target-start.json" "$QA_EVIDENCE/fixture-after-target-start.json"
if [[ -n ${QA_BOOTSTRAP_BINARY:-} ]];then timed 60s pg_dump "$SQL_DSN" --schema-only --no-owner --no-privileges > "$QA_EVIDENCE/schema-after.sql";diff -u "$QA_EVIDENCE/schema-before.sql" "$QA_EVIDENCE/schema-after.sql" > "$QA_EVIDENCE/schema-upgrade.diff" || [[ $? = 1 ]];fi
balance_snapshot(){ qpsql 12s -c 'SELECT id,quota,quota_paid,quota_bonus,quota_reward,used_quota FROM users WHERE id IN (5301,5302) ORDER BY id'; }
token_snapshot(){ qpsql 12s -c 'SELECT row_to_json(t) FROM (SELECT id,user_id,remain_quota,used_quota FROM tokens WHERE id IN (5401,5402) ORDER BY id)t'; }
balance_snapshot > "$QA_EVIDENCE/balances-before.csv";token_snapshot > "$QA_EVIDENCE/tokens-before.jsonl"
pricing_snapshot(){ qpsql 12s -c "SELECT row_to_json(t) FROM (SELECT key,value FROM options WHERE key IN ('ModelRatio','CompletionRatio','GroupRatio','GroupGroupRatio','ModelPrice','billing_setting.billing_mode') ORDER BY key)t"; }
pricing_snapshot > "$QA_EVIDENCE/pricing-options-before.jsonl"
python "$ROOT/ops/qa/core-upgrade/sample.py" "$QA_EVIDENCE/resources.jsonl" "$A" "$M" > "$QA_EVIDENCE/sampler.log" 2>&1 & S=$!
printf '%s\n' 'gateway_gomaxprocs=4 sql_pool_open=50 sql_pool_idle=20 pg_max_connections=100 redis_appendfsync=everysec memory_cache=true global_api_rpm=12000 log_db=shared mock_delay_ms=20 replicas=1 shadow_sink=disabled' "reservation_mode=${QA_RESERVATION_MODE:-off} post_client_drain_limit_seconds=$DRAIN_SECONDS" > "$QA_EVIDENCE/runtime-config.txt"
cat /proc/meminfo > "$QA_EVIDENCE/meminfo.txt";ulimit -a > "$QA_EVIDENCE/limits.txt";df -h "$QA_EVIDENCE" > "$QA_EVIDENCE/disk.txt"
LOAD_SECONDS=${QA_SECONDS:-1800};STREAM_SECONDS=${QA_STREAM_SECONDS:-120}
[[ $LOAD_SECONDS =~ ^[1-9][0-9]{0,4}$ && $STREAM_SECONDS =~ ^(0|[1-9][0-9]{0,3})$ ]] && (( LOAD_SECONDS<=14400 && STREAM_SECONDS<=3600 )) || exit 2
load_status=0
timed "$((LOAD_SECONDS+STREAM_SECONDS+90))s" python "$ROOT/ops/qa/core-upgrade/harness.py" load --fixture "$QA_EVIDENCE/fixture.private.json" --output "$QA_EVIDENCE/client.jsonl" --rpm "${QA_RPM:-3000}" --seconds "$LOAD_SECONDS" --stream-seconds "$STREAM_SECONDS" --control-rpm "${QA_CONTROL_RPM:-60}" --stop-file "$QA_EVIDENCE/STOP_REQUESTED" || load_status=$?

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
 projection=unknown;mock_sample='null'
 if (( SECONDS < deadline )); then
  remaining=$((deadline-SECONDS));sample_budget=$((remaining<12?remaining:12))
  (( sample_budget > 0 )) && projection=$(projection_count "${sample_budget}s") || projection=unknown
 fi
 if (( SECONDS < deadline )); then mock_sample=$(loopback_http http://127.0.0.1:56564/state) || mock_sample='null';fi
 if values=$(python - "$pending" "$projection" "$mock_sample" "$M" "$QA_EVIDENCE/drain.jsonl" <<'PY'
import json,sys,time
pending,projection,raw,mock_pid,path=sys.argv[1:]
try:
    mock=json.loads(raw)
except ValueError:
    mock=None
valid=isinstance(mock,dict) and mock.get('kind')=='coreqa-mock-v1' and mock.get('pid')==int(mock_pid) and all(type(mock.get(k)) is int and mock[k]>=0 for k in ('active','accepted','peak','received'))
with open(path,'a') as output:
    output.write(json.dumps({'wall':time.time(),'financial_and_log_pending':int(pending) if pending.isdecimal() else None,'projection_pending':int(projection) if projection.isdecimal() else None,'mock':mock if valid else None})+'\n')
if not valid or not pending.isdecimal() or not projection.isdecimal():
    raise SystemExit(2)
print(mock['accepted'],int(mock['received']==mock['accepted'] and mock['active']==0 and int(pending)==0 and int(projection)==0))
PY
 ); then
  read -r accepted quiet <<< "$values"
  if (( SECONDS < deadline )) && [[ $quiet = 1 ]] && kill -0 "$A" && kill -0 "$M"; then
   if [[ $accepted = "$prev_accepted" ]]; then ((ready_windows+=1));else ready_windows=1;fi
   prev_accepted=$accepted
   if (( ready_windows>=2 )); then drain_status=quiet_before_shutdown;break;fi
  else ready_windows=0;prev_accepted=-1;fi
 else ready_windows=0;prev_accepted=-1;fi
 sleep 1
done
stop_owned "$S" 5 sampler || true;S=0
gateway_status=0; stop_owned "$A" 165 gateway || gateway_status=$?;A=0
mock_final=$(loopback_http http://127.0.0.1:56564/state) || mock_final='null'
printf '%s\n' "$mock_final" > "$QA_EVIDENCE/mock-final.json"
mock_pid=$M
stop_owned "$M" 8 mock || true;M=0

export_status=0
(cd "$QA_EVIDENCE"; qpsql 120s <<'SQL'
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout='45s';
\o receipts.jsonl
SELECT row_to_json(t) FROM (SELECT request_id,user_id,token_id,source,state,actual_quota,pre_consumed,source_held,token_held,paid,bonus,reward,last_error_code,next_retry_at,settlement_log_retry_at,attempts FROM billing_finalizations ORDER BY request_id)t;
\o ledger.jsonl
SELECT row_to_json(t) FROM (SELECT l.id AS ledger_id,l.operation_id,o.idempotency_key,l.request_id,l.user_id,l.account,l.delta,o.operation,l.reference_type,l.reference_id,l.reason FROM balance_ledger l LEFT JOIN balance_ledger_operations o ON l.operation_id=o.id WHERE l.user_id IN (5301,5302) OR nullif(l.request_id,'') IS NOT NULL ORDER BY l.id)t;
\o usage.jsonl
SELECT row_to_json(t) FROM (SELECT id AS log_id,request_id,upstream_request_id,user_id,token_id,channel_id,quota,prompt_tokens,completion_tokens,type,model_name,"group",other FROM logs WHERE user_id IN (5301,5302) OR (type IN (2,5) AND nullif(request_id,'') IS NOT NULL) ORDER BY id)t;
\o pricing-options-after.jsonl
SELECT row_to_json(t) FROM (SELECT key,value FROM options WHERE key IN ('ModelRatio','CompletionRatio','GroupRatio','GroupGroupRatio','ModelPrice','billing_setting.billing_mode') ORDER BY key)t;
\o balances-after.csv
SELECT id,quota,quota_paid,quota_bonus,quota_reward,used_quota FROM users WHERE id IN (5301,5302) ORDER BY id;
\o tokens-after.jsonl
SELECT row_to_json(t) FROM (SELECT id,user_id,remain_quota,used_quota FROM tokens WHERE id IN (5401,5402) ORDER BY id)t;
\o unresolved-owners.jsonl
SELECT row_to_json(t) FROM (SELECT request_id,state,last_error_code,next_retry_at,settlement_log_retry_at,attempts FROM billing_finalizations WHERE state NOT IN ('settled','refunded','released') OR next_retry_at<>0 OR settlement_log_retry_at<>0 ORDER BY request_id)t;
\o pending-projection.jsonl
SELECT to_regclass('public.billing_projection_events') IS NOT NULL AS has_projection \gset
\if :has_projection
SELECT row_to_json(t) FROM (SELECT request_id,created_at FROM public.billing_projection_events WHERE delivered_at=0 ORDER BY request_id)t;
\endif
\o
COMMIT;
SQL
) || export_status=$?
timed 5s redis-cli -h 127.0.0.1 -p 56562 info persistence > "$QA_EVIDENCE/redis-persistence.txt" || true

rc=0
printf 'pre_shutdown=%s\nload_exit=%s\ngateway_exit=%s\nexport_exit=%s\n' "$drain_status" "$load_status" "$gateway_status" "$export_status" > "$QA_EVIDENCE/drain-status.txt"
if [[ $drain_status = quiet_before_shutdown && $load_status = 0 && $gateway_status = 0 && $export_status = 0 && ! -s "$QA_EVIDENCE/shutdown.txt" && -f "$QA_EVIDENCE/unresolved-owners.jsonl" && ! -s "$QA_EVIDENCE/unresolved-owners.jsonl" && -f "$QA_EVIDENCE/pending-projection.jsonl" && ! -s "$QA_EVIDENCE/pending-projection.jsonl" ]] && python - "$QA_EVIDENCE" "$prev_accepted" "$mock_pid" <<'PY'
import json,pathlib,sys
p=pathlib.Path(sys.argv[1]);accepted=int(sys.argv[2]);pid=int(sys.argv[3]);mock=json.loads((p/'mock-final.json').read_text());client=json.loads((p/'client.summary.json').read_text())
with (p/'upstream.jsonl').open() as evidence:
    rows=sum(bool(line.strip()) for line in evidence)
raise SystemExit(0 if client.get('active_after_drain')==0 and isinstance(mock,dict) and mock.get('kind')=='coreqa-mock-v1' and mock.get('pid')==pid and mock.get('active')==0 and mock.get('received')==mock.get('accepted')==accepted==rows else 1)
PY
then printf 'gate=drained\n' >> "$QA_EVIDENCE/drain-status.txt";else printf 'gate=not_drained\n' >> "$QA_EVIDENCE/drain-status.txt";rc=3;fi
if (( export_status != 0 )); then echo "Partial evidence: $QA_EVIDENCE";exit 3;fi
timed 120s python "$ROOT/ops/qa/core-upgrade/reconcile.py" "$QA_EVIDENCE" || rc=$?
timed 120s python "$ROOT/ops/qa/core-upgrade/summarize.py" "$QA_EVIDENCE" > "$QA_EVIDENCE/result-print.json"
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
