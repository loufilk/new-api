#!/usr/bin/env bash
# Deploy helper for the studio storage service.
#
#   On the storage server:   ./setup.sh storage --bind 10.0.0.5
#   On the gateway server:   ./setup.sh gateway --url http://10.0.0.5:8080 --token-file token.txt
#
#   Local test environment:  ./setup.sh acceptance up | status | down
#
# `storage` creates the shared token, starts the container and prints what the
# gateway needs. `gateway` checks that the gateway host can reach the service
# with that token and, if asked, writes the two settings into an env file.
# Both are safe to run again: an existing token and existing settings are kept.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
env_file="$here/.env"

die() { echo "error: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || die "$1 is required but not installed"; }

usage() {
  cat <<'TEXT'
Usage:
  setup.sh storage [--bind ADDR] [--port PORT] [--quota-gb N] [--max-blob-mb N]
      Run on the storage server. Starts the service with Docker Compose.
      --bind ADDR       Address to publish on. Use the private address the
                        gateway reaches this server by. Default: 127.0.0.1
                        (only useful when the gateway runs on this server).
      --port PORT       Published port. Default: 8080.
      --quota-gb N      Storage per account, in GiB. Default: 5.
      --max-blob-mb N   Largest single file, in MiB. Default: 512.

  setup.sh gateway --url URL (--token-file FILE | STUDIO_STORAGE_TOKEN=...) [--write-env FILE]
      Run on the gateway server. Verifies URL and token against the service.
      --url URL         Address of the storage service as seen from here.
      --token-file FILE File holding the token printed by `setup.sh storage`.
      --write-env FILE  Also set STUDIO_STORAGE_URL and STUDIO_STORAGE_TOKEN
                        in FILE (for example the .env next to the gateway's
                        docker-compose.yml). Restart the gateway afterwards.

  setup.sh acceptance up [--rebuild] | status | down
      A complete throwaway test environment on this machine: gateway, storage
      service, an admin account, the upstream channel and the image and video
      models, ready to open in a browser. Settings and secrets come from
      acceptance.env next to this script (not committed; see
      acceptance.env.example). FOR TESTING ONLY: never expose it publicly.
      up         Build what is missing, start everything, print the sign-in.
                 --rebuild also rebuilds the frontend and the gateway binary.
      status     Show whether it is running.
      down       Stop it and delete its database, files and storage volume.
TEXT
}

# set_env FILE KEY VALUE: replace KEY in FILE, or append it.
set_env() {
  local file="$1" key="$2" value="$3" tmp
  touch "$file"
  chmod 600 "$file"
  tmp="$(mktemp "${file}.XXXXXX")"
  grep -v "^${key}=" "$file" > "$tmp" || true
  printf '%s=%s\n' "$key" "$value" >> "$tmp"
  chmod 600 "$tmp"
  mv "$tmp" "$file"
}

get_env() { [ -f "$1" ] && sed -n "s/^$2=//p" "$1" | tail -n 1 || true; }

is_number() { [[ "$1" =~ ^[1-9][0-9]*$ ]]; }

cmd_storage() {
  local bind="" port="" quota_gb="" blob_mb=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --bind) bind="${2:?--bind needs a value}"; shift 2 ;;
      --port) port="${2:?--port needs a value}"; shift 2 ;;
      --quota-gb) quota_gb="${2:?--quota-gb needs a value}"; shift 2 ;;
      --max-blob-mb) blob_mb="${2:?--max-blob-mb needs a value}"; shift 2 ;;
      *) die "unknown option for storage: $1" ;;
    esac
  done
  need docker
  docker compose version >/dev/null 2>&1 || die "the Docker Compose plugin is required (docker compose)"
  need curl

  # Settings given now win; otherwise keep what an earlier run chose.
  bind="${bind:-$(get_env "$env_file" STUDIO_STORAGE_BIND)}"; bind="${bind:-127.0.0.1}"
  port="${port:-$(get_env "$env_file" STUDIO_STORAGE_PORT)}"; port="${port:-8080}"
  is_number "$port" || die "--port must be a number"
  [ "$bind" != "0.0.0.0" ] || echo "warning: publishing on 0.0.0.0 exposes the service on every interface; restrict it with a firewall" >&2

  local token
  token="$(get_env "$env_file" STUDIO_STORAGE_TOKEN)"
  if [ -z "$token" ]; then
    need openssl
    token="$(openssl rand -hex 32)"
  fi
  [ "${#token}" -ge 32 ] || die "the token in $env_file is shorter than 32 characters; delete that line to generate a new one"

  set_env "$env_file" STUDIO_STORAGE_TOKEN "$token"
  set_env "$env_file" STUDIO_STORAGE_BIND "$bind"
  set_env "$env_file" STUDIO_STORAGE_PORT "$port"
  if [ -n "$quota_gb" ]; then
    is_number "$quota_gb" || die "--quota-gb must be a whole number"
    set_env "$env_file" STUDIO_STORAGE_USER_QUOTA_BYTES "$((quota_gb * 1024 * 1024 * 1024))"
  fi
  if [ -n "$blob_mb" ]; then
    is_number "$blob_mb" || die "--max-blob-mb must be a whole number"
    set_env "$env_file" STUDIO_STORAGE_MAX_BLOB_BYTES "$((blob_mb * 1024 * 1024))"
  fi

  echo "Starting the storage service on $bind:$port ..."
  (cd "$here" && docker compose --env-file "$env_file" up -d --build)

  local url="http://$bind:$port" tries=0
  until curl -fsS -m 3 "$url/healthz" >/dev/null 2>&1; do
    tries=$((tries + 1))
    [ "$tries" -lt 30 ] || die "the service did not answer on $url/healthz; see: docker compose logs"
    sleep 1
  done
  curl -fsS -m 5 -H "Authorization: Bearer $token" "$url/v1/users/1/usage" >/dev/null \
    || die "the service is up but rejected its own token"

  cat <<TEXT

