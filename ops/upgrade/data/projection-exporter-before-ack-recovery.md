# Isolated real exporter fault before PostgreSQL ACK

This is unexecuted test/operations source, not production data access or a
success report. It exercises the existing pinned ClickHouse writer and existing
`exportBatch` in a single-event disposable Linux isolate. No production path
contains a fault hook or gains a write privilege. The only fault is termination
of the specially tagged exporter test process after its confirmed synchronous
CH INSERT, immediately before it sends the existing fenced PG ACK.

## Prerequisites

- Final exact development SHA/tree pushed non-force and independently read
  back. A clean source checkout, exact tested dependencies, two local runtime
  digests/configuration, test executable hash and private evidence directory.
- PostgreSQL **18.6** and pinned direct ClickHouse HTTPS on distinct literal
  IPv4 loopback ports, no tunnels/proxies, no paid upstream. Verify the positive
  scoped grants and independent denial checks separately. Claims and ACKs may
  write only the analytical delivery tables. For synthetic PG loopback this test
  uses `sslmode=disable`; it is not a production TLS qualification.
- Dedicated empty synthetic environment. Use committed PG producer path to
  write **one** original event `projectionqa-<run>-001`. Review the original
  private PG event digest directly under the separately authorized auditor and
  pin it in the test inventory. Stop/drain the producer and exclude every other
  exporter, source writer and reporting worker until this worksheet ends.
  Before fault, independently prove the CH raw target has no matching row, PG
  has the one original event and no delivery, and the existing sink registration,
  if any, binds the same expected destination. Do not migrate, delete, truncate,
  reassign a sink, modify financial data, or shorten a lease to get this test to
  pass. A mismatched/nonempty fixture must be replaced with a fresh isolate.
- Fixture DB = `newapi_projection_fixture_<run>`; actual nonowner/no-membership
  PG write login = `newapi_projection_fixture_export_<run>`; CH INSERT-only
  login = `projection_writer_<run>` on the one isolated raw table
  `newapi_analytics.billing_events`. The CH target is direct
  `https://127.0.0.1:PORT/` with reviewed private CA and exact leaf pin.
  Run uses 8–16 lowercase letters/digits; sink ID is `projectionqa-<run>` and
  namespace `projectionqa_<run>`. The actual **independent readers** are
  different accounts and are configured using the separate
  [capture worksheet](projection-crossstore-capture-qualification.md).
- Require a plain append-only raw target without TTL, mutations, replay
  deduplication, or any projection that hides rows. The expected raw duplicate
  counts in this worksheet assume that identical physical events are retained.

Use owner-only inventory directory and exact password sidecars (no trailing
newline). The JSON is private and the placeholder **must not** be run:

```json
{
  "source_sha": "REPLACE_WITH_REVIEWED_40_HEX",
  "source_tree": "REPLACE_WITH_REVIEWED_40_HEX",
  "synthetic_run": "isolate01",
  "expected_pg_event_hash": "REPLACE_WITH_REVIEWED_PRIVATE_64_HEX",
  "expected_destination_hash": "REPLACE_WITH_REVIEWED_64_HEX",
  "pg_port": 55432,
  "pg_writer_password_file": "pg-writer-password",
  "ch_port": 58123,
  "ch_writer_password_file": "ch-writer-password",
  "ch_ca_file": "ch-ca.pem",
  "ch_leaf_sha256": "REPLACE_WITH_REVIEWED_64_HEX"
}
```

## Exact fault and replay phases, not executed

As separate approvals, qualify the exact roles/schema/runtime and then prepare
the same final checkout. Do not use the shell below on a production host.
Paths in this block are approved private isolate paths.

