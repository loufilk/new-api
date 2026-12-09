"""Compare first-party physical source lines in two immutable Git trees."""
import argparse
from collections import Counter
import json
from pathlib import PurePosixPath
import re
import subprocess

SOURCE = set(".go .ts .tsx .js .jsx .mjs .cjs .css .scss .html .sql .py .sh .ps1 .proto .lua".split())


def category(path, start):
    p = PurePosixPath(path.lower())
    dirs = set(p.parts[:-1])
    if dirs & {"vendor", "node_modules", "third_party", "third-party"}:
        return "vendor"
    if dirs & {"__generated__", "dist"} or re.search(r"\.(gen|generated|pb|min)\.", p.name) or re.search(rb"(?m)^// Code generated[^\n]*DO NOT EDIT", start):
        return "generated"
    if dirs & {"testdata", "__snapshots__", "fixtures", "__fixtures__"}:
        return "fixture"
    if dirs & {"e2e", "__tests__", "tests", "test"} or re.search(r"_test\.go$|\.(test|spec)\.[cm]?[jt]sx?$|^test_.*\.py$", p.name):
        return "test"
    if p.suffix in {".md", ".rst", ".adoc"} or dirs & {"docs", "architecture"}:
        return "documentation"
    if dirs & {"ops", "scripts", "tools", ".github"} or ".config." in p.name:
        return "tooling"
    return "product_source" if p.suffix in SOURCE else "data_or_other"


def audit(revision, list_files):
    commit = subprocess.check_output(["git", "rev-parse", "--verify", "--end-of-options", revision + "^{commit}"], text=True).strip()
    entries = subprocess.check_output(["git", "ls-tree", "-rz", "--full-tree", commit])
    lines, files = Counter(), Counter()
    with subprocess.Popen(["git", "cat-file", "--batch"], stdin=subprocess.PIPE, stdout=subprocess.PIPE) as reader:
        for entry in entries.split(b"\0"):
            if not entry:
                continue
            meta, raw_path = entry.split(b"\t", 1)
            mode, kind, oid = meta.split()
            path = raw_path.decode("utf-8", "surrogateescape")
            group, count = "special", 0
            if kind == b"blob" and mode != b"120000":
                reader.stdin.write(oid + b"\n")
                reader.stdin.flush()
                blob_id, blob_kind, size = reader.stdout.readline().split()
                if (blob_id, blob_kind) != (oid, kind):
                    raise ValueError(path)
                data = reader.stdout.read(int(size))
                if len(data) != int(size) or reader.stdout.read(1) != b"\n":
                    raise EOFError(path)
                if b"\0" in data:
                    group = "binary"
                else:
                    group = category(path, data[:8192])
                    count = data.count(b"\n") + int(bool(data) and not data.endswith(b"\n"))
            files[group] += 1
            lines[group] += count
            if list_files:
                print(json.dumps([commit, path, group, count]))
        reader.stdin.close()
        if reader.wait():
            raise RuntimeError("git cat-file failed")
    return {"commit": commit, "files": dict(files), "physical_lines": dict(lines)}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("revision", nargs="+")
    parser.add_argument("--files", action="store_true")
    args = parser.parse_args()
    print(json.dumps([audit(ref, args.files) for ref in args.revision], indent=2))
