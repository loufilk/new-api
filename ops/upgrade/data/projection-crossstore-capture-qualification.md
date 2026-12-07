# Isolated PG-to-ClickHouse projection capture comparison

This is an authored qualification step, not a rollout, migration or result.
It closes the gap between the old ClickHouse capture test (which accepts file
fixtures as expected rows) and the already implemented bounded committed PG
source reader. The tagged test now reads the original synthetic request IDs
from a real isolated PG 18.6 primary with its own login and samples the matching
raw CH rows with a separate TLS-pinned identity. It compares the entire wire
tuple and exact duplicate replay count, not delivery status or aggregate totals.
No application path or Go production build includes this code. Nothing is
provisioned, granted, exported, changed, deleted, replayed or ACKed by the test.

## Prerequisites and distinctions

1. Non-force push the final development commit, independently read back its
   SHA and tree, and use a clean checkout of that exact commit. Record exact
   binary/runtime digests and persistence settings in the private worksheet.
2. Separately authorize and provision owned loopback PG 18.6 and CH test
   instances. PG requires fsync, full_page_writes and synchronous_commit. Use
   a dedicated SELECT-only PG login and independent CH SELECT-only user. The PG
   database must be an owned disposable `newapi_projection_fixture_*` database,
   but the **reader must not be its owner**, a privileged/role-member account
   or the writer. PG metadata checks explicitly reject mutation grants on
   the source and sink registration. CH uses the fixed read-only verifier
   contract in [clickhouse-readback-qualification.md](clickhouse-readback-qualification.md);
   validate it separately, including roles, grant options, table identity,
   no proxy/impersonation, and isolated negative canaries. Existing runtime
   identities and intended privileges are in [clickhouse-exporter.md](clickhouse-exporter.md).
3. PG uses `sslmode=disable` only to an explicit IPv4 loopback port in this
   synthetic test; no tunnel, remote or fallback is allowed. This does **not**
   prove a deployable PG TLS profile. The CH HTTPS/direct mode uses a private
   trusted CA, exact nonzero 64-character lowercase leaf pin and independently reviewed
   server/table identities.
   These checks do not prove all ACLs, capacity, or persistence across crash.
4. Generate a new synthetic run ID and have the approved isolated settlement
   flow emit the requested IDs, not values filled from a fixture column or
   delivery report. Run the real exporter with the same sink ID and exact
   canonical destination URL ending in `/`. Have the independent setup
   principal provide the reviewed digest before reading either DB. If claiming
   a fault stage, preserve evidence that the CH raw record exists while the
   old PG generation is still not ACKed, then independently record takeover
   after original lease/deferral and a correctly fenced ACK. Manually setting a
   phase label or reading equal tuples does not prove that fault boundary.
5. An interrupted/damaged store stays on HOLD until authorized recovery
   prep and replay are independently observed. Do not clear source metadata,
   mutate wallet, use an old exporter, or rerun inference to make comparison
   pass. This test checks only an explicit cohort of 1–128 IDs, not full
   namespace, historical coverage, exactly-once charging, or a common
   snapshot across databases.

## Operator handoff, not executed

Create an owner-only directory and owner-only JSON inventory and sidecars.
Password files contain exact bytes with no trailing newline; use separate
reader secrets. Never place the inventory, certificates/credentials or raw
IDs in shared test logs. The synthetic request ID prefix is
`projectionqa-<synthetic_run>-`; the run value must have 8–16 lowercase
letters/digits. Do not sample user data.

```json
{
  "source_sha": "REPLACE_WITH_REVIEWED_40_HEX",
  "source_tree": "REPLACE_WITH_REVIEWED_40_HEX",
  "phase_label": "after_replay",
  "synthetic_run": "isolate01",
  "request_ids": ["projectionqa-isolate01-001"],
  "expected_identical_replays": 1,
  "namespace": "projectionqa_isolate01",
  "sink_id": "projectionqa-isolate01",
  "expected_destination_hash": "REPLACE_WITH_REVIEWED_64_HEX",
  "pg": {
    "port": 55432,
    "database": "newapi_projection_fixture_isolate01",
    "role": "newapi_projection_reader_isolate01",
    "password_file": "pg-reader-password"
  },
  "ch": {
    "port": 58123,
    "database": "newapi_analytics",
    "table": "billing_events",
    "user": "projection_reader_isolate01",
    "password_file": "ch-reader-password",
    "ca_file": "ch-ca.pem",
    "leaf_sha256": "REPLACE_WITH_REVIEWED_64_HEX",
    "server_uuid": "REPLACE_WITH_REVIEWED_UUID",
    "server_version": "REPLACE_WITH_PINNED_SERVER_VERSION",
    "table_uuid": "REPLACE_WITH_REVIEWED_UUID",
    "create_query_sha256": "REPLACE_WITH_REVIEWED_64_HEX"
  }
}
```

The placeholder inventory must not be run. Use the exact observed batch phase
and duplicate count expected from the independently controlled synthetic recovery
experiment. `normal`, `before_replay`, and `after_replay` are descriptive
labels only. Query both stores before and after actual replay only after the
separate runtime and test authorization. A red case must not become a pass
by rewriting expected IDs/counts after it is observed.

```sh
git diff --exit-code
git diff --cached --exit-code
test -z "$(git status --porcelain)"
export NEWAPI_PROJECTION_CROSSSTORE_APPROVED_ISOLATE=capture-only-pg18.6-no-acl-claim
export NEWAPI_PROJECTION_CROSSSTORE_SOURCE_SHA="$(git rev-parse HEAD)"
export NEWAPI_PROJECTION_CROSSSTORE_SOURCE_TREE="$(git rev-parse HEAD^{tree})"
export NEWAPI_PROJECTION_CROSSSTORE_INVENTORY=/absolute/private/inventory.json
go test -tags projection_crossstore_readback_qa ./pkg/billingprojection \
  -run '^(TestCrossStoreCaptureMatcherDoesNotPromoteOrMaskMismatch|TestCrossStoreLeafPinRejectsNoncanonicalBeforeDecode|TestProjectionCrossStoreSyntheticCaptureOnly)$' \
  -count=1 -v -timeout=40s
```

All inherited nonempty `PG*`, `DATABASE_URL`, or application/exporter PG DSNs
are rejected by the capture test rather than used as fallback. Do not unset
shared settings on a production host to make a fixture runnable. Record only
cohort count, identical replay count, declared phase, exact source/runtime
pins and approval/evidence references. Success says `capture_only=true`,
`live_pg_compared=true`, `pg_tls_qualified=false`, `acl_qualified=false`, and
`recovery_boundary_qualified=false`. It cannot produce a `VerifyCHRead` or
approve rollout. Independent ACL/TLS qualification, durable restart and
negative-canary observations remain separate gates. No build, test, SQL,
connection or service has been run for this source change.
