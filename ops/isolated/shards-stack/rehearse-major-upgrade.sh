#!/usr/bin/env bash
# Infra-only PG18 -> PG19 dump/restore rehearsal with generated synthetic data.
# Does not inspect a production backup and is NOT application/schema acceptance.
set -Eeuo pipefail
: "${LAB_PG18_BIN:?} ${LAB_PG19_BIN:?}"
base=$(cd "$(dirname "$0")" && pwd)
parent=${LAB_WORK_ROOT:-/tmp}
[[ $parent = /* && -d $parent && -w $parent ]] || exit 2
out=$(mktemp -d "$parent/newapi-pg-major-rehearsal.XXXXXXXX")
export LAB_UPGRADE_EVIDENCE="$out"
cat > "$out/seed.sh" <<'SCRIPT'
#!/usr/bin/env bash
set -euo pipefail
dsn="postgres://postgres@127.0.0.1:$LAB_PG_PORT/runtime_compat?sslmode=disable"
"$LAB_PG_BIN/psql" "$dsn" -X -v ON_ERROR_STOP=1 <<'SQL'
CREATE TABLE probe_report (request_id text PRIMARY KEY, username text, model_name text, use_group text, node_name text, quota bigint CHECK(quota>=0));
INSERT INTO probe_report SELECT 'synthetic-'||i,repeat('u',80)||i,repeat('m',80)||i,repeat('g',80)||i,repeat('n',80)||i,9007199254740991+i FROM generate_series(1,1000) i;
CREATE TABLE probe_wallet (id bigint PRIMARY KEY, available bigint NOT NULL, reserved bigint NOT NULL);
INSERT INTO probe_wallet VALUES (1,9007199254740991,1000000);
CREATE TABLE probe_key (id bigint PRIMARY KEY, owner_id bigint REFERENCES probe_wallet(id), state text, grants jsonb);
INSERT INTO probe_key VALUES (1,1,'enabled','{"groups":["合成测试"],"models":["synthetic-only"]}');
SQL
"$LAB_PG_BIN/psql" "$dsn" -X -At -c 'SELECT row_to_json(t) FROM (SELECT * FROM probe_report ORDER BY request_id) t; SELECT row_to_json(t) FROM (SELECT * FROM probe_wallet ORDER BY id) t; SELECT row_to_json(t) FROM (SELECT * FROM probe_key ORDER BY id) t;' > "$LAB_UPGRADE_EVIDENCE/before.jsonl"
# New-major pg_dump is used against the old server. The dump never references a live DB.
LD_LIBRARY_PATH="${LAB_PG19_LIB:-}" "$LAB_PG19_BIN/pg_dump" "$dsn" -Fc -f "$LAB_UPGRADE_EVIDENCE/synthetic.dump"
cp "$LAB_ROOT/postgres-runtime.txt" "$LAB_UPGRADE_EVIDENCE/source-runtime.txt"
SCRIPT
cat > "$out/restore.sh" <<'SCRIPT'
#!/usr/bin/env bash
set -euo pipefail
dsn="postgres://postgres@127.0.0.1:$LAB_PG_PORT/runtime_compat?sslmode=disable"
start=$(date +%s%N)
"$LAB_PG_BIN/pg_restore" --exit-on-error --no-owner --dbname="$dsn" "$LAB_UPGRADE_EVIDENCE/synthetic.dump"
end=$(date +%s%N)
echo "$(( (end-start)/1000000 ))" > "$LAB_UPGRADE_EVIDENCE/restore-ms.txt"
"$LAB_PG_BIN/psql" "$dsn" -X -At -v ON_ERROR_STOP=1 -c 'SELECT row_to_json(t) FROM (SELECT * FROM probe_report ORDER BY request_id) t; SELECT row_to_json(t) FROM (SELECT * FROM probe_wallet ORDER BY id) t; SELECT row_to_json(t) FROM (SELECT * FROM probe_key ORDER BY id) t;' > "$LAB_UPGRADE_EVIDENCE/after.jsonl"
"$LAB_PG_BIN/psql" "$dsn" -X -At -c "SELECT column_name,data_type FROM information_schema.columns WHERE table_name='probe_report' ORDER BY ordinal_position; SELECT count(*),min(length(username)),min(length(model_name)),min(length(use_group)),min(length(node_name)),sum(quota) FROM probe_report;" > "$LAB_UPGRADE_EVIDENCE/types-and-totals.txt"
cp "$LAB_ROOT/postgres-runtime.txt" "$LAB_UPGRADE_EVIDENCE/target-runtime.txt"
cmp "$LAB_UPGRADE_EVIDENCE/before.jsonl" "$LAB_UPGRADE_EVIDENCE/after.jsonl"
SCRIPT
LAB_PG_BIN="$LAB_PG18_BIN" LAB_PG_LIB="${LAB_PG18_LIB:-}" LAB_DATABASES=runtime_compat LAB_REDIS_BIN= "$base/run-native.sh" -- bash "$out/seed.sh"
LAB_PG_BIN="$LAB_PG19_BIN" LAB_PG_LIB="${LAB_PG19_LIB:-}" LAB_DATABASES=runtime_compat LAB_REDIS_BIN= "$base/run-native.sh" -- bash "$out/restore.sh"
sha256sum "$out/before.jsonl" "$out/after.jsonl" "$out/synthetic.dump" > "$out/SHA256SUMS"
printf 'Synthetic major-version dump/restore PASS, not a production migration timing: %s\n' "$out"
