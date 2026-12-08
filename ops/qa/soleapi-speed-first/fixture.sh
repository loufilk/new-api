#!/usr/bin/env bash
# Disposable dependencies only. Does not start a gateway or issue API requests.
set -euo pipefail
ACTION=${1:-}
if [[ $# -gt 0 ]]; then shift; fi
DATA_DIR='' PG_BIN='' REDIS_BIN=''
usage() { printf '%s\n' 'fixture.sh start|env|stop --data-dir ABSOLUTE_DIR --pg-bin BIN_DIR --redis-bin BIN_DIR' >&2; }
while [[ $# -gt 0 ]]; do
  case "$1" in
    --data-dir) DATA_DIR=${2:?}; shift 2 ;;
    --pg-bin) PG_BIN=${2:?}; shift 2 ;;
    --redis-bin) REDIS_BIN=${2:?}; shift 2 ;;
    *) usage; exit 2 ;;
  esac
done
[[ "$DATA_DIR" = /* && "$DATA_DIR" != / && -n "$PG_BIN" && -n "$REDIS_BIN" ]] || { usage; exit 2; }
PG_BIN=$(cd -- "$PG_BIN" && pwd)
REDIS_BIN=$(cd -- "$REDIS_BIN" && pwd)
[[ -x "$PG_BIN/pg_ctl" && -x "$PG_BIN/psql" && -x "$REDIS_BIN/redis-server" && -x "$REDIS_BIN/redis-cli" ]] || exit 2
# Fixed loopback ports also match the existing core-upgrade seed and driver.
PG_URL='postgres://qa@127.0.0.1:56561/postgres?sslmode=disable'
unset PGHOSTADDR PGSERVICE PGOPTIONS PGHOST PGPORT PGDATABASE PGUSER PGPASSWORD
export PGCONNECT_TIMEOUT=3 PGPASSFILE="$DATA_DIR/no-pgpass" PGSERVICEFILE="$DATA_DIR/no-service"
case "$ACTION" in
  start)
    # Refuse reuse; previously written evidence and databases are never erased.
    [[ ! -e "$DATA_DIR" ]] || { printf '%s\n' 'Choose a fresh fixture directory.' >&2; exit 2; }
    PG_VERSION=$("$PG_BIN/postgres" --version)
    [[ "$PG_VERSION" = 'postgres (PostgreSQL) 18.6' || "$PG_VERSION" = 'postgres (PostgreSQL) 18.7' ]] || { printf '%s\n' 'PostgreSQL 18.6 or 18.7 is required.' >&2; exit 2; }
    [[ $("$REDIS_BIN/redis-server" --version) = 'Redis server v=8.8.0 '* ]] || { printf '%s\n' 'Redis 8.8.0 is required.' >&2; exit 2; }
    python3 - <<'PY'
import socket
sockets=[]
for port in (56561,56562):
    sock=socket.socket()
    # Match the servers' restart behavior: ignore closed sockets in TIME_WAIT,
    # while an active listener still prevents this address from being bound.
    sock.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
    sock.bind(('127.0.0.1',port))
    sockets.append(sock)
PY
    umask 077
    mkdir -p -- "$DATA_DIR/redis"
    printf '%s\n' soleapi-speed-first-loopback-v1 > "$DATA_DIR/fixture-owner"
    PG_STARTED=0 REDIS_STARTED=0
    failed_start_cleanup() {
      if [[ "$REDIS_STARTED" = 1 ]]; then "$REDIS_BIN/redis-cli" -h 127.0.0.1 -p 56562 shutdown save || true; fi
      if [[ "$PG_STARTED" = 1 ]]; then "$PG_BIN/pg_ctl" -D "$DATA_DIR/pgdata" -m fast -w -t 15 stop || true; fi
    }
    trap failed_start_cleanup ERR
    "$PG_BIN/initdb" -D "$DATA_DIR/pgdata" -U qa -A trust --no-locale --encoding=UTF8 > "$DATA_DIR/initdb.log"
    "$PG_BIN/pg_ctl" -D "$DATA_DIR/pgdata" -l "$DATA_DIR/pg.log" -o '-p 56561 -h 127.0.0.1 -c unix_socket_directories= -c max_connections=100 -c shared_buffers=128MB -c log_lock_waits=on -c fsync=on -c synchronous_commit=on -c full_page_writes=on' -w -t 30 start
    PG_STARTED=1
    "$REDIS_BIN/redis-server" --port 56562 --bind 127.0.0.1 --protected-mode yes --appendonly yes --appendfsync everysec --dir "$DATA_DIR/redis" --daemonize yes --pidfile "$DATA_DIR/redis.pid" --logfile "$DATA_DIR/redis.log"
    REDIS_STARTED=1
    for database in speed_model speed_service coreupgrade; do
      "$PG_BIN/createdb" -h 127.0.0.1 -p 56561 -U qa "$database"
    done
    "$PG_BIN/psql" "$PG_URL" -XqAt -v ON_ERROR_STOP=1 -c 'SHOW server_version; SHOW fsync; SHOW synchronous_commit; SHOW full_page_writes;' > "$DATA_DIR/versions.txt"
    "$REDIS_BIN/redis-server" --version >> "$DATA_DIR/versions.txt"
    "$0" env --data-dir "$DATA_DIR" --pg-bin "$PG_BIN" --redis-bin "$REDIS_BIN" > "$DATA_DIR/env.sh"
    trap - ERR
    printf '%s\n' "$DATA_DIR/env.sh"
    ;;
  env)
    printf 'export PATH=%q:%q:"$PATH"\n' "$PG_BIN" "$REDIS_BIN"
    printf '%s\n' "export TEST_MODEL_POSTGRES_DSN='postgres://qa@127.0.0.1:56561/speed_model?sslmode=disable'" \
      "export TEST_SERVICE_POSTGRES_DSN='postgres://qa@127.0.0.1:56561/speed_service?sslmode=disable'" \
      "export TEST_REDIS_DSN='redis://127.0.0.1:56562/1'" \
      "export TEST_AUTH_REDIS_DSN='redis://127.0.0.1:56562/2'"
    ;;
  stop)
    [[ -f "$DATA_DIR/fixture-owner" && $(cat "$DATA_DIR/fixture-owner") = soleapi-speed-first-loopback-v1 ]] || exit 2
    if [[ -f "$DATA_DIR/redis.pid" ]]; then
      REDIS_PID=$(cat "$DATA_DIR/redis.pid")
      REDIS_INFO=$("$REDIS_BIN/redis-cli" -h 127.0.0.1 -p 56562 --raw info server)
      [[ "$REDIS_INFO" = *$'\n'"process_id:$REDIS_PID"$'\r'* ]] || { printf '%s\n' 'Redis identity does not match this fixture.' >&2; exit 2; }
      "$REDIS_BIN/redis-cli" -h 127.0.0.1 -p 56562 shutdown save
    fi
    if [[ -f "$DATA_DIR/pgdata/postmaster.pid" ]]; then
      "$PG_BIN/pg_ctl" -D "$DATA_DIR/pgdata" -m fast -w -t 30 stop
    fi
    ;;
  *) usage; exit 2 ;;
esac
