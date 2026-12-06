# Recorded lifecycle evidence, not a lifecycle runner

**Source-only addition. Nothing in these files has been executed or qualified.**
The current capacity runner does not perform rollback. `lifecycle.py` reads
immutable, isolated, synthetic evidence offline; it opens no sockets, runs no
processes and issues no SQL. It does not start containers, infer safe rollback,
verify a real ACL, or authorize deployment. Exit 0 means only
`recorded_evidence_consistent`. Its output always retains
`runtime_verified=false`, `compatible_rollback_qualified=false` and
`production_approved=false`, `fault_coverage_verified=false` and
`pricing_oracle_verified=false`. Forged or incomplete source exports cannot be made
trustworthy by hashing them. Preserve independent source capture logs for review.

This deliberately narrow first piece covers the original **paid-wallet-only,
finite-Key** ledger semantics. Bonus/reward/subscription sources, new multi-lane
owners, mixed-version live writers and real provider semantics are not qualified
by it. `reconcile.wallet_operations` is reused to check original reservation and
terminal operation keys, not only a coincidentally equal net balance.

## Pins and evidence boundary

Supply a separate approved pin document and its SHA-256 obtained independently
of the captured evidence. No default image or rollback target is provided. The
baseline, candidate and compatible-rollback source revisions, OCI repository
digests, immutable image content IDs and executable SHA-256 must all be distinct.
Upgrade and reupgrade must use the identical candidate. The version from
`--version` and `/api/status` must exactly match the approved version including
`+g` plus the first 12 characters of its locked full revision.

The pin document has exactly these fields (see `validate_pins` for the complete
machine contract and `invented_fixture` for **invented, non-executed** examples):

- `format: core-lifecycle-records-v1`.
- `images`: `baseline`, `candidate`, `rollback`, each with `revision`, `image`
  (`repository@sha256:...`), `content_id`, `binary_sha256`, `version`.
- `environment`: PG system identifier, database OID, Redis run ID, exact versions
  `18.6` / `8.8.0`, and observed `fsync`, `full_page_writes`,
  `synchronous_commit` all `on`. No server restart or replacement can silently
  substitute another cluster. Native/capsule evidence is not OCI evidence.
- `harness`: SHA-256 of `lifecycle.py`, `capsule_receipts.py`, `reconcile.py`,
  `price_oracle.py` from the final source commit. Preserve full source/tree and
  build metadata beside the pin document as independent provenance.
- `accounts`: synthetic initial `user_id`, original `token_id`, total `quota`,
  `paid`, `bonus`, `reward`, `user_used_quota`, Key `remain_quota` and `used_quota`.
  Total quota equals paid; bonus/reward remain zero throughout this narrow fixture.
  Original Key used quota includes retained preconsumption, whereas user consumed
  quota increases only for finalized actual charges. No external balance changes
  occur in this fixture.
- `requests`: every planned request's ID, first stage, original account/Key,
  expected `settled`, pre-dispatch `rejected`, or `unknown`, held and actual quota,
  plus expected complete request-body SHA-256 and byte count.
  Expected amounts must come from an independently checked price contract, never
  be copied from the observed settlement to manufacture a match.
- `long_rows`: one newly written record per stage, with row ID, introduction stage
  and exact values of `username`, `model_name`, `use_group`, `node_name`. Each is
  65–1024 characters. Every subsequent stage must preserve every original value.
- `max_lock_wait_ms` and `max_lock_sample_gap_ms`: explicit approved diagnostic
  wait and sampling-gap bounds (gap at most 10 seconds). It is not a
  newly invented production latency SLO.

Evidence is a JSON object with format and an ordered `stages` array:
`baseline`, `upgrade`, `rollback`, `reupgrade`. Every stage includes its environment,
serving process/image/version observations, separate migration process observation
except rollback (which must be null), raw timestamped PG lock samples,
`field_types` (all `text`), exact long records, cumulative first-attempt clients,
actual mock receipts, original billing receipts, original ledger rows, consumption
logs, balance/Key readbacks and observed worker claim/completion events. Every
client row has raw start/finish times and terminal observation bound to its
introduction stage. A `poststop` observation must repeat the full scoped raw
records after process exit and before the next stage, without late changes. Use the
same orchestrator monotonic-millisecond epoch across the whole rehearsal. Record
all process IDs/digests and capture commands in a separate immutable source archive.

Serving and migration containers are never reused. A migration must finish
successfully before its serving process starts; the prior server is stopped
before the next migration/start. This is a **drained compatibility exercise**, not
a rolling-upgrade/nonstop claim. Each stage's final snapshot is taken while the
server still exists, after its scoped requests drain. Lock samples bracket the
migration/serving window and end at that snapshot; sampling can miss brief waits
and zero samples with blockers do not prove absence of contention. This narrow
fixture rejects blocker PID 0 (prepared-transaction cases need a separate collector
and contract); that refusal is not evidence that no prepared transactions exist.
Cumulative and poststop arrays must use stable primary-key ordering, so reordering
cannot be mistaken for an independently consistent unchanged capture.

Cumulative records are required, rather than summarized totals. Duplicate request,
operation, ledger, usage or native upstream IDs are rejected. A historical record
cannot change or vanish during a later stage. Every successful stage writes a new
charge; the baseline includes an independent unknown request whose original hold
remains unknown and unchanged through rollback/reupgrade. Success consumes exactly
once; pre-dispatch rejects have no mock receipt, hold or debit; the unknown case
has one actual complete-POST receipt but no authoritative terminal usage and no
refund or resend. All wallet/Key totals must match those original per-ID rows.

Worker events are source observations tied to the actual serving container and
planned request. They are **not proof of complete worker inventory, role isolation,
old-writer exclusion or fence semantics**. Those independent tests, including
explicit denied old-writer attempts and rollback migration/DDL restrictions, remain
mandatory. A readonly bootstrap observation or self-asserted role flag does not
prove a separately restricted DB role.

## Later authorized use

Only after the development checkpoint is pushed and independently read back, the
exact final source is built, a compatible rollback target is independently
approved, and the isolated execution batch is authorized:

```sh
python3 ops/qa/core-upgrade/lifecycle.py \
  --pins /private-evidence/lifecycle-pins.json \
  --approved-pins-sha256 '<independently recorded 64-hex digest>' \
  --evidence /private-evidence/lifecycle-records.json
python3 -m unittest discover -s ops/qa/core-upgrade -p test_lifecycle.py
```

Both commands are **instructions, not executed results**. Preserve stdout, exit
status, exact pin/evidence/harness hashes and original source captures. Private
paths above are placeholders, not delivered files. No secrets, production dumps,
credential headers, SQL DSNs or customer payloads belong in evidence uploads.

`lifecycle-failpoints.json` is a requirements manifest, **not an executed result**.
In particular, count real mock receipts for post-receipt disconnect, 307 and 308
(including zero receipts at the redirect destination); counting `Client.Do` calls
cannot detect an implicit transport replay. Run failpoint legs independently of
the uninterrupted performance plateau. First results, explicit replay attempts and
final outcomes must remain separately visible. The pending runtime capture adapter,
actual image builds, trusted provenance/ACL/fence proofs, approved rollback target
and all real lifecycle/fault execution are outstanding, not silently PASSed here.
