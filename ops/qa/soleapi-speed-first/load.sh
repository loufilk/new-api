#!/usr/bin/env bash
# Reuse the owned mock and open-loop driver, including its no-retry contract.
set -euo pipefail
SCRIPT_DIR=$(cd -- "$(dirname -- "$0")" && pwd)
HARNESS="$SCRIPT_DIR/../core-upgrade/harness.py"
MODE=${1:?mock or load required}
OUTPUT=${2:?absolute evidence directory required}
[[ "$OUTPUT" = /* ]] || exit 2
mkdir -p -- "$OUTPUT"
case "$MODE" in
  mock)
    exec python3 "$HARNESS" mock --output "$OUTPUT/mock.jsonl" --delay-ms "${SPEED_MOCK_DELAY_MS:-20}" --stream-seconds "${SPEED_STREAM_SECONDS:-2}"
    ;;
  load)
    FIXTURE_JSON=${3:?synthetic fixture JSON required}
    exec python3 "$HARNESS" load --fixture "$FIXTURE_JSON" --output "$OUTPUT/client.jsonl" \
      --rpm "${SPEED_RPM:-10000}" --control-rpm "${SPEED_CONTROL_RPM:-60}" \
      --seconds "${SPEED_SECONDS:-60}" --stream-seconds "${SPEED_STREAM_SECONDS:-2}" \
      --long-every "${SPEED_LONG_EVERY:-10}" --max-inflight "${SPEED_MAX_INFLIGHT:-4096}" --max-schedule-lag-ms "${SPEED_MAX_SCHEDULE_LAG_MS:-500}" \
      --max-output-tokens "${SPEED_REQUEST_MAX_OUTPUT_TOKENS:-16}"
    ;;
  *) printf '%s\n' 'Usage: load.sh mock OUTPUT | load OUTPUT FIXTURE_JSON' >&2; exit 2 ;;
esac
