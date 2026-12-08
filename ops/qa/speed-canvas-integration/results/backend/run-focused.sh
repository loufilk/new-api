#!/usr/bin/env bash
# Targeted backend verification; every dependency stays in this execution namespace.
set -euo pipefail
qa_repo=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../../../../.." && pwd)
qa_runtime=${QA_RUNTIME:-/workspace/scratch/c59f0c8a99ab/runtime}
qa_attempt=${1:-2}
[[ "$qa_attempt" =~ ^[1-9][0-9]*$ ]] || { printf '%s\n' 'Provide a positive attempt number.' >&2; exit 2; }
qa_data="$qa_runtime/qa-canvas-backend-20261208-$qa_attempt"
qa_out="$qa_repo/ops/qa/speed-canvas-integration/results/backend/attempt-$qa_attempt"
qa_go="$qa_runtime/go/bin/go"
qa_pg="$qa_runtime/postgresql-18.6/bin"
qa_redis="$qa_runtime/sources/redis-8.8.0/src"
[[ ! -e "$qa_out" && ! -e "$qa_data" ]] || { printf '%s\n' 'Choose a fresh attempt number.' >&2; exit 2; }
mkdir -p "$qa_out"
cd "$qa_repo"
git rev-parse HEAD > "$qa_out/source.txt"
git rev-parse 'HEAD^{tree}' > "$qa_out/source-tree.txt"
git status --short > "$qa_out/source-changes.txt"
git diff -- modules/canvaslink common/verification.go controller/misc.go controller/password_recovery_delivery_test.go model/user.go model/password_recovery.go model/token.go service/auth_session.go > "$qa_out/source-backend.patch"
"$qa_go" version > "$qa_out/go-version.txt"
export PATH="$qa_runtime/go/bin:$PATH"
export GOMAXPROCS=2 GOGC=30 GOMEMLIMIT=768MiB
bash ops/qa/soleapi-speed-first/fixture.sh start --data-dir "$qa_data" --pg-bin "$qa_pg" --redis-bin "$qa_redis" > "$qa_out/fixture-start.log" 2>&1
cleanup() {
  bash ops/qa/soleapi-speed-first/fixture.sh stop --data-dir "$qa_data" --pg-bin "$qa_pg" --redis-bin "$qa_redis" > "$qa_out/fixture-stop.log" 2>&1 || true
}
trap cleanup EXIT
source "$qa_data/env.sh"
export TEST_POSTGRES_DSN="$TEST_SERVICE_POSTGRES_DSN"
export TEST_SECURITY_DIALECT=postgres TEST_TASK_DB_DIALECT=postgres
cp "$qa_data/versions.txt" "$qa_out/dependency-versions.txt"
printf '%s\n' 'go test -p 1 -tags api_only -count=1 -json -timeout=120s ./modules/canvaslink' > "$qa_out/commands.txt"
"$qa_go" test -p 1 -tags api_only -count=1 -json -timeout=120s ./modules/canvaslink > "$qa_out/canvaslink.jsonl" 2> "$qa_out/canvaslink-build.log"
printf '%s\n' 'go test -p 1 -tags api_only -count=1 -json -run ^TestCanvasLinkModuleBoundary$ -timeout=60s ./architecture' >> "$qa_out/commands.txt"
"$qa_go" test -p 1 -tags api_only -count=1 -json -run '^TestCanvasLinkModuleBoundary$' -timeout=60s ./architecture > "$qa_out/architecture.jsonl" 2> "$qa_out/architecture-build.log"
printf '%s\n' 'go test -p 1 -tags api_only -count=1 -json -run ^TestAccessTokenRouteRulesCoverEveryDashboardRoute$ -timeout=60s ./router' >> "$qa_out/commands.txt"
"$qa_go" test -p 1 -tags api_only -count=1 -json -run '^TestAccessTokenRouteRulesCoverEveryDashboardRoute$' -timeout=60s ./router > "$qa_out/router.jsonl" 2> "$qa_out/router-build.log"
printf '%s\n' 'go test -p 1 -tags api_only -count=1 -json -run ^Test(PasswordRecovery|CoreAccountPasswordRecoveryContracts) -timeout=120s ./controller' >> "$qa_out/commands.txt"
"$qa_go" test -p 1 -tags api_only -count=1 -json -run '^Test(PasswordRecovery|CoreAccountPasswordRecoveryContracts)' -timeout=120s ./controller > "$qa_out/password-recovery.jsonl" 2> "$qa_out/password-recovery-build.log"
printf '%s\n' 'go test -p 1 -tags api_only -count=1 -json -run ^TestEmail(Identity|Login) -timeout=120s ./model' >> "$qa_out/commands.txt"
"$qa_go" test -p 1 -tags api_only -count=1 -json -run '^TestEmail(Identity|Login)' -timeout=120s ./model > "$qa_out/email-identity.jsonl" 2> "$qa_out/email-identity-build.log"
printf '%s\n' 'go test -p 1 -tags api_only -count=1 -json -run ^TestConsumeVerificationCode -timeout=60s ./common' >> "$qa_out/commands.txt"
"$qa_go" test -p 1 -tags api_only -count=1 -json -run '^TestConsumeVerificationCode' -timeout=60s ./common > "$qa_out/verification.jsonl" 2> "$qa_out/verification-build.log"
printf '%s\n' 'Targeted backend verification passed.'
