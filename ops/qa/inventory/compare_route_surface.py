"""Compare static HTTP methods and paths in two New API checkouts, per process role."""
import argparse
import difflib
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile

ROLES = ("gateway", "worker", "admin", "combined")


def snapshot(repo, directory, go):
    directory.mkdir()
    template = Path(__file__).with_name("route-surface.go.tmpl").resolve()
    overlay = directory / "overlay.json"
    overlay.write_text(json.dumps({"Replace": {
        str(repo / "im26_route_surface_qa_test.go"): str(template),
    }}), encoding="utf-8")
    executable = directory / ("surface.test.exe" if os.name == "nt" else "surface.test")
    subprocess.run([go, "test", "-c", "-tags", "api_only", "-overlay", str(overlay),
                    "-o", str(executable), "."], cwd=repo, check=True)
    result = {}
    for role in ROLES:
        output = directory / f"{role}.txt"
        env = dict(os.environ, QA_SURFACE_ROLE=role, QA_SURFACE_OUTPUT=str(output),
                   FRONTEND_BASE_URL="")
        subprocess.run([executable, "-test.run=^TestInventoryRouteSurface$"],
                       cwd=repo, env=env, check=True)
        result[role] = output.read_text(encoding="utf-8").splitlines(keepends=True)
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline", type=Path)
    parser.add_argument("candidate", type=Path)
    parser.add_argument("--go", default="go")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="newapi-route-surface-") as tmp:
        before = snapshot(args.baseline.resolve(), Path(tmp) / "before", args.go)
        after = snapshot(args.candidate.resolve(), Path(tmp) / "after", args.go)
    for role in ROLES:
        digest = hashlib.sha256("".join(after[role]).encode()).hexdigest()
        print(f"{role}: {len(after[role])} routes, sha256 {digest}")
        print("".join(difflib.unified_diff(before[role], after[role],
                                           f"baseline/{role}", f"candidate/{role}")), end="")
    return int(before != after)


if __name__ == "__main__":
    raise SystemExit(main())
