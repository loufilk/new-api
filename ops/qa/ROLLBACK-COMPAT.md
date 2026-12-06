# Same-database rollback evidence supplement

**Source only. No build, fixture, database, image or rollback has been run.**
No compatible fallback image is supplied or qualified by this addition. Until
one exists and its full compatibility is independently established, keep the
release on hold or fix forward. Do not change or bypass
`ops/upgrade/core_im21_guard.py`: its refusal of generic rollback, including raw
`0dff956`, remains intentional.

`rollback_compat.py` is a small offline supplement to
[the original lifecycle checker](core-upgrade/LIFECYCLE.md), not a deployment tool.
It calls that checker to retain its raw request/Key/wallet/ledger/unknown-delivery,
new writes at each stage, long-field and post-stop preservation checks. It adds
source-tree/platform and separate primary/log database bindings. It does not
start a process, open a socket, perform SQL, select an image or invent a target.
Exit 0 means **recorded evidence is internally consistent**, never runtime PASS,
permission to deploy, complete business compatibility or trusted provenance.

## Why this is separate from backup recovery

The earlier isolated rehearsal on November 26 could boot an old binary after
restoring a pre-upgrade backup, but that excluded post-upgrade orders. That is
backup recovery, not application switchback. A matching PG system ID and OID
alone also cannot prove no restore happened: a physical snapshot may retain
these IDs. The underlying immutable row evidence and independent operator/DB
capture must demonstrate preservation; recorded zero operation counters are
only cross-checks, not independent proof that an action never occurred.

The actual future rehearsal must use the **same upgraded database**, read the
candidate-era writes, write/settle an authorized new request once with the
specialized fallback, then re-upgrade and retain both periods' records. Merely
restarting the candidate is same-version recovery. Neither substitutes for a
qualified compatible fallback. Historical im.13 rollback images are unrelated.

## Recorded contract

A separate reviewer supplies a trusted immutable contract and its SHA-256; do
not derive an “approved” hash from an unreviewed file merely to satisfy the CLI.
The exact schema is in `validate_contract` and the invented unit fixture. It has:

- `format: core-rollback-compat-records-v1`;
- raw-file SHA-256 of the approved lifecycle pin document and lifecycle records;
- `targets` for baseline, candidate and specialized rollback. Each repeats the
  original lifecycle image fields and adds its 40-hex Git tree, Linux
  architecture (`amd64` or `arm64`) and platform-specific manifest digest.
  Distinguish the repository/index digest, the resolved platform manifest and
  image config/content ID. Preserve the OCI manifest/config bytes and build
  record that link them; this checker **does not inspect or verify those bytes**;
- `databases.primary` and `.log`: actual system ID, database OID, PG `18.6`,
  `fsync`, `full_page_writes`, `synchronous_commit` all `on`. Primary identity must
  match the existing lifecycle pin. Do not put DSNs, credentials or customer data
  in the contract. Redis `8.8.0` and run ID remain checked by the original checker;
- hashes of the five fixed in-repository Python source files in `HARNESS`.

Supplemental records contain exactly `format`, `mode: same_upgraded_database`
and four ordered stages: baseline, upgrade, rollback and reupgrade. Each binds
its observed target and primary/log identity to the approved contract and its
container ID to the corresponding original lifecycle stage. Each records
integer `restore_count`, `replacement_count`, `rollback_ddl_count` and
`old_writer_count`, all zero, and the hash of retained independent capture logs.
Counts are observed within the declared entire rehearsal window, not lifetime
counts. Preserve capture time, scope, collector identity and complete original
logs alongside them. Missing or intentionally incomplete observations cannot be
filled in as zero. Record any failed prerequisite separately and stop eligibility
review instead of manufacturing a consistent input.

The source currently checks ordinary paid-wallet, finite-Key fixture semantics
only. The following remain **independent mandatory qualification gaps**, not
silently covered by a hash or this fixture:

1. Grants, customer-exclusive group authorization, personal pricing, active and
   revoked Key generations, provider-offer changes and original funding sources.
2. Pending asynchronous tasks with their original rate snapshots, all used
   protocols, in-flight unknown outcomes and existing funded multi-lane owners.
3. Effective DB role/ACL enforcement against migration or DDL by the fallback;
   explicit rejected old-writer attempts; necessary worker takeover and fences.
4. Authentic image/source/build provenance, observer completeness, same-database
   capture continuity, independent pricing oracle and fault/permission coverage.

Keep an explicit scenario/evidence matrix for these items. A default-off flag
cannot demonstrate that no upgraded data or obligations exist. If the fallback
cannot correctly read **and write** one of these states, keep switchback disabled
for that release. Do not use this supplement to downgrade the existing guard.

## Deferred invocation

Only after the full source is integrated, pushed and read back, and the isolated
execution phase is authorized, capture the above evidence with exact pinned
images. The following are example instructions, **not executed results**:

```sh
python3 ops/qa/rollback_compat.py \
  --contract /private-evidence/compat-contract.json \
  --approved-contract-sha256 '<independently-approved-64-hex-digest>' \
  --records /private-evidence/compat-records.json \
  --lifecycle-pins /private-evidence/lifecycle-pins.json \
  --lifecycle-records /private-evidence/lifecycle-records.json
python3 -m unittest discover -s ops/qa -p test_rollback_compat.py
```

The unit suite uses invented records only, never OCI or PG. Preserve command,
exit code, stdout and hashes together with the exact final Git commit/tree.
Output always keeps `runtime_verified`, `compatible_rollback_qualified`,
`production_approved`, `artifact_provenance_verified`, `acl_verified` and
`full_business_coverage_verified` false. A reviewer must assess the missing
proofs separately. No generated output changes a permission or deployment state.
