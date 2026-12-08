#!/usr/bin/env bash
# Run only after the coordinated Go regression compile has released resources.
set -euo pipefail
REPO=${1:?candidate repository}
BASE=${2:?detached baseline worktree}
GO=${3:?Go tool}
OUT=${4:?fresh build evidence directory}
[[ "$REPO" = /* && "$BASE" = /* && "$GO" = /* && "$OUT" = /* && ! -e "$OUT" ]] || exit 2
[[ -z $(git -C "$REPO" status --porcelain) && -z $(git -C "$BASE" status --porcelain) ]] || { printf '%s\n' 'Build inputs must be clean checkpoints.' >&2; exit 2; }
[[ -s "$REPO/web/dist/index.html" ]] || exit 2
umask 077
mkdir -p -- "$OUT"
git -C "$REPO" rev-parse HEAD > "$OUT/candidate-source.txt"
git -C "$BASE" rev-parse HEAD > "$OUT/baseline-source.txt"
"$GO" version > "$OUT/go-version.txt"
"$GO" env GOCACHE GOMODCACHE > "$OUT/go-cache-paths.txt"
printf '%s\n' 'Building baseline api_only binary'
(cd -- "$BASE" && GOMAXPROCS=2 "$GO" build -p 1 -buildvcs=true -tags api_only -o "$OUT/baseline-api" .) > "$OUT/baseline-build.log" 2>&1
printf '%s\n' 'Building synthetic seed binary'
(cd -- "$REPO" && GOMAXPROCS=2 "$GO" build -p 1 -buildvcs=true -tags core_upgrade_qa -o "$OUT/seed" ./ops/qa/core-upgrade) > "$OUT/seed-build.log" 2>&1
printf '%s\n' 'Building full candidate with embedded production web assets'
(cd -- "$REPO" && GOMAXPROCS=2 "$GO" build -p 1 -buildvcs=true -o "$OUT/candidate-full" .) > "$OUT/candidate-build.log" 2>&1
for name in baseline-api seed candidate-full; do
  "$GO" version -m "$OUT/$name" > "$OUT/$name-build-info.txt"
done
python3 - "$OUT" <<'PY'
import hashlib, json, pathlib, sys
root=pathlib.Path(sys.argv[1])
result={}
for name, source in [('baseline-api','baseline-source.txt'),('seed','candidate-source.txt'),('candidate-full','candidate-source.txt')]:
    revision=(root/source).read_text().strip()
    info=(root/(name+'-build-info.txt')).read_text()
    if 'vcs.revision='+revision not in info or 'vcs.modified=false' not in info:
        raise SystemExit('Binary provenance must match the clean source checkpoint')
    if name=='candidate-full' and 'api_only' in info:
        raise SystemExit('Candidate must include the production frontend')
    digest=hashlib.sha256()
    with (root/name).open('rb') as stream:
        for block in iter(lambda:stream.read(1024*1024),b''): digest.update(block)
    result[name]={'revision':revision,'sha256':digest.hexdigest(),'bytes':(root/name).stat().st_size}
(root/'binaries.json').write_text(json.dumps(result,indent=2)+'\n')
print(json.dumps(result))
PY
