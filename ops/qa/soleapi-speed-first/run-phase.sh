#!/usr/bin/env bash
# All requests stay on loopback. Each phase requires a fresh evidence directory.
set -euo pipefail
REPO=${1:?repository}; FIXTURE=${2:?fixture JSON}; OUTPUT=${3:?phase evidence}; SECONDS_TO_RUN=${4:?arrival seconds}; STREAM_SECONDS=${5:?stream duration}; STATS=${6:-off}
[[ "$REPO" = /* && "$FIXTURE" = /* && "$OUTPUT" = /* && ( "$STATS" = off || "$STATS" = on ) ]] || exit 2
[[ ! -e "$OUTPUT" ]] || { printf '%s\n' 'Preserve previous phase evidence; choose a new directory.' >&2; exit 2; }
SCRIPT_DIR=$(cd -- "$(dirname -- "$0")" && pwd)
mkdir -m 700 -p -- "$OUTPUT"
MOCK_PID='' STAT_PID=''
cleanup() {
  if [[ -n "$STAT_PID" ]]; then kill -TERM "$STAT_PID" 2>/dev/null || true; wait "$STAT_PID" 2>/dev/null || true; fi
  if [[ -n "$MOCK_PID" ]]; then kill -TERM "$MOCK_PID" 2>/dev/null || true; wait "$MOCK_PID" 2>/dev/null || true; fi
}
trap cleanup EXIT INT TERM
SPEED_STREAM_SECONDS="$STREAM_SECONDS" "$REPO/ops/qa/soleapi-speed-first/load.sh" mock "$OUTPUT" > "$OUTPUT/mock.log" 2>&1 & MOCK_PID=$!
python3 - <<'PY'
import json, time, urllib.request
opener=urllib.request.build_opener(urllib.request.ProxyHandler({}))
for attempt in range(100):
    try:
        with opener.open('http://127.0.0.1:56564/state',timeout=.25) as response:
            if json.load(response).get('kind')=='coreqa-mock-v1': break
    except Exception: time.sleep(.05)
else: raise SystemExit('loopback mock did not become ready')
PY
if [[ "$STATS" = on ]]; then
  python3 "$SCRIPT_DIR/background-stat.py" --fixture "$FIXTURE" --output "$OUTPUT/stat.jsonl" --seconds "$SECONDS_TO_RUN" --load-clock "$OUTPUT/load-clock.json" > "$OUTPUT/stat.log" 2>&1 & STAT_PID=$!
fi
SPEED_SECONDS="$SECONDS_TO_RUN" SPEED_STREAM_SECONDS="$STREAM_SECONDS" SPEED_RPM=10000 SPEED_CONTROL_RPM=60 SPEED_LONG_EVERY="${SPEED_LONG_EVERY:-10}" SPEED_MAX_INFLIGHT=4096 \
  "$REPO/ops/qa/soleapi-speed-first/load.sh" load "$OUTPUT" "$FIXTURE" > "$OUTPUT/load.log" 2>&1
if [[ -n "$STAT_PID" ]]; then wait "$STAT_PID"; STAT_PID=''; fi
python3 "$REPO/ops/qa/soleapi-speed-first/summary.py" "$OUTPUT" > "$OUTPUT/summary.log"
printf '%s\n' "$OUTPUT/speed-summary.json"