The storage service is running and healthy.

  Address (from this server): $url
  Token file:                 $env_file  (STUDIO_STORAGE_TOKEN, keep it secret)

Next, on the gateway server:

  1. Copy the token there, for example into a file readable only by you.
  2. ./setup.sh gateway --url http://<address of this server>:$port --token-file <file> --write-env <gateway .env>
  3. Restart the gateway.

Keep port $port closed to everything except the gateway. The link is plain
HTTP: use a private network, or put a TLS reverse proxy in front.
TEXT
}

cmd_gateway() {
  local url="" token_file="" write_env=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --url) url="${2:?--url needs a value}"; shift 2 ;;
      --token-file) token_file="${2:?--token-file needs a value}"; shift 2 ;;
      --write-env) write_env="${2:?--write-env needs a value}"; shift 2 ;;
      *) die "unknown option for gateway: $1" ;;
    esac
  done
  need curl
  [ -n "$url" ] || die "--url is required"
  [[ "$url" =~ ^https?://[^/?#@]+(/.*)?$ ]] || die "--url must look like http://host:port or https://host"
  url="${url%/}"

  local token="${STUDIO_STORAGE_TOKEN:-}"
  if [ -n "$token_file" ]; then
    [ -r "$token_file" ] || die "cannot read $token_file"
    # Accept a bare token or a KEY=VALUE env file.
    token="$(get_env "$token_file" STUDIO_STORAGE_TOKEN)"
    [ -n "$token" ] || token="$(tr -d '[:space:]' < "$token_file")"
  fi
  [ -n "$token" ] || die "give the token with --token-file or the STUDIO_STORAGE_TOKEN variable"
  [ "${#token}" -ge 32 ] || die "the token is shorter than 32 characters; it is not the one the service uses"

  echo "Checking $url ..."
  curl -fsS -m 5 "$url/healthz" >/dev/null 2>&1 \
    || die "cannot reach $url/healthz from this server (check the address, the port and the firewall)"
  local status
  status="$(curl -sS -m 5 -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $token" "$url/v1/users/1/usage")"
  case "$status" in
    200) echo "Reachable, and the token is accepted." ;;
    401) die "the service is reachable but rejected the token" ;;
    *) die "unexpected answer from the service: HTTP $status" ;;
  esac
  [[ "$url" == https://* ]] || echo "note: the link is plain HTTP; use it only on a private network." >&2

  if [ -n "$write_env" ]; then
    set_env "$write_env" STUDIO_STORAGE_URL "$url"
    set_env "$write_env" STUDIO_STORAGE_TOKEN "$token"
    cat <<TEXT

Wrote STUDIO_STORAGE_URL and STUDIO_STORAGE_TOKEN to $write_env.
Make sure the gateway process receives them (with Docker Compose, list both
names under the gateway service's "environment:"), then restart the gateway.
TEXT
  else
    cat <<TEXT

Set these two variables for the gateway process and restart it:

  STUDIO_STORAGE_URL=$url
  STUDIO_STORAGE_TOKEN=<the token>
TEXT
  fi
  cat <<'TEXT'

After the restart, a signed-in browser request to /api/studio/storage/status
answers {"enabled":true}, and the studio's Assets page shows cloud usage.
TEXT
}

# ---------------------------------------------------------------------------
# acceptance: a local, disposable test environment
# ---------------------------------------------------------------------------
repo="$(cd "$here/.." && pwd)"
acc_dir="$here/.acceptance"
acc_env="$here/acceptance.env"
acc_container="studio-storage-acceptance"
acc_image="studio-storage:acceptance"

# A variable set for this run wins over acceptance.env, then the default.
acc_setting() {
  local value="${!1:-}"
  [ -n "$value" ] || value="$(get_env "$acc_env" "$1")"
  printf '%s' "${value:-${2:-}}"
}

acc_gateway_pid() { [ -f "$acc_dir/gateway.pid" ] && cat "$acc_dir/gateway.pid" || true; }

acc_gateway_running() {
  local pid; pid="$(acc_gateway_pid)"
  [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null
}

acc_stop_gateway() {
  local pid; pid="$(acc_gateway_pid)"
  if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
    kill "$pid" 2>/dev/null || true
    for _ in $(seq 1 20); do kill -0 "$pid" 2>/dev/null || break; sleep 0.5; done
  fi
  rm -f "$acc_dir/gateway.pid"
}

# acc_api METHOD PATH [JSON]: call the test gateway as the admin account.
acc_api() {
  local method="$1" path="$2" body="${3:-}"
  local args=(-sS -m 30 -X "$method" -b "$acc_dir/cookies" -H "Authorization: Bearer $acc_access_token"
    -H 'New-Api-User: 1' -H "Origin: $acc_base" -H 'Content-Type: application/json')
  [ -z "$body" ] || args+=(--data-binary "$body")
  curl "${args[@]}" "$acc_base$path"
}

acc_declare_models() {
  local endpoint="$1" path="$2" names="$3" name payload
  for name in ${names//,/ }; do
    payload="$(python3 - "$name" "$endpoint" "$path" <<'PY'
import json, sys
name, endpoint, path = sys.argv[1:]
print(json.dumps({"model_name": name, "status": 1,
                  "endpoints": json.dumps({endpoint: {"path": path, "method": "POST"}})}))
PY
)"
    acc_api POST /api/models/ "$payload" >/dev/null
  done
}

acc_up() {
  local rebuild=0
  [ "${1:-}" != "--rebuild" ] || rebuild=1
  need docker; need curl; need go; need python3; need openssl
  [ -r "$acc_env" ] || die "create $acc_env first (copy acceptance.env.example and fill it in)"

  local port storage_port user password upstream_url upstream_key chat_models image_models video_models
  port="$(acc_setting ACCEPTANCE_PORT 3917)"
  storage_port="$(acc_setting ACCEPTANCE_STORAGE_PORT 3918)"
  user="$(acc_setting ACCEPTANCE_ADMIN_USER root)"
  password="$(acc_setting ACCEPTANCE_ADMIN_PASSWORD)"
  upstream_url="$(acc_setting ACCEPTANCE_UPSTREAM_URL)"
  upstream_key="$(acc_setting ACCEPTANCE_UPSTREAM_KEY)"
  chat_models="$(acc_setting ACCEPTANCE_CHAT_MODELS)"
  image_models="$(acc_setting ACCEPTANCE_IMAGE_MODELS)"
  video_models="$(acc_setting ACCEPTANCE_VIDEO_MODELS)"
  [ "${#password}" -ge 12 ] || die "ACCEPTANCE_ADMIN_PASSWORD in $acc_env must be at least 12 characters"
  [ -n "$upstream_url" ] && [ -n "$upstream_key" ] || die "set ACCEPTANCE_UPSTREAM_URL and ACCEPTANCE_UPSTREAM_KEY in $acc_env"
  acc_base="http://127.0.0.1:$port"

  # Always start from a clean slate so `up` gives the same result every time.
  acc_down quiet
  mkdir -p "$acc_dir"; chmod 700 "$acc_dir"

  if [ "$rebuild" = 1 ] || [ ! -f "$repo/web/dist/index.html" ]; then
    need bun
    echo "Building the frontend ..."
    (cd "$repo/web" && bun install --frozen-lockfile >/dev/null && bun run build >/dev/null)
  fi
  if [ "$rebuild" = 1 ] || [ ! -x "$acc_dir/new-api" ]; then
    echo "Building the gateway ..."
    (cd "$repo" && go build -o "$acc_dir/new-api" .)
  fi
  echo "Building the storage image ..."
  docker build -q -t "$acc_image" "$here" >/dev/null

  local token; token="$(openssl rand -hex 32)"
  docker run -d --name "$acc_container" -e STUDIO_STORAGE_TOKEN="$token" \
    -v "$acc_container:/data" -p "127.0.0.1:$storage_port:8080" "$acc_image" >/dev/null

  echo "Starting the gateway on $acc_base ..."
  (
    cd "$acc_dir"
    STUDIO_STORAGE_URL="http://127.0.0.1:$storage_port" STUDIO_STORAGE_TOKEN="$token" \
      SQLITE_PATH="$acc_dir/gateway.db" SESSION_SECRET="$(openssl rand -hex 24)" GIN_MODE=release \
      nohup ./new-api --port "$port" --log-dir "$acc_dir/logs" > "$acc_dir/gateway.log" 2>&1 &
    echo $! > "$acc_dir/gateway.pid"
  )
  local tries=0
  until curl -fsS -m 2 "$acc_base/api/setup" >/dev/null 2>&1; do
    tries=$((tries + 1))
    [ "$tries" -lt 60 ] || die "the gateway did not start; see $acc_dir/gateway.log"
    acc_gateway_running || die "the gateway exited; see $acc_dir/gateway.log"
    sleep 1
  done

  local credentials
  credentials="$(python3 - "$user" "$password" <<'PY'
import json, sys
print(json.dumps({"username": sys.argv[1], "password": sys.argv[2], "confirmPassword": sys.argv[2],
                  "SelfUseModeEnabled": True}))
PY
)"
  curl -sS -m 15 -H 'Content-Type: application/json' -H "Origin: $acc_base" \
    "$acc_base/api/setup" --data-binary "$credentials" >/dev/null
  acc_access_token="$(curl -sS -m 15 -c "$acc_dir/cookies" -H 'Content-Type: application/json' -H "Origin: $acc_base" \
    "$acc_base/api/user/login" --data-binary "$credentials" \
    | python3 -c 'import json,sys; print((json.load(sys.stdin).get("data") or {}).get("access_token",""))')"
  [ -n "$acc_access_token" ] || die "could not sign in to the test gateway; see $acc_dir/gateway.log"

  local models="$chat_models,$image_models,$video_models" channel
  channel="$(python3 - "$upstream_url" "$upstream_key" "$models" <<'PY'
import json, sys
url, key, models = sys.argv[1:]
names = ",".join(name for name in models.split(",") if name)
print(json.dumps({"mode": "single", "channel": {"type": 1, "name": "acceptance-upstream", "key": key,
      "base_url": url.rstrip("/"), "models": names, "group": "default", "status": 1, "auto_ban": 0}}))
PY
)"
  acc_api POST /api/channel/ "$channel" | grep -q '"success":true' || die "could not create the upstream channel"
  # Without a declared endpoint the studio does not list a model as image or video.
  acc_declare_models image-generation /v1/images/generations "$image_models"
  acc_declare_models openai-video /v1/videos "$video_models"

  acc_api GET /api/studio/storage/status | grep -q '"enabled":true' || die "the gateway cannot use the storage service"
  acc_status
  cat <<TEXT

Open:      $acc_base/sign-in?redirect=%2Fstudio
Account:   $user
Password:  the ACCEPTANCE_ADMIN_PASSWORD value in $acc_env

Generating images or videos here is billed by the upstream for real.
Prices and balances shown are local defaults, not the upstream's.
Stop and delete everything with:  ./setup.sh acceptance down
TEXT
}

acc_status() {
  local port storage_port
  port="$(acc_setting ACCEPTANCE_PORT 3917)"
  storage_port="$(acc_setting ACCEPTANCE_STORAGE_PORT 3918)"
  if acc_gateway_running && curl -fsS -m 3 "http://127.0.0.1:$port/api/status" >/dev/null 2>&1; then
    echo "gateway:  running on http://127.0.0.1:$port (pid $(acc_gateway_pid))"
  else
    echo "gateway:  not running"
  fi
  if curl -fsS -m 3 "http://127.0.0.1:$storage_port/healthz" >/dev/null 2>&1; then
    echo "storage:  running on http://127.0.0.1:$storage_port (container $acc_container)"
  else
    echo "storage:  not running"
  fi
}

acc_down() {
  acc_stop_gateway
  if command -v docker >/dev/null 2>&1; then
    docker rm -f "$acc_container" >/dev/null 2>&1 || true
    docker volume rm "$acc_container" >/dev/null 2>&1 || true
  fi
  # Keep the built binary so the next `up` is fast; drop every piece of state.
  if [ -d "$acc_dir" ]; then
    find "$acc_dir" -mindepth 1 -maxdepth 1 ! -name new-api -exec rm -rf {} +
  fi
  [ "${1:-}" = quiet ] || echo "The acceptance environment is stopped and its data is deleted."
}

cmd_acceptance() {
  case "${1:-}" in
    up) shift; acc_up "$@" ;;
    status) acc_status ;;
    down) acc_down ;;
    *) die "usage: setup.sh acceptance up [--rebuild] | status | down" ;;
  esac
}

case "${1:-}" in
  storage) shift; cmd_storage "$@" ;;
  acceptance) shift; cmd_acceptance "$@" ;;
  gateway) shift; cmd_gateway "$@" ;;
  -h|--help|help|"") usage ;;
  *) usage >&2; exit 2 ;;
esac
