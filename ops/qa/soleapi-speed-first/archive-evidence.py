#!/usr/bin/env python3
"""Compress the allowlisted non-secret load evidence and record SHA256 hashes."""
import argparse
import gzip
import hashlib
import json
from pathlib import Path
import shutil

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("directory", type=Path)
args = parser.parse_args()
manifest = []
for phase in ("phase60", "phase300"):
    for name in ("client.jsonl", "mock.jsonl", "stat.jsonl"):
        source = args.directory / phase / name
        if not source.exists():
            continue
        target = source.with_suffix(source.suffix + ".gz")
        with source.open("rb") as original, target.open("wb") as raw:
            with gzip.GzipFile(fileobj=raw, mode="wb", compresslevel=6, mtime=0) as compressed:
                shutil.copyfileobj(original, compressed)
        manifest.append({"file": str(target.relative_to(args.directory)), "original_bytes": source.stat().st_size,
                         "compressed_bytes": target.stat().st_size, "sha256": hashlib.sha256(target.read_bytes()).hexdigest()})
(args.directory / "compressed-evidence.json").write_text(json.dumps(manifest, indent=2) + "\n")
print(json.dumps(manifest, indent=2))
