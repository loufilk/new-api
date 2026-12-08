#!/usr/bin/env bash
# All mode owns a fresh dependency fixture and every workload in this exec's
# network namespace. init/serve remain usable by an existing same-exec owner.
set -euo pipefail
MODE=${1:?all, init or serve}; shift
SCRIPT_DIR=$(cd -- "$(dirname -- "$0")" && pwd)
REPO=$(cd -- "$SCRIPT_DIR/../../.." && pwd)
BINARY=${1:?gateway binary}; SEED=${2:?seed binary}; PG_BIN=${3:?PostgreSQL bin}; EVIDENCE=${4:?evidence directory}
[[ "$BINARY" = /* && "$SEED" = /* && "$PG_BIN" = /* && "$EVIDENCE" = /* ]] || exit 2
mkdir -p -- "$EVIDENCE/logs"
umask 077
if [[ ! -e "$EVIDENCE/session-secret.private" ]]; then python3 -c 'import secrets; print(secrets.token_hex(32))' > "$EVIDENCE/session-secret.private"; fi
QA_SESSION_SECRET=$(cat "$EVIDENCE/session-secret.private")
SQL_DSN='postgres://qa@127.0.0.1:56561/coreupgrade?sslmode=disable'
APP_ENV=(env -i PATH="$PATH" LD_LIBRARY_PATH="${LD_LIBRARY_PATH:-}" SQL_DSN="$SQL_DSN" LOG_SQL_DSN="$SQL_DSN" BILLING_MODE=speed_first SESSION_SECRET="$QA_SESSION_SECRET" SESSION_COOKIE_SECURE=false REDIS_CONN_STRING='redis://127.0.0.1:56562/0' NODE_TYPE=master NODE_NAME=speedqa-combined HTTP_BIND_ADDRESS=127.0.0.1 PORT=56563 SQL_MAX_OPEN_CONNS=50 SQL_MAX_IDLE_CONNS=20 LOG_SQL_MAX_OPEN_CONNS=8 LOG_SQL_MAX_IDLE_CONNS=4 GOMAXPROCS=4 GIN_MODE=release GLOBAL_API_RATE_LIMIT=20000 GLOBAL_API_RATE_LIMIT_DURATION=60 TRUSTED_PROXIES=none MEMORY_CACHE_ENABLED=true SHUTDOWN_TIMEOUT_SECONDS=180)
APP_ENV+=(SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS="${SPEED_BILLING_OUTPUT_ESTIMATE_TOKENS:-131072}")
cd -- "$EVIDENCE"
case "$MODE" in
  all)
    REDIS_BIN=${5:?Redis bin for all mode}
    GO_TOOL=${6:?Go binary for all mode}
    [[ "$REDIS_BIN" = /* && ! -e "$EVIDENCE/dependencies" && ! -e "$EVIDENCE/fixture.private.json" ]] || exit 2
    [[ -z $(git -C "$REPO" status --porcelain) ]] || { printf '%s\n' 'Integrated source must be clean before the consolidated run.' >&2; exit 2; }
    REVISION=$(git -C "$REPO" rev-parse HEAD)
    "$GO_TOOL" version -m "$BINARY" > "$EVIDENCE/gateway-build-info.txt"
    "$GO_TOOL" version -m "$SEED" > "$EVIDENCE/seed-build-info.txt"
    python3 - "$REVISION" "$EVIDENCE/gateway-build-info.txt" "$EVIDENCE/seed-build-info.txt" <<'PY'
import pathlib, sys
for name in sys.argv[2:]:
    value=pathlib.Path(name).read_text()
    if 'vcs.revision='+sys.argv[1] not in value or 'vcs.modified=false' not in value:
        raise SystemExit('Binary provenance must match the current clean source')
PY
    FD_HARD_LIMIT=$(ulimit -Hn)
    FD_TARGET=65536
    if [[ "$FD_HARD_LIMIT" != unlimited && "$FD_HARD_LIMIT" -lt "$FD_TARGET" ]]; then FD_TARGET=$FD_HARD_LIMIT; fi
    ulimit -Sn "$FD_TARGET"
    printf 'soft_open_files=%s\nhard_open_files=%s\n' "$(ulimit -Sn)" "$FD_HARD_LIMIT" > "$EVIDENCE/fd-limits.txt"
    LONG_EVERY=10
    if [[ "$FD_TARGET" -lt 8192 ]]; then LONG_EVERY=20; fi
    export PATH="$PG_BIN:$REDIS_BIN:$PATH"
    GATEWAY_PID='' DEPENDENCIES_STARTED=0
    stop_gateway() {
      [[ -n "$GATEWAY_PID" ]] || return 0
      local gateway_pid=$GATEWAY_PID gateway_exit=0 gateway_term_sent=false
      local gateway_timed_out=false gateway_kill_sent=false gateway_kill_failed=false attempt
      if kill -TERM "$gateway_pid" 2>/dev/null; then gateway_term_sent=true; fi
      for ((attempt=0; attempt<360; attempt++)); do
        if ! kill -0 "$gateway_pid" 2>/dev/null; then break; fi
        sleep .5
      done
      if kill -0 "$gateway_pid" 2>/dev/null; then
        gateway_timed_out=true
        if kill -KILL "$gateway_pid" 2>/dev/null; then
          gateway_kill_sent=true
        elif kill -0 "$gateway_pid" 2>/dev/null; then
          gateway_kill_failed=true
        fi
      fi
      if [[ "$gateway_kill_failed" = true ]]; then
        gateway_exit=125
      elif wait "$gateway_pid"; then
        gateway_exit=0
      else
        gateway_exit=$?
      fi
      GATEWAY_PID=''
      python3 - "$EVIDENCE/gateway-shutdown.json" "$gateway_pid" "$gateway_exit" "$gateway_term_sent" "$gateway_timed_out" "$gateway_kill_sent" "$gateway_kill_failed" <<'PY' || return 1
import json, pathlib, sys
path,pid,code,term,timed_out,killed,kill_failed=sys.argv[1:]
record={'pid':int(pid),'exit_code':int(code),'term_sent':term=='true','timeout_seconds':180,
        'timed_out':timed_out=='true','kill_sent':killed=='true','kill_failed':kill_failed=='true'}
record['passed']=record['exit_code']==0 and not record['timed_out'] and not record['kill_failed']
pathlib.Path(path).write_text(json.dumps(record,indent=2)+'\n')
PY
      if [[ "$gateway_timed_out" = true ]]; then return 124; fi
      return "$gateway_exit"
    }
    cleanup_all() {
      local original_exit=$? gateway_cleanup_exit=0 fixture_cleanup_exit=0 final_exit
      trap - EXIT INT TERM
      if stop_gateway; then gateway_cleanup_exit=0; else gateway_cleanup_exit=$?; fi
      if [[ "$DEPENDENCIES_STARTED" = 1 ]]; then
        if "$REPO/ops/qa/soleapi-speed-first/fixture.sh" stop --data-dir "$EVIDENCE/dependencies" --pg-bin "$PG_BIN" --redis-bin "$REDIS_BIN" >> "$EVIDENCE/fixture-stop.log" 2>&1; then
          fixture_cleanup_exit=0
        else
          fixture_cleanup_exit=$?
        fi
      fi
      final_exit=$original_exit
      if [[ "$final_exit" = 0 && "$gateway_cleanup_exit" != 0 ]]; then final_exit=$gateway_cleanup_exit; fi
      if [[ "$final_exit" = 0 && "$fixture_cleanup_exit" != 0 ]]; then final_exit=$fixture_cleanup_exit; fi
      python3 - "$EVIDENCE/supervisor-shutdown.json" "$original_exit" "$gateway_cleanup_exit" "$fixture_cleanup_exit" "$final_exit" <<'PY' || final_exit=1
import json, pathlib, sys
path,original,gateway,fixture,final=sys.argv[1:]
pathlib.Path(path).write_text(json.dumps({'workload_exit_code':int(original),'gateway_cleanup_exit_code':int(gateway),
    'fixture_cleanup_exit_code':int(fixture),'supervisor_exit_code':int(final)},indent=2)+'\n')
PY
      if [[ "$final_exit" = 0 ]]; then printf '%s\n' "Completed loopback performance evidence: $EVIDENCE"; fi
      exit "$final_exit"
    }
    trap cleanup_all EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    "$REPO/ops/qa/soleapi-speed-first/fixture.sh" start --data-dir "$EVIDENCE/dependencies" --pg-bin "$PG_BIN" --redis-bin "$REDIS_BIN" > "$EVIDENCE/fixture-start.log" 2>&1
    DEPENDENCIES_STARTED=1
    bash "$SCRIPT_DIR/run.sh" init "$BINARY" "$SEED" "$PG_BIN" "$EVIDENCE"
    python3 "$SCRIPT_DIR/accounting-snapshot.py" --pg-bin "$PG_BIN" --output "$EVIDENCE/before.json"
    bash "$SCRIPT_DIR/run.sh" serve "$BINARY" "$SEED" "$PG_BIN" "$EVIDENCE" & GATEWAY_PID=$!
    python3 - <<'PY'
import json, time, urllib.request
opener=urllib.request.build_opener(urllib.request.ProxyHandler({}))
for attempt in range(240):
    try:
        with opener.open('http://127.0.0.1:56563/api/readyz',timeout=.25) as response:
            if response.status==200 and json.load(response).get('success') is True: break
    except Exception: time.sleep(.25)
else: raise SystemExit('loopback gateway did not become ready')
PY
    python3 "$SCRIPT_DIR/status-snapshot.py" --fixture "$EVIDENCE/fixture.private.json" --output "$EVIDENCE/status-before.json"
    printf '%s\n' 'Starting first 60 s at hot 10000 RPM + control 60 RPM, 10% 2 s streams'
    bash "$SCRIPT_DIR/run-phase.sh" "$REPO" "$EVIDENCE/fixture.private.json" "$EVIDENCE/phase60" 60 2 off
    python3 "$SCRIPT_DIR/status-snapshot.py" --fixture "$EVIDENCE/fixture.private.json" --output "$EVIDENCE/status-after60.json" --wait-drain
    python3 "$SCRIPT_DIR/accounting-snapshot.py" --pg-bin "$PG_BIN" --output "$EVIDENCE/after60.json"
    python3 - "$EVIDENCE/phase60/client.summary.json" <<'PY'
import json, sys
value=json.load(open(sys.argv[1]))
if value['planned']!=10060 or value['outcomes']!={'success':10060} or value['retry_count'] or value['unissued_after_stop']:
    raise SystemExit('First phase did not deliver all 10060 original requests; evidence retained, long phase stopped')
print('First phase delivered all 10060 original requests; starting long-stream phase')
PY
    [[ "$FD_TARGET" -ge 4096 ]] || { printf '%s\n' 'First phase complete; 120 s streams require a hard fd limit of at least 4096.' >&2; exit 2; }
    printf 'Starting 300 s at hot 10000 RPM + control 60 RPM, one in %s requests a 120 s stream, one user stat request per second\n' "$LONG_EVERY"
    SPEED_LONG_EVERY="$LONG_EVERY" bash "$SCRIPT_DIR/run-phase.sh" "$REPO" "$EVIDENCE/fixture.private.json" "$EVIDENCE/phase300" 300 120 on
    python3 - "$EVIDENCE/phase300" <<'PY'
import json, pathlib, sys
directory=pathlib.Path(sys.argv[1])
load=json.loads((directory/'client.summary.json').read_text())
stats=json.loads((directory/'stat.summary.json').read_text())
checks={
    'planned_50300':load.get('planned')==50300,
    'first_success_50300':load.get('outcomes')=={'success':50300},
    'no_retries':load.get('retry_count')==0,
    'no_unissued_requests':load.get('unissued_after_stop')==0,
    'not_interrupted':load.get('interrupted') is False,
    'client_drained':load.get('active_after_drain')==0,
    'stats_planned_300':stats.get('planned')==300,
    'stats_completed_300':stats.get('completed')==300,
    'stats_success_300':stats.get('successful')==300,
    'stats_http_200':stats.get('statuses')=={'200':300},
    'stats_no_errors':stats.get('errors')=={},
}
passed=all(checks.values())
(directory/'validation.json').write_text(json.dumps({'passed':passed,'checks':checks},indent=2)+'\n')
if not passed: raise SystemExit('Long phase load/stat validation failed; original evidence retained')
PY
    python3 "$SCRIPT_DIR/status-snapshot.py" --fixture "$EVIDENCE/fixture.private.json" --output "$EVIDENCE/status-after300.json" --wait-drain
    stop_gateway
    python3 "$SCRIPT_DIR/accounting-snapshot.py" --pg-bin "$PG_BIN" --output "$EVIDENCE/after300.json"
    "$REDIS_BIN/redis-cli" -h 127.0.0.1 -p 56562 --json XLEN newapi:speed:settle:pending > "$EVIDENCE/stream-length.json"
    "$REDIS_BIN/redis-cli" -h 127.0.0.1 -p 56562 --json XPENDING newapi:speed:settle:pending settle-workers > "$EVIDENCE/stream-pending.json"
    "$REDIS_BIN/redis-cli" -h 127.0.0.1 -p 56562 --json XLEN newapi:speed:settle:pending:dead > "$EVIDENCE/dead-letter-length.json"
    python3 - "$EVIDENCE" <<'PY'
import json, pathlib, sys
directory=pathlib.Path(sys.argv[1])
length=json.loads((directory/'stream-length.json').read_text())
pending=json.loads((directory/'stream-pending.json').read_text())
dead=json.loads((directory/'dead-letter-length.json').read_text())
checks={'stream_length_zero':type(length) is int and length==0,
        'pending_zero':isinstance(pending,list) and len(pending)==4 and type(pending[0]) is int and pending[0]==0,
        'dead_letter_length_zero':type(dead) is int and dead==0}
passed=all(checks.values())
(directory/'redis-validation.json').write_text(json.dumps({'passed':passed,'checks':checks},indent=2)+'\n')
if not passed: raise SystemExit('Final Redis queues are not empty; snapshots retained')
PY
    python3 "$SCRIPT_DIR/archive-evidence.py" "$EVIDENCE" > "$EVIDENCE/compression.log"
    ;;
  init)
    [[ ! -e "$EVIDENCE/fixture.private.json" ]] || { printf '%s\n' 'Fixture already exists; use serve.' >&2; exit 2; }
    "${APP_ENV[@]}" CORE_IM21_MIGRATION_MODE=migrate "$BINARY" --log-dir "$EVIDENCE/migration-logs" > "$EVIDENCE/migration.log" 2>&1
    env -i PATH="$PATH" LD_LIBRARY_PATH="${LD_LIBRARY_PATH:-}" SQL_DSN="$SQL_DSN" QA_RESERVATION_MODE=off "$SEED" "$EVIDENCE/fixture.private.json" > "$EVIDENCE/seed.log" 2>&1
    python3 "$SCRIPT_DIR/seed-dashboard.py" --pg-bin "$PG_BIN" --fixture "$EVIDENCE/fixture.private.json"
    git -C "$REPO" rev-parse HEAD > "$EVIDENCE/source-commit.txt"
    sha256sum "$BINARY" "$SEED" > "$EVIDENCE/binaries.sha256"
    ;;
  serve)
    [[ -f "$EVIDENCE/fixture.private.json" ]] || exit 2
    exec "${APP_ENV[@]}" "$BINARY" --port 56563 --log-dir "$EVIDENCE/logs" >> "$EVIDENCE/gateway.log" 2>&1
    ;;
  *) exit 2 ;;
esac
