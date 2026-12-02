#!/usr/bin/env bash
# Run under ops/isolated/shards-stack/run-native.sh (one service namespace).
# Precompile BOTH test executables before this measured phase. This is not a
# production runner or a claim that the ordinary/sitewide build routes lanes.
set -Eeuo pipefail
: "${BASELINE_BIN:?compiled baseline router test binary required}"
: "${CANDIDATE_BIN:?compiled candidate router test binary required}"
: "${BASELINE_SOURCE_SHA:?exact baseline source commit required}"
: "${CANDIDATE_SOURCE_SHA:?exact candidate source commit required}"
: "${PAIR_OUTPUT:?evidence directory required}"
: "${LAB_PG_BIN:?native PostgreSQL binary directory required}"
: "${LAB_PG_PORT:?native runner port required}"
: "${LANE_QA_PG_VERSION:?exact tested server_version_num required}"
[[ $BASELINE_SOURCE_SHA =~ ^[a-f0-9]{40}$ && $CANDIDATE_SOURCE_SHA =~ ^[a-f0-9]{40}$ ]] || exit 2
[[ -x $BASELINE_BIN && -x $CANDIDATE_BIN && $LAB_PG_PORT =~ ^[0-9]+$ ]] || exit 2
mkdir -p "$PAIR_OUTPUT"
{
 printf 'baseline_source=%s\ncandidate_source=%s\n' "$BASELINE_SOURCE_SHA" "$CANDIDATE_SOURCE_SHA"
 sha256sum "$BASELINE_BIN" "$CANDIDATE_BIN" "$0"
 printf 'GOMAXPROCS=%s\n' "${GOMAXPROCS:-runtime default}"
 uname -a
 grep -E '^MemTotal:|^MemAvailable:' /proc/meminfo
 getconf _NPROCESSORS_ONLN
 df -T "$PAIR_OUTPUT" "${LAB_ROOT:-$PAIR_OUTPUT}"
} > "$PAIR_OUTPUT/manifest.txt"
failed=0
for rpm in ${PAIR_RATES:-500 2000 5000 10000}; do
 [[ $rpm =~ ^[0-9]+$ ]] || exit 2
 # Counterbalanced order by tier, fresh database per leg, no replay/repair.
 order='baseline:16 candidate:16 candidate:32 baseline:32'
 if (( rpm == 2000 || rpm == 10000 )); then order='candidate:32 baseline:32 baseline:16 candidate:16'; fi
 for leg in $order; do
  label=${leg%:*}; lanes=${leg#*:}
  bin=$BASELINE_BIN; [[ $label == baseline ]] || bin=$CANDIDATE_BIN
  db="enterprise_lane_${label}_${lanes}_${rpm}"
  "$LAB_PG_BIN/createdb" -h 127.0.0.1 -p "$LAB_PG_PORT" -U postgres "$db"
  export TEST_ENTERPRISE_LANE_MATCHED_POSTGRES_DSN="postgres://postgres@127.0.0.1:$LAB_PG_PORT/$db?sslmode=disable"
  export LANE_QA_COUNT="$lanes" LANE_QA_RPM="$rpm" LANE_QA_SECONDS="${PAIR_SECONDS:-30}"
  export LANE_QA_OUTPUT="$PAIR_OUTPUT/$label-$lanes-$rpm.json"
  printf 'START %s lanes=%s rpm=%s utc=%s\n' "$label" "$lanes" "$rpm" "$(date -u +%FT%TZ)" | tee -a "$PAIR_OUTPUT/progress.log"
  rc=0
  "$bin" -test.run='^TestEnterpriseLaneMatchedHTTPPostgres$' -test.count=1 -test.v -test.timeout=40m > "$LANE_QA_OUTPUT.test.log" 2>&1 || rc=$?
  if [[ ! -s $LANE_QA_OUTPUT ]] || grep -q -- '--- SKIP:' "$LANE_QA_OUTPUT.test.log"; then rc=1; fi
  printf 'END %s lanes=%s rpm=%s exit=%s utc=%s\n' "$label" "$lanes" "$rpm" "$rc" "$(date -u +%FT%TZ)" | tee -a "$PAIR_OUTPUT/progress.log"
  echo "$rc" > "$LANE_QA_OUTPUT.exit"
  (( rc == 0 )) || failed=1
 done
 # Finish the matching tier for every leg, then stop escalation on any failure.
 (( failed == 0 )) || break
done
exit "$failed"
