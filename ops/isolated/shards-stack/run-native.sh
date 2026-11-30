#!/usr/bin/env bash
# A no-Docker test runner. Start services and the test command in one namespace.
# Every invocation creates and preserves a NEW disposable cluster and its logs.
set -Eeuo pipefail
: "${LAB_PG_BIN:?absolute directory containing initdb, postgres, psql}"
[[ $LAB_PG_BIN = /* && -x $LAB_PG_BIN/postgres && -x $LAB_PG_BIN/initdb ]] || { echo 'Invalid LAB_PG_BIN' >&2; exit 2; }
[[ ${1:-} == -- && $# -gt 1 ]] || { echo 'Usage: LAB_PG_BIN=... run-native.sh -- command [args...]' >&2; exit 2; }
shift
if [[ -n ${LAB_PG_LIB:-} ]]; then export LD_LIBRARY_PATH="$LAB_PG_LIB${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"; fi
version=$($LAB_PG_BIN/postgres --version)
case "$version" in *' 18.6 '*|*' 18.7 '*|*' 19.0 '*) ;; *) echo "Unapproved PostgreSQL runtime: $version" >&2; exit 2;; esac
work_parent=${LAB_WORK_ROOT:-/tmp}
[[ $work_parent = /* && -d $work_parent && -w $work_parent ]] || { echo 'LAB_WORK_ROOT must be an existing writable absolute directory' >&2; exit 2; }
root=$(mktemp -d "$work_parent/newapi-shards-lab.XXXXXXXX")
findmnt -T "$root" -o TARGET,FSTYPE,OPTIONS > "$root/filesystem.txt" 2>/dev/null || df -T "$root" > "$root/filesystem.txt"
printf '%s\n' "$root" > "${LAB_PATH_FILE:-$root/path.txt}"
printf '%s\n' "$version" > "$root/versions.txt"
printf '%s\n' 'disposable synthetic NewAPI service stack' > "$root/ISOLATED_ONLY"
pg_pid= redis_pid=
cleanup() {
  local rc=$?
  trap - EXIT INT TERM
  # SIGINT requests fast PostgreSQL shutdown, preserving committed WAL.
  [[ -z $redis_pid ]] || kill -TERM "$redis_pid" 2>/dev/null || true
  [[ -z $pg_pid ]] || kill -INT "$pg_pid" 2>/dev/null || true
  [[ -z $redis_pid ]] || wait "$redis_pid" 2>/dev/null || true
  [[ -z $pg_pid ]] || wait "$pg_pid" 2>/dev/null || true
  printf '%s\n' "$rc" > "$root/exit-code.txt"
  echo "Isolated services stopped; evidence and data retained at $root (exit=$rc)" >&2
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
export LAB_ROOT="$root"
export LAB_PG_PORT=${LAB_PG_PORT:-55439}
export LAB_REDIS_PORT=${LAB_REDIS_PORT:-56389}
[[ $LAB_PG_PORT =~ ^[0-9]+$ && $LAB_REDIS_PORT =~ ^[0-9]+$ ]] || exit 2
"$LAB_PG_BIN/initdb" -D "$root/pg-data" -U postgres --auth=trust --no-locale --encoding=UTF8 > "$root/initdb.log" 2>&1
cat >> "$root/pg-data/postgresql.conf" <<CONF
listen_addresses = '127.0.0.1'
port = $LAB_PG_PORT
unix_socket_directories = ''
max_connections = 160
shared_buffers = '128MB'
fsync = on
synchronous_commit = on
full_page_writes = on
log_lock_waits = on
deadlock_timeout = '100ms'
CONF
"$LAB_PG_BIN/postgres" -D "$root/pg-data" > "$root/postgres.log" 2>&1 & pg_pid=$!
export LAB_POSTGRES_DSN="postgres://postgres@127.0.0.1:$LAB_PG_PORT/postgres?sslmode=disable"
for n in $(seq 1 100); do
  "$LAB_PG_BIN/pg_isready" -h 127.0.0.1 -p "$LAB_PG_PORT" -U postgres >/dev/null 2>&1 && break
  kill -0 "$pg_pid" 2>/dev/null || { cat "$root/postgres.log" >&2; exit 1; }
  sleep .1
done
"$LAB_PG_BIN/psql" "$LAB_POSTGRES_DSN" -X -v ON_ERROR_STOP=1 -Atc 'SELECT version(); SHOW fsync; SHOW synchronous_commit; SHOW full_page_writes; SHOW max_connections;' > "$root/postgres-runtime.txt"
# Names are identifiers, not SQL fragments; tests must only use these new DBs.
for db in ${LAB_DATABASES:-owner_treasury_child_test runtime_compat runtime_compat_log}; do
  [[ $db =~ ^[a-z][a-z0-9_]{0,62}$ ]] || { echo "Invalid synthetic database name" >&2; exit 2; }
  "$LAB_PG_BIN/createdb" -h 127.0.0.1 -p "$LAB_PG_PORT" -U postgres "$db"
done
if [[ -n ${LAB_REDIS_BIN:-} ]]; then
  [[ $LAB_REDIS_BIN = /* && -x $LAB_REDIS_BIN/redis-server && -x $LAB_REDIS_BIN/redis-cli ]] || exit 2
  "$LAB_REDIS_BIN/redis-server" --version >> "$root/versions.txt"
  mkdir "$root/redis-data"
  "$LAB_REDIS_BIN/redis-server" --bind 127.0.0.1 --protected-mode yes --port "$LAB_REDIS_PORT" \
    --dir "$root/redis-data" --appendonly yes --appendfsync always --save '' --maxmemory-policy noeviction \
    > "$root/redis.log" 2>&1 & redis_pid=$!
  for n in $(seq 1 100); do
    "$LAB_REDIS_BIN/redis-cli" -h 127.0.0.1 -p "$LAB_REDIS_PORT" ping > "$root/redis-ping.txt" 2>/dev/null && break
    kill -0 "$redis_pid" 2>/dev/null || { cat "$root/redis.log" >&2; exit 1; }
    sleep .1
  done
  grep -qx PONG "$root/redis-ping.txt"
  "$LAB_REDIS_BIN/redis-cli" -p "$LAB_REDIS_PORT" CONFIG GET appendonly appendfsync maxmemory-policy > "$root/redis-runtime.txt"
  export LAB_REDIS_DSN="redis://127.0.0.1:$LAB_REDIS_PORT/0"
fi
printf 'Isolated services ready: %s, root=%s\n' "$version" "$root" >&2
printf '%q ' "$@" > "$root/command.txt"; echo >> "$root/command.txt"
"$@"
