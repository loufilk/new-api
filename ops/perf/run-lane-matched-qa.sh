#!/usr/bin/env bash
set -euo pipefail
# Each invocation uses a new empty loopback enterprise_lane_* database.
# Caller provisions it and passes a DSN; this script never changes a DB engine.
: "${TEST_ENTERPRISE_LANE_MATCHED_POSTGRES_DSN:?empty isolated loopback enterprise_lane_* database required}"
: "${LANE_QA_PG_VERSION:?exact PostgreSQL server_version_num, 180006 or 190000}"
: "${LANE_QA_OUTPUT:?absolute output JSON path required}"
GO=${GO:-go}
root=$(git rev-parse --show-toplevel)
cd "$root"
mkdir -p "$(dirname "$LANE_QA_OUTPUT")"
{
 git rev-parse HEAD
 git diff --binary
 "$GO" version
 sha256sum router/enterprise_lane_matched_perf_postgres_test.go ops/perf/run-lane-matched-qa.sh
} > "$LANE_QA_OUTPUT.source.txt"
"$GO" test -p "${GO_BUILD_PARALLELISM:-2}" -tags 'api_only enterprise_lane_lab' ./router \
 -run '^TestEnterpriseLaneMatchedHTTPPostgres$' -count=1 -v -timeout="${LANE_QA_TIMEOUT:-40m}" \
 2>&1 | tee "$LANE_QA_OUTPUT.test.log"
test -s "$LANE_QA_OUTPUT"
! grep -q -- '--- SKIP:' "$LANE_QA_OUTPUT.test.log"
