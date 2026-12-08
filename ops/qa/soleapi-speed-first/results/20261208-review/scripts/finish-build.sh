#!/usr/bin/env bash
# Complete the final frontend embed after the coordinated UI checkpoint.
set -euo pipefail
REPO=${1:?candidate repository}
GO=${2:?Go tool}
PRIOR=${3:?completed baseline build directory}
OUT=${4:?fresh final build directory}
[[ "$REPO" = /* && "$GO" = /* && "$PRIOR" = /* && "$OUT" = /* && ! -e "$OUT" ]] || exit 2
[[ -z $(git -C "$REPO" status --porcelain) ]] || { printf '%s\n' 'Final build requires a clean checkpoint.' >&2; exit 2; }
[[ -x "$PRIOR/baseline-api" && -s "$REPO/web/dist/index.html" ]] || exit 2
umask 077
mkdir -p -- "$OUT"
ln "$PRIOR/baseline-api" "$OUT/baseline-api"
cp "$PRIOR/baseline-source.txt" "$PRIOR/baseline-build.log" "$OUT/"
git -C "$REPO" rev-parse HEAD > "$OUT/candidate-source.txt"
"$GO" version > "$OUT/go-version.txt"
printf '%s\n' 'Building final seed and full app with production frontend'
(cd -- "$REPO" && GOMAXPROCS=2 GOMEMLIMIT=768MiB GOGC=30 "$GO" build -p 1 -buildvcs=true -tags core_upgrade_qa -o "$OUT/seed" ./ops/qa/core-upgrade) > "$OUT/seed-build.log" 2>&1
(cd -- "$REPO" && GOMAXPROCS=2 GOMEMLIMIT=768MiB GOGC=30 "$GO" build -p 1 -buildvcs=true -o "$OUT/candidate-full" .) > "$OUT/candidate-build.log" 2>&1
for name in baseline-api seed candidate-full; do
  "$GO" version -m "$OUT/$name" > "$OUT/$name-build-info.txt"
done
python3 - "$REPO" "$OUT" <<'PY'
import hashlib, json, pathlib, sys
repo,root=map(pathlib.Path,sys.argv[1:])
def digest(path):
    value=hashlib.sha256()
    with path.open('rb') as stream:
        for block in iter(lambda:stream.read(1024*1024),b''): value.update(block)
    return value.hexdigest()
result={}
for name,source in [('baseline-api','baseline-source.txt'),('seed','candidate-source.txt'),('candidate-full','candidate-source.txt')]:
    revision=(root/source).read_text().strip()
    info=(root/(name+'-build-info.txt')).read_text()
    if 'vcs.revision='+revision not in info or 'vcs.modified=false' not in info:
        raise SystemExit('Binary provenance must match the clean source checkpoint')
    if name=='candidate-full' and 'api_only' in info: raise SystemExit('Candidate must embed production frontend')
    result[name]={'revision':revision,'sha256':digest(root/name),'bytes':(root/name).stat().st_size}
(root/'binaries.json').write_text(json.dumps(result,indent=2)+'\n')
files={str(path.relative_to(repo/'web/dist')):digest(path) for path in sorted((repo/'web/dist').rglob('*')) if path.is_file()}
(root/'frontend-assets-sha256.json').write_text(json.dumps(files,indent=2)+'\n')
print(json.dumps(result))
PY
