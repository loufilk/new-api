#!/usr/bin/env bash
# Creates an owned loopback PG cluster; does not use an inherited SQL_DSN.
set -euo pipefail
: "${PG_BIN:?set PG_BIN to the PostgreSQL 18.6 bin directory}"
: "${PG_SHARE:?set PG_SHARE to its share directory}"
export GOTELEMETRY=off
if [[ -n "$(git status --porcelain)" ]]; then echo 'Run from a clean, committed tree.' >&2; exit 2; fi
EVIDENCE_DIR=${DATA_QA_EVIDENCE_DIR:-${TMPDIR:-/tmp}}
QA=$(mktemp -d "$EVIDENCE_DIR/newapi-data-layer-XXXXXX")
LIVE=$(mktemp -d "${TMPDIR:-/tmp}/newapi-data-layer-live-XXXXXX")
PORT=${DATA_QA_PORT:-56571}
STARTED=0
cleanup() {
  if [[ $STARTED = 1 ]]; then "$PG_BIN/pg_ctl" -D "$LIVE/db" -m fast -w stop >> "$QA/cluster.log" 2>&1 || true; fi
  printf 'Evidence: %s\n' "$QA"
}
trap cleanup EXIT
{
  git rev-parse HEAD
  git rev-parse HEAD^{tree}
  go version
  "$PG_BIN/postgres" --version
  sha256sum ops/upgrade/data/test-data-layer.sh
} > "$QA/source.txt"
"$PG_BIN/initdb" -D "$LIVE/db" -L "$PG_SHARE" -U dataqa -A trust --no-locale --encoding=UTF8 > "$QA/init.log"
"$PG_BIN/pg_ctl" -D "$LIVE/db" -l "$QA/postgres.log" -o "-p $PORT -h 127.0.0.1 -c unix_socket_directories=" -w start >> "$QA/cluster.log"
STARTED=1
for db in serviceqa controllerqa modelqa clifresh; do "$PG_BIN/createdb" -h127.0.0.1 -p"$PORT" -Udataqa "$db"; done
BASE="postgres://dataqa@127.0.0.1:$PORT"
"$PG_BIN/psql" "$BASE/serviceqa?sslmode=disable" -c 'SHOW server_version; SHOW fsync; SHOW synchronous_commit; SHOW full_page_writes;' > "$QA/durability.txt"
[[ $(grep -c '^ on$' "$QA/durability.txt") = 3 ]]
FLAGS=(); if [[ ${DATA_QA_RACE:-false} = true ]]; then FLAGS+=(-race); fi
TEST_SERVICE_POSTGRES_DSN="$BASE/serviceqa?sslmode=disable" go test "${FLAGS[@]}" ./service -run '^(TestSelfLogStat|TestBillingShadowProjectionPostgres)' -count=1 -v > "$QA/service.txt" 2>&1
AUDIT_POSTGRES_DSN="$BASE/controllerqa?sslmode=disable" go test "${FLAGS[@]}" ./controller -run '^TestSelfLogStat' -count=1 -v > "$QA/controller.txt" 2>&1
TEST_MODEL_POSTGRES_DSN="$BASE/modelqa?sslmode=disable" go test "${FLAGS[@]}" ./model -run '^TestBillingProjection' -count=1 -v > "$QA/model.txt" 2>&1
go build -o "$QA/billing-projection" ./cmd/billing-projection
export SQL_DSN="$BASE/clifresh?sslmode=disable"
"$QA/billing-projection" -mode migrate > "$QA/cli.txt"
"$QA/billing-projection" -mode migrate >> "$QA/cli.txt"
"$QA/billing-projection" -mode inspect >> "$QA/cli.txt"
# Seed exactly one synthetic event and corresponding owner for CLI + SQL tests;
# normal financial integration and rollback are checked in service tests.
"$PG_BIN/psql" "$SQL_DSN" -v ON_ERROR_STOP=1 > "$QA/cli-fixture.txt" <<'SQL'
CREATE TABLE billing_finalizations (request_id text PRIMARY KEY, state text, user_id bigint, token_id bigint, source text, actual_quota bigint);
INSERT INTO billing_finalizations VALUES ('shadow-cli-fixture','settled',99001,99201,'wallet',19);
INSERT INTO billing_projection_events
(request_id,user_id,token_id,source,actual_quota,settled_at,version,payload_hash,created_at)
VALUES ('shadow-cli-fixture',99001,99201,'wallet',19,1764547501,1,
  encode(sha256(convert_to('[1,"shadow-cli-fixture",99001,99201,"wallet",19,1764547501]','UTF8')),'hex'),1764547501);
SQL
"$QA/billing-projection" -mode once >> "$QA/cli.txt"
"$QA/billing-projection" -mode once >> "$QA/cli.txt"
"$QA/billing-projection" -mode inspect >> "$QA/cli.txt"
grep -Fq '{"processed":1}' "$QA/cli.txt"
grep -Fq '{"processed":0}' "$QA/cli.txt"
grep -Fq '{"pending":0,"delivered":1' "$QA/cli.txt"
"$PG_BIN/psql" "$SQL_DSN" -qAt -f ops/upgrade/data/reconcile-projection.sql > "$QA/reconciliation.txt"
[[ $(grep -c '^0$' "$QA/reconciliation.txt") = 4 ]]
"$PG_BIN/psql" "$SQL_DSN" -v ON_ERROR_STOP=1 -c 'UPDATE billing_projection_buckets SET total_quota = 20' >> "$QA/cli-fixture.txt"
"$PG_BIN/psql" "$SQL_DSN" -qAt -f ops/upgrade/data/reconcile-projection.sql > "$QA/reconciliation-red.txt"
[[ $(grep -c '^0$' "$QA/reconciliation-red.txt") = 3 && $(tail -1 "$QA/reconciliation-red.txt") = 1 ]]
"$PG_BIN/psql" "$BASE/serviceqa?sslmode=disable" -f ops/upgrade/data/pg-preflight.sql > "$QA/preflight.txt"
(cd "$QA"; sha256sum *.txt billing-projection > SHA256SUMS)
printf 'PASS: cache, HTTP authorization, atomic settlement outbox, concurrent projection, CLI and nonempty reconciliation red/green\n'
