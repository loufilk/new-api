#!/usr/bin/env bash
# Optional existing audit/log sink compatibility fixture. Not a lane outbox.
set -Eeuo pipefail
: "${LAB_CLICKHOUSE_BIN:?absolute clickhouse binary path}"
[[ $LAB_CLICKHOUSE_BIN = /* && -x $LAB_CLICKHOUSE_BIN && ${1:-} == -- && $# -gt 1 ]] || exit 2
shift
"$LAB_CLICKHOUSE_BIN" --version | grep -q '26.9.42.15' || { echo 'Wrong ClickHouse version' >&2; exit 2; }
parent=${LAB_WORK_ROOT:-/tmp}
[[ $parent = /* && -d $parent && -w $parent ]] || exit 2
root=$(mktemp -d "$parent/newapi-clickhouse-lab.XXXXXXXX")
export LAB_CLICKHOUSE_ROOT="$root"
findmnt -T "$root" -o TARGET,FSTYPE,OPTIONS > "$root/filesystem.txt" 2>/dev/null || true
pid=
cleanup() {
 rc=$?; trap - EXIT INT TERM
 [[ -z $pid ]] || kill -TERM "$pid" 2>/dev/null || true
 [[ -z $pid ]] || wait "$pid" 2>/dev/null || true
 echo "$rc" > "$root/exit-code.txt"
 echo "ClickHouse fixture stopped; evidence retained: $root (exit=$rc)" >&2
 exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir "$root/data" "$root/tmp" "$root/user_files"
cat > "$root/config.xml" <<XML
<clickhouse>
 <logger><level>warning</level><log>$root/server.log</log><errorlog>$root/error.log</errorlog><size>10M</size><count>2</count></logger>
 <listen_host>127.0.0.1</listen_host><http_port>58123</http_port><tcp_port>59000</tcp_port>
 <path>$root/data/</path><tmp_path>$root/tmp/</tmp_path><user_files_path>$root/user_files/</user_files_path>
 <mark_cache_size>67108864</mark_cache_size><uncompressed_cache_size>33554432</uncompressed_cache_size>
 <max_server_memory_usage>1073741824</max_server_memory_usage><background_schedule_pool_size>8</background_schedule_pool_size>
 <background_buffer_flush_schedule_pool_size>2</background_buffer_flush_schedule_pool_size><background_message_broker_schedule_pool_size>2</background_message_broker_schedule_pool_size><background_distributed_schedule_pool_size>2</background_distributed_schedule_pool_size>
 <profiles><default><max_threads>2</max_threads><max_memory_usage>536870912</max_memory_usage></default></profiles>
 <users><default><password></password><networks><ip>127.0.0.1</ip></networks><profile>default</profile><quota>default</quota><access_management>1</access_management></default></users>
 <quotas><default><interval><duration>3600</duration><queries>0</queries><errors>0</errors><result_rows>0</result_rows><read_rows>0</read_rows><execution_time>0</execution_time></interval></default></quotas>
</clickhouse>
XML
"$LAB_CLICKHOUSE_BIN" server --config-file "$root/config.xml" > "$root/stdout.log" 2>&1 & pid=$!
for n in $(seq 1 150); do
 "$LAB_CLICKHOUSE_BIN" client --host 127.0.0.1 --port 59000 --query 'SELECT version()' > "$root/version.txt" 2>/dev/null && break
 kill -0 "$pid" 2>/dev/null || { cat "$root/stdout.log" "$root/error.log" >&2; exit 1; }
 sleep .2
done
grep -qx '26.9.42.15' "$root/version.txt"
"$LAB_CLICKHOUSE_BIN" client --port 59000 --query 'CREATE DATABASE runtime_compat'
export AUDIT_CLICKHOUSE_DSN='clickhouse://default@127.0.0.1:59000/runtime_compat'
printf '%q ' "$@" > "$root/command.txt"; echo >> "$root/command.txt"
"$@"
