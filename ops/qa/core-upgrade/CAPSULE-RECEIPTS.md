# Capsule receipt metadata review (source only)

`capsule_receipts.py` is an optional **offline metadata consistency checker**.
It is not connected to `run.sh`, the capsule launcher or the formal comparator.
The implementation, regression source and the commands below have **not been
executed** during the owner's all-changes-first testing pause.

## What it checks

For each leg, separately supply the approved, out-of-band SHA-256 of the raw
`contract.json` bytes and the two receipts written by
`offline-fixture-launch.sh`: `capsule-host.json` and `capsule-guest.json`.
The baseline and candidate manifest hashes normally **differ**, since each
manifest pins its own gateway binary and version. Do not derive the approval
argument from an unreviewed input file at invocation time.

The Linux checker rejects duplicate JSON keys (including nested ones), unknown
or missing schema fields, raw floating-point values (including exponent
overflow) and non-finite literals, invalid pins, non-boolean policy flags,
overlarge documents, and impossible file inventories where a regular file is
also another file's directory. It rejects multiply linked files and opens each
file with `O_NOFOLLOW`, which protects only the final path component.
JSON reads are bounded (8 MiB per manifest, 32 KiB per receipt); errors contain
fixed reason codes, not input contents or local paths. Use a trusted private,
immutable evidence directory and private trusted parent paths; the checker
does not reject or protect against substitution of ancestor path components
or replacement of the tool by a privileged host.

Each host/guest receipt must name its own approved manifest. Source revision
and tree, image digest, resources and fixed network/logging/bind policy fields
must agree. Both legs must record the same harness revision and tree, image
digest and content ID, CPU/memory budgets, bootstrap identity and every staged
file descriptor except the gateway executable's digest. Gateway revision and
digest must differ, while its mode must match. This deliberately rejects a
comparison with changed harness, seed, runtime or resource descriptors, even
if both individual manifests were approved. Use distinct, separately reported
experiments for resource or tooling changes.

Only descriptors are checked. The tool does **not** read or hash the actual
staging files, connect to the daemon, inspect a container, load the application,
query PostgreSQL/Redis, run a subprocess, contact any endpoint or modify evidence.
The launcher performs its own staging checks before execution; this checker
does not replay or independently authenticate those checks.

## Future authorized command

Once testing is authorized, with private evidence paths already resolved:

```sh
python3 -I ops/qa/core-upgrade/capsule_receipts.py \
  --baseline-contract "$BASELINE_CONTRACT" \
  --baseline-manifest-sha256 "$APPROVED_BASELINE_MANIFEST_SHA256" \
  --baseline-host "$BASELINE_CAPSULE_HOST" \
  --baseline-guest "$BASELINE_CAPSULE_GUEST" \
  --candidate-contract "$CANDIDATE_CONTRACT" \
  --candidate-manifest-sha256 "$APPROVED_CANDIDATE_MANIFEST_SHA256" \
  --candidate-host "$CANDIDATE_CAPSULE_HOST" \
  --candidate-guest "$CANDIDATE_CAPSULE_GUEST"
```

Exit 0 means only `recorded_metadata_consistent_only`; exit 2 means missing,
malformed or inconsistent metadata. All outputs, including successful metadata
checks, set `runtime_evidence_bound`, `isolation_authenticated` and
`formal_qualification_passed` to **false**. Do not use exit 0 as a release gate.

## Missing proof and the independent formal gates

Both current capsule receipts are written **before** the workload. They contain
no fresh run nonce, post-exit completion record or hashes of completed artifacts.
They can be copied or fabricated. Their presence and matching metadata therefore
do not bind a particular `run/` capture, prove a completed or isolated execution,
or establish performance, once-only settlement or production safety. Adding an
unrecognized `completed` or `run_nonce` field does not upgrade the evidence; it
is rejected. There is no completion-receipt producer or signature verifier here.

A future separately reviewed completion path must bind a fresh, independently
recorded invocation identity to each leg, the approved manifest, exact launch
identity, post-exit status and the hashes of a closed artifact inventory after
drain. It must reject incomplete/changed captures, reused identities and swapped
legs. Even that would establish local consistency under a trusted host, not
remote attestation or a cryptographic proof of isolation. No such status is
issued by this version.

Run the existing `compare.py --formal` **separately** with the locked baseline
and intended candidate SHAs. It retains its original workload, resource,
first-attempt/cohort, raw request-ID and ledger requirements. A passing metadata
check cannot turn failed/missing formal evidence into success; a formal result
also does not supply the missing capsule-to-runtime binding. Neither check alone
authorizes deployment. Keep receipts and raw capture private.

Regression source is `test_capsule_receipts.py`, covering independent per-leg
pins, mixed receipts, exact policy types, source/image/resources, changed common
staging, duplicate keys, raw floats, size limits, unsafe paths, file/directory
collisions and false completion claims.
It is intentionally unrun until the consolidated testing window.