```sh
test -z "$(git status --porcelain)"
export TEST_PROJECTION_PG_QA=isolated-pg18.6
export NEWAPI_PROJECTION_RECOVERY_APPROVED_ISOLATE=single-synthetic-event-direct-owned-loopback
export NEWAPI_PROJECTION_RECOVERY_SOURCE_SHA="$(git rev-parse HEAD)"
export NEWAPI_PROJECTION_RECOVERY_SOURCE_TREE="$(git rev-parse HEAD^{tree})"
export NEWAPI_PROJECTION_RECOVERY_INVENTORY=/absolute/private/recovery-inventory.json
go test -tags projection_exporter_recovery_qa -c -o /absolute/private/recovery.test ./cmd/billing-projection-exporter
sha256sum /absolute/private/recovery.test
/absolute/private/recovery.test -test.run '^(TestProjectionExporterRecoveryACKBarrierDoesNotMatchForeignEvidence|TestProjectionExporterRecoveryBarrierLeavesRealDeferralAlone)$'
fault_rc=0
NEWAPI_PROJECTION_RECOVERY_PHASE=fault \
  NEWAPI_PROJECTION_RECOVERY_ALLOW_FAULT_EXIT=exact-pre-ack-exit-86 \
  /absolute/private/recovery.test -test.run '^TestProjectionExporterRealFaultBeforeACKAndReplay$' \
  -test.v -test.timeout=220s >/absolute/private/recovery-fault.txt 2>&1 || fault_rc=$?
test "$fault_rc" -eq 86
grep -Fx 'projection_fault_stage=confirmed_insert_before_pg_ack generation=1 expected_exit=86' /absolute/private/recovery-fault.txt
```

The DryRun checks the exact intact fenced ACK SQL and all five bound arguments
before any real export; only the observed real ACK call to that original ID
can trigger process exit. The gate leaves the real wire/sink-uncertain deferral
updates unchanged; the no-connection DryRun regression generates both and
also rejects an unexpected ACK generation. Exit 86 with the marker proves **the test binary
terminated at its source boundary**, not CH durability by itself. Before
replay, the separately authorized operator must preserve these actual
independent observations on the unchanged runtime and raw table:

1. The stopped writer had not sent the ACK: same sink, request, hash, original
   generation 1, actual lease timestamp retained, `delivered_at=0`. Existing
   exporter inspect may report leased or due depending on real time; do not
   classify elapsed time as an ACK.
2. The dedicated capture test with `phase_label=before_replay` and exact
   `expected_identical_replays=0` reads the same PG committed event and exactly
   one identical raw CH tuple. Retain the independently collected evidence. If
   this read fails, **stop**; do not replay to manufacture a positive first read.
3. If testing durable restart, stop/restart the intended persistent server
   under separate approval, independently reread the same raw tuple and pending
   PG state before replay, and take explicit runtime/volume evidence. No
   durable-restart statement follows merely from the worker process exit.

After those observations only, approve the replay handoff. The witness
environment value below is an operator sequencing assertion, not a forged
proof and not an ACL/TLS credential. Keep the same binary, inventory, request
and sink unchanged. The replay process rechecks actual prior PG state and
waits for the original lease using the same PG server clock; it does not update
the row to force expiry.

```sh
NEWAPI_PROJECTION_RECOVERY_PHASE=replay \
  NEWAPI_PROJECTION_RECOVERY_BEFORE_REPLAY_WITNESS=independent-capture-one-raw-no-duplicates \
  /absolute/private/recovery.test -test.run '^TestProjectionExporterRealFaultBeforeACKAndReplay$' \
  -test.v -test.timeout=220s >/absolute/private/recovery-replay.txt 2>&1
grep -F 'replay_path_complete=true original_ids=1 original_generation=1 recovery_generation=2 pg_ack=true empty_followup=true' /absolute/private/recovery-replay.txt
```

Finally repeat independent cross-store capture with
`phase_label=after_replay`, `expected_identical_replays=1` and the exact same
request ID, then verify canonical analytics produce one logical tuple. Check
independent grant/durability/funding evidence separately. If original event
identity, replay generation, exact PG ACK, the empty follow-up, raw tuple count,
or exact scoped reconciliation disagree, report failure and preserve the data;
do not clean up the discrepancy. PostgreSQL and ClickHouse read/privilege/
durability claims are not inferred from these test markers.

Keep source/runtime pins, fault code/marker, lease/reclaim/ACK timestamps and
independent scoped counts privately; do not emit secrets, raw IDs or per-row
hashes to shared logs. Record test-and-test-binary execution `not_run` until
the actual same-SHA environment exists. No migration, test, build, SQL or
network operation was run for this authored source.
