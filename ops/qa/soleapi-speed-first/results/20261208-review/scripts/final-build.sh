#!/usr/bin/env bash
# One final application build after the final production frontend is ready.
set -euo pipefail
REPO=${1:?repository}
GO=${2:?Go tool}
OUT=${3:?fresh build evidence directory}
[[ "$REPO" = /* && "$GO" = /* && "$OUT" = /* && ! -e "$OUT" ]] || exit 2
[[ -z $(git -C "$REPO" status --porcelain) && -s "$REPO/web/dist/index.html" ]] || exit 2
umask 077
mkdir -p -- "$OUT"
git -C "$REPO" rev-parse HEAD > "$OUT/source-commit.txt"
git -C "$REPO" rev-parse HEAD^{tree} > "$OUT/source-tree.txt"
"$GO" version > "$OUT/go-version.txt"
(cd -- "$REPO" && GOMAXPROCS=2 GOMEMLIMIT=768MiB GOGC=30 "$GO" build -p 1 -buildvcs=true -o "$OUT/candidate-full" .) > "$OUT/build.log" 2>&1
"$GO" version -m "$OUT/candidate-full" > "$OUT/build-info.txt"
python3 - "$REPO" "$OUT" <<'PY'
import hashlib,json,pathlib,subprocess,sys
repo,root=map(pathlib.Path,sys.argv[1:])
def digest(path):
    value=hashlib.sha256()
    with path.open('rb') as stream:
        for block in iter(lambda:stream.read(1024*1024),b''): value.update(block)
    return value.hexdigest()
revision=(root/'source-commit.txt').read_text().strip()
info=(root/'build-info.txt').read_text()
assert 'vcs.revision='+revision in info and 'vcs.modified=false' in info
assert 'api_only' not in info
assert subprocess.check_output(['git','-C',str(repo),'status','--porcelain'],text=True)==''
backend_changes=subprocess.check_output(['git','-C',str(repo),'diff','--name-only','0ca4c235',revision,'--','*.go','go.mod','go.sum','relaykit/go.mod','relaykit/go.sum','tokenkit/go.mod','tokenkit/go.sum'],text=True)
assert not backend_changes
result={'revision':revision,'tree':(root/'source-tree.txt').read_text().strip(),'sha256':digest(root/'candidate-full'),'bytes':(root/'candidate-full').stat().st_size,'build_exit_code':0,'full_frontend_embedded':True,'backend_changed_from_tested_0ca4c235':False}
(root/'binary-provenance.json').write_text(json.dumps(result,indent=2)+'\n')
files={str(path.relative_to(repo/'web/dist')):digest(path) for path in sorted((repo/'web/dist').rglob('*')) if path.is_file()}
(root/'frontend-assets-sha256.json').write_text(json.dumps(files,indent=2)+'\n')
print(json.dumps(result))
PY
