#!/usr/bin/env python3
"""Extract unchanged structured runtime observations from one owned gateway log."""
import argparse
from pathlib import Path

from common import EvidenceWriter, open_rows, strict_json, write_json


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", type=Path, required=True)
    parser.add_argument("--log", type=Path, required=True)
    args = parser.parse_args()
    schemas = {"funded-lanes-trace-v1": "trace", "funded-lanes-pool-v1": "pool-samples"}
    writers = {schema: EvidenceWriter(args.root / (name + ".jsonl.gz")) for schema, name in schemas.items()}
    writers["ordinary-batch"] = EvidenceWriter(args.root / "batch-traces.jsonl.gz")
    try:
        with open_rows(args.log) as source:
            for line in source:
                for label in ("funded_lane_trace ", "funded_lane_pool ", "billing_settlement_batch_trace "):
                    if label in line:
                        raw = line.split(label, 1)[1].strip()
                        row = strict_json(raw)
                        if label == "billing_settlement_batch_trace ":
                            writers["ordinary-batch"].emit(row)
                        elif row.get("schema") in writers:
                            writers[row["schema"]].emit(row)
        write_json(args.root / "trace-extraction.json", {"source_log": str(args.log),
            "unchanged_rows": {schema: writer.count for schema, writer in writers.items()}})
    finally:
        for writer in writers.values():
            writer.close()


if __name__ == "__main__":
    main()
