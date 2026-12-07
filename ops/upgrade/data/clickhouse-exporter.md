# Optional analytical export (development, NOT validated)

No test, build, database, HTTP service or migration has been run for this patch.
It is not production approval and does not turn on billing shadow events or export.
The gateway, wallet owner, pricing, Redis limits and existing reports are unchanged.
PG remains the financial authority. This is one optional sink, not ClickHouse
wallet balances, an automatic historical migration, or physical sharding.

## Boundaries and authorization

`cmd/billing-projection-exporter` defaults to `disabled`, before reading a DSN or
connecting anywhere. There is no startup hook. Use a dedicated operator role and
an independently configured `BILLING_EXPORT_PG_DSN`, never the production app
connection string by fallback. Starting the CLI, applying its additive migration,
enabling original shadow events and creating CH objects each need their own
release authorization. Don't set any of them during code review.

The source is committed immutable `billing_projection_events`, NOT access logs,
unknown billing, estimates, failed model requests, or Redis flags. It does not
backfill missing events. The original opt-in producer does not cover every old
writer/protocol. Inventory gaps before interpreting totals.

Sink identity binds destination URL, database, table, and a stable namespace.
A changed destination requires a different approved sink ID and an explicit replay
plan. Never reuse a namespace for another PG database or new request-ID domain.
The exporter sends all source users: this is a trusted operator service, not a
public or tenant-filtered API. Tenant dashboards require an independently reviewed
authorization projection. A hostname allow-list, firewall policy, isolated CH
namespace/account and operator configuration controls are required before rollout.

No Key ID, secret, prompt, response, headers, price snapshot, IP or account profile
is exported. `user_id` is the minimal pseudonymous reporting key, not anonymized
personal data. Export hashes use only the exported fields; PG hashes remain local.
Credentials come from env, never URL/arguments/logs. HTTPS with ordinary certificate
verification is required; HTTP test opt-in permits literal loopback IPs only, NOT
`localhost`. Redirects and HTTP proxy environment routing are disabled.

## Preparation for later authorized validation

Apply the existing PG shadow schema only through its approved migration. The new
`-mode=migrate` creates independent sinks/deliveries tables, with lock timeout 1s
and statement timeout 30s. It does not alter source events or wallet tables.
Review the SQL in `clickhouse-projection.sql` in a separate analytical namespace.
Its `CREATE VIEW IF NOT EXISTS` statements are a fresh-install template, not a
view migration: rerunning them does not replace previously installed definitions.
Existing installations need a separately authorized replacement of both
`billing_events_current` and `billing_event_conflicts` with these full-payload
definitions. Pause analytical readers during that replacement and verify both
definitions before restoring reports; do not leave one hash-only view in use.
Keep the raw table and its rows intact. This patch neither applies that change
nor grants the exporter permission to perform DDL.
Runtime PG role: CONNECT + schema USAGE, SELECT on billing_projection_events,
SELECT/INSERT on billing_projection_sinks, SELECT/INSERT/UPDATE on
billing_projection_deliveries. NO DELETE, no UPDATE source events, no financial
owner/wallet/token table access, no schema CREATE. Use a separate migration role.
Runtime CH role needs INSERT only on its approved table; no DDL. Reconciliation
uses separate SELECT permission. Cap runtime PG pool at 2 connections; include it
in the total budget with gateway, maintenance and recovery workers.

Explicit settings, supplied only after deployment approval:

- `BILLING_EXPORT_APPROVED=true`, `BILLING_EXPORT_PG_DSN` (dedicated role)
- `BILLING_EXPORT_CH_ENDPOINT` (HTTPS root), `BILLING_EXPORT_CH_ALLOWED_HOST`
- `BILLING_EXPORT_CH_DATABASE`, `BILLING_EXPORT_CH_TABLE`
- `BILLING_EXPORT_NAMESPACE`, `BILLING_EXPORT_CH_USER`, `BILLING_EXPORT_CH_PASSWORD`
- `-mode=inspect|once|worker -sink=<approved name> -batch=32` (maximum 128)

CLI is not compiled or run in this batch. The intended build command for the final
same-SHA acceptance is `go build ./cmd/billing-projection-exporter` and its targeted
packages are `./pkg/billingprojection`, `./cmd/billing-projection-exporter`, and
the `TestBillingProjectionDelivery*` model cases on disposable PostgreSQL 18.6.
Both PG fixture families now require explicit
`TEST_PROJECTION_PG_QA=isolated-pg18.6`. Supply
`TEST_MODEL_POSTGRES_DSN` for the narrowly selected model cases and
`TEST_PROJECTION_EXPORT_POSTGRES_DSN` for exporter cases. Use separate empty,
disposable databases, not the same database for both families. Each URL must
name literal `127.0.0.1` or `::1`, an explicit port/password, and a role and database
matching `newapi_projection_fixture_[a-z0-9_]{1,24}`. The sole query option is
`sslmode=disable`. Inherited `PG*`, application DSN/Redis overrides and simultaneous
lane-COMMIT opt-in are rejected. No external endpoint, DSN fallback or query-based
endpoint override is accepted. Do not print real fixture passwords in evidence.

The shared test-only `internal/projectiontestpg` preflight validates the materialized
pgx configuration, rejects TLS/fallback targets, and passes that exact configuration
to `stdlib.OpenDB`, never reparsing the raw DSN. For initial TestMain/schema/migration setup and generated-schema cleanup,
the same pinned native SQL transaction verifies actual endpoint/database/role
immediately before that setup or cleanup DDL,
database ownership, PostgreSQL 18.6, persistence settings, and (for initial setup)
absence of preexisting user relations. It does not provision a cluster, create a
privileged identity, or grant the fixture operator more permissions. The existing
minimum-role case still requires separately approved role-management privileges
inside that disposable cluster. Each delivery fixture has its own schema and the
exporter uses only an in-process loopback mock, not an external analytical sink.

Additional test-only ownership is `model/task_cas_test.go`: only the explicit
projection opt-in follows the guarded TestMain startup and bounded, pinned
migration transaction. Ordinary TestMain paths and unrelated suites are unchanged
and are NOT qualified by this patch; their historical DSN behavior must not be
used to bypass this opt-in. Later role/grant and intentional fault-injection DDL
in the established fixtures use the exact-config checked pool, but do not repeat
the same-transaction preflight for every statement. This patch does not claim
such per-statement guarding or runtime qualification of those cases. Pure allowlist cases live in
`internal/projectiontestpg/fixture_test.go`; they never connect. These fixtures
are authored but not run. Do not run broader suites as a proxy.

## Pinned writer transport for isolated qualification (source only)

The existing exporter is still explicitly enabled and its default
`-ch-transport=legacy` behavior is unchanged. A separate
`-ch-transport=pinned-qualification` can be used only with `-mode=once` or
`-mode=worker`. It runs the same claim/insert/ACK pipeline, but rejects
the destination or credentials before opening PostgreSQL if the strict CH
configuration is invalid. This mode does not authorize migration, deployment,
a real connection or the use of production data. It does not qualify the PG DSN.

For a separately authorized disposable CH instance, set the existing
`BILLING_EXPORT_APPROVED=true`, use an approved `BILLING_EXPORT_PG_DSN`, and set:

- `BILLING_EXPORT_CH_ENDPOINT=https://127.0.0.1:PORT/`,
  `BILLING_EXPORT_CH_ALLOWED_HOST=127.0.0.1`. An explicit canonical port is
  required. No DNS, HTTP, URL credentials, remote host or redirect is allowed;
  unset `BILLING_EXPORT_LOOPBACK_TEST` for this profile.
- `BILLING_EXPORT_CH_QA_CA_FILE`: a regular local file (maximum 64 KiB), containing
  only the independently provisioned private CA PEM bundle.
- `BILLING_EXPORT_CH_QA_LEAF_SHA256`: exact 64 lowercase hex digits of the
  independently inventoried serving leaf certificate's DER bytes. Do not
  learn trust on first use. Verify that the leaf includes the IP SAN.
- `BILLING_EXPORT_CH_USER`: dedicated non-`default` INSERT-only writer.
  `BILLING_EXPORT_CH_PASSWORD` is that credential, not the reader's, the PG
  account's, or the DBA's. Continue sourcing secrets without shell history,
  process arguments, traces or evidence files.
- Existing explicit database, table, namespace and sink ID; use the exact
  same URL spelling (including trailing slash) to compute the destination
  hash for readback. Trust configuration is not part of that hash.

The writer validates the CA chain and IP SAN normally with TLS 1.2 or later,
then checks the leaf fingerprint. A wrong root or leaf fails before any HTTP
application request is sent. The strict profile owns an HTTP/1.1-only
transport and an exact loopback dialer. It inherits no process-default dial or
alternate-protocol hooks, uses no proxy and does not reuse connections. Use only a direct isolated server, not a local
forwarder into production. Rotate certificates by independently approving the
new CA/pin and stopping/recreating the worker with the new settings; do not fall
back to `legacy` to get a qualification pass. A certificate rotation with the
same destination does not reset existing claimed/delivered state.

### Separate access controls, forward/recovery worksheet

Transport trust, database privileges, and durable receipt are three independent
checks. The profile changes none of the following roles. Create them only in the
authorized disposable environment under a different setup principal, inspect
effective as well as direct/implicit grants, lock down role membership and
search path, and retain the exact reviewed grants without passwords:

| Identity | Minimum required access | Must not have |
| --- | --- | --- |
| PG exporter | CONNECT, schema USAGE; SELECT `billing_projection_events`; SELECT/INSERT `billing_projection_sinks`; SELECT/INSERT/UPDATE `billing_projection_deliveries` | Financial tables, source writes, sink updates/deletes, DDL, inherited or privileged roles |
| PG independent verifier | CONNECT, schema USAGE; SELECT only on `public.billing_projection_sinks` and `public.billing_projection_events` | Exporter delivery writes, source writes, owner/Key table access, DDL or inherited privileges |
| CH exporter | Direct INSERT on the single approved raw table, no assigned/default roles | SELECT raw rows/reports, other namespaces' tables, DDL, mutations, table functions, grant options |
| CH independent verifier | Direct SELECT on raw table + `system.tables`, `system.users`, `system.row_policies`; no assigned/default roles, `readonly=1` as an additional restriction | INSERT, mutations, DDL, external table functions, unrelated synthetic data or implicit/inherited grants |

The PostgreSQL exporter still uses the current DSN transport, untouched by this
profile. For TLS-qualified PG, require single inventoried direct address and
explicit `sslmode=verify-full` plus the approved server-root bundle, verify the
materialized driver configuration has no alternate/fallback connection targets,
and prove the live role, database, TLS session and endpoint on independent
connections. A loopback `sslmode=disable` fixture can verify accounting/ACL
semantics only, not this TLS requirement. Confirm least privilege with isolated
canary denials under the actual runtime identities, not a DBA session using a
name as a label. Restrict broad `PUBLIC` grants separately. An INSERT-only CH
identity is isolated by **table**, not by namespace in a shared raw table; allocate
a dedicated raw table or database for each separately authorized data domain.

After non-force push and readback of the final development SHA, retain the exact
source tree, dependency/runtime digests, TLS/role inventory hashes, synthetic
cohort IDs and durability configuration. Use the dedicated tests from this
change only in that approved isolate. Then:

1. Pin PG 18.6, the exact CH runtime and persistent volumes; verify the separate
   claims/ACK schema before starting any writer. Use the ordinary workload gate
   independently with analytics disabled; this profile is not a replacement.
2. Record a known synthetic settled and a held/unknown request in PG. Only the
   settled event may be exported. Start pinned `once` with a fixed sink ID and
   bounded batch. Capture actual successful insert, exact delivered generation
   and one logical CH row for the settled ID. A zero claimed batch is not proof.
3. With the same synthetic cohort, separately exercise service loss before
   insert, unknown insert response, and loss of the writer after durable CH
   insert but before PG ACK. For the last case, require observed PG not-ACKed and
   independent CH raw presence before reporting that fault was hit. Use an
   explicitly scoped fault harness; do not substitute a proxy that bypasses
   the direct TLS test. Existing mocks can test protocol handling only, not
   database durability. Wait for the original live lease and retry deferral
   to expire; observe generation advancing on claim and stale-generation ACK
   refusal. Replay preserves a single canonical tuple; record raw duplicates
   separately. Nothing retries inference, changes a wallet, or releases funds.
4. Restart CH and PostgreSQL with the same volumes; verify the exact IDs/hashes,
   unchanged funds and authoritative settling rows. Independently read committed
   PG data under the verifier role, then CH raw rows using the workflow in
   [ClickHouse independent readback](clickhouse-readback-qualification.md).
   Compare every original ID and complete wire tuple; no missing, extra, changed,
   conflicting or truncated result passes. Test deny cases independently with
   synthetic canaries. Inspection exit 0, ACK counts or HTTP 200 are insufficient.
5. For restoration or recovery out of sync, stop old/new workers and readers,
   preserve raw/sink/outbox tables and the evidence. If a CH snapshot lacks rows
   which PG has already ACKed, `pending=0` does **not** imply recovered. Verify
   retained immutable PG evidence for every needed ID. Do not clear ACKs/delete
   raw rows/reassign a sink binding. Any full replay to a new table/database
   requires separate migration approval, a new sink ID and namespace, bounded
   replay, conflict checks and a complete reconciliation before reports switch.

Expected evidence labels: `not_run`, `failed`, `transport_only`,
`capture_only`, and `qualified` only for the exact reviewed isolate and scope.
New source tests cover CA/pin validation, legacy digest compatibility, and a
local TLS server rejecting wrong pin/root before delivery. No tests, schema
changes, external connections or migration were run for this source patch.

## Delivery, crashes, dedupe and conflict detection

Claim and ACK are separate PG transactions. HTTP is between them with no PG row
lock held. Claim generation only increases; expired/superseded ACK fails. A worker
crashing after CH insert but before ACK may replay the immutable event. A lost
HTTP response or a generic proxy HTTP 200 is not confirmation. Synchronous
ClickHouse HTTP must return 200, the same query ID, and an empty INSERT response.
A matching header is a protocol guard, not independent cryptographic proof of
storage; trusted endpoint and durable CH configuration still require validation.

No lease expiry releases money or retries inference. Never clear cursors to hide
lag. The raw table is append-only MergeTree, not ReplacingMergeTree: background
merges must not erase conflicting payload hashes. All aggregates MUST use the
canonical view grouped by (namespace, request_id). Only identical payload tuples
`(user_id, source, actual_quota, settled_at, version, payload_hash)` map to one
event. Different tuples throw an error instead of quietly choosing a winner,
including when a changed field carries a stale or copied identical hash. The
independent conflicts view uses the same tuple and identifies poisoned IDs.
This does not verify the hash of a single row or prove it came from PG: corruption
with no conflicting second version still requires per-ID source reconciliation.
Raw count/sum
will overcount legitimate replay and is not an accepted business report.

This uses more storage than a replacing table. There is no automatic TTL, trim,
or archive. A separately approved retention policy must preserve per-ID immutable
source evidence and conflicts. Reconcile every canonical ID/hash against PG; a
healthy aggregate alone cannot prove no missing rows. Never filter a conflict out
and describe the remaining result as complete.

Shutdown stops new claims. Interrupted requests keep their lease and are eligible
for replay later; one ACK can have succeeded before an ACK failure. Replay must
verify rows, not require raw CH row count to equal request count. Removing the
binary stops export only, no wallet rollback or schema shrink.

## Required gates, still NOT RUN

- Fresh/additive/repeated PG migration and minimum-permission real claim/ACK;
  include late committed source insertion older than previous scan.
- Concurrent claim, lease expiry, stale generation ACK, invalid payload, changed
  endpoint, crash after insert, DB loss before ACK, and context cancellation.
- Loopback mock rejects malformed/missing query ID, redirect, timeout, 4xx/5xx;
  no secrets or Key ID in outbound wire/log; test server never paid upstream.
- Real isolated CH inserts duplicates, canonical count/quota and daily totals
  remain stable. Each exported non-key field must independently cause a conflict
  when changed under the same ID, including stale/identical hashes. Duplicate
  corrupt rows must not inflate the variant count. Both canonical `count()` and
  quota totals must reject the conflicting dataset. Collect PG source vs CH
  export-map checksums per ID.
- End-to-end dedicated PG role cannot write wallet/events; CH role cannot read
  across namespaces. Verify an actual positive delivery, not a zero-row pass.
- The anti-join claim scanner restarts from source events each batch to avoid missing
  late commits. It may scan a large delivered history and is not yet a proven fast
  cursor. EXPLAIN, index/queue-scale and CH durability capacity must be measured
  before claiming hot-path improvement. The existing feature flag remains OFF.

`maintenance-readonly.sql` is a diagnostic template, not an instruction to alter
production autovacuum or indexes. 20% of 10 million tuples is ~2 million before
the scale term; apply per-table changes only after production-specific approval.

## Durable retry deferral revision (source only, NOT RUN)

The explicit optional delivery migration now adds `failure_code`,
`failure_count`, `retry_after`, and an index to the existing per-sink delivery
table. It does not add another ledger, migrate source events, or run at gateway
startup. Existing hash, generation, lease, and ACK values are retained. Fresh,
old-schema upgrade, repeated migration, and minimum-role fixtures are authored,
not executed; this is not a migration-success claim.

**Old and new exporter binaries must NOT overlap.** The old exporter ignores
retry metadata and could claim deferred rows or accept their late ACKs. Before
an authorized migration, stop/drain all old analytical consumers, verify their
processes and database sessions are gone, and revoke their old write identity.
A replacement exporter uses a distinct approved least-privilege identity. Merely
waiting for a lease to expire does not exclude an old process. No gateway or
billing-writer migration is part of this consumer change. If exclusion cannot be
proved, leave export disabled. Rollback is stop/disable the new consumer, retain
source/delivery tables and added columns, and inspect/reconcile the backlog; do
not restart the old exporter or delete metadata to make it appear recovered.

A corrupt source row, conflicting immutable hash, or exhausted generation is
retained under its sink with one of `invalid_source`, `payload_conflict`, or
`generation_exhausted`. Its next observation is deferred 60 seconds. A new
invalid row receives generation 0 with no lease, which is not dispatch authority.
Conflicts preserve the original stored hash and generation. No bad ID is ACKed,
deleted, overwritten, or permanently skipped by a high-water cursor. SQL or
transaction-commit failures remain errors and roll back claims, not successful
skips. This change is ONLY for the per-sink exporter; it does not repair the
separate PostgreSQL shadow `ProjectBillingBatch` consumer.

Once a valid row has a claim, a wire validation rejection records
`wire_rejected`; an unconfirmed synchronous insert records `insert_unconfirmed`.
The latter includes ambiguous/partial delivery, not a proven absence at the sink.
Deferral retains the original lease and generation, and sets the next retry no
earlier than both lease expiry and 60 seconds after deferral. The same generation
cannot defer twice or ACK after deferral. Its successor must pass the original
sink/hash/generation claim checks. A canceled request or unavailable PG may prevent
persisting the deferral: the command exits nonzero, retains the unknown claim,
and does not assert a durable result. A deferral is never a model retry, financial
refund, reservation release, or settlement confirmation. Readback does not ACK.

First attempts keep bounded batches. Previously failed rows retry individually,
with fresh rows first, so a deterministic bad sink row does not repeatedly poison
healthy siblings. The first failed batch can still leave healthy siblings unknown;
only later individually confirmed inserts ACK them. There is at most one insert
per group in a batch, at most 128 claimed rows, a 25-second batch context, and no
immediate retry of deferred rows. Deadline/cancellation still stops processing;
unprocessed claims keep their leases and are not counted as completed. This is
not a throughput guarantee under a continuously failing sink or a corrupt backlog
larger than processing capacity. Capacity, deadlines and scan cost need real
isolated acceptance before activation.

`worker` prints batch `claimed`, `acknowledged`, and durably `deferred` counts,
including partial counts on failure. Nonzero deferrals also emit the fixed alarm
`analytical_backlog_requires_attention`, not raw errors or payloads. `once`
returns exit code 3 if this batch deferred anything OR the final read-only
inspection still finds prior failed pending work. A zero-size batch is not proof
that deferred work was completed. Once-mode prints the final inspection and
`backlog_drained` flag. **Exit 0 means this batch succeeded, not that all work is
drained**: unexpired claims from another/crashed worker can still be pending.
Only a final inspection with `pending=0` (therefore no leased pending work), plus
per-ID source/sink reconciliation, can support a completion claim. `inspect` uses an already-bound sink and a
five-second read-only repeatable-read snapshot; it prints pending, ACKed, due,
leased, deferred, prior-failed counts, oldest times, and fixed failure categories.
It returns 3 while failed pending rows remain. Deferred and leased may overlap,
so those counts must not be summed as mutually exclusive states. Inspection does
not repair rows, insert a binding, advance cursors, or send HTTP. Expensive full
backlog inspection is explicit (or once-mode final check), not every worker tick.
Operators must alert on failed counts and oldest timestamps, investigate source
or sink defects, and reconcile immutable IDs before calling the backlog complete.

Authored regressions, all NOT RUN in this source-only batch:

- A corrupt oldest row is durably deferred and the next healthy row can claim;
  the corrupt row remains visible and retries with a saturated-safe counter.
- Payload conflict and generation exhaustion preserve original evidence and
  cannot ACK; deferred unknown generation rejects late ACK and repeated deferral.
- Canceled deferral and a database constraint failure do not become silent skips.
- Old schema migration twice preserves existing delivered records and defaults.
- Real-PG/loopback-mock exporter: initial deterministic bad batch remains unknown,
  later isolated retries deliver healthy siblings, with exact recorded HTTP
  attempt ID lists and untouched original source rows.
- HTTP 200 without matching query confirmation remains unacknowledged; a second
  batch does not immediately replay it, and inspection still shows failed backlog.

Remaining runtime gates include concurrent claim/defer/ACK races, minimum-permission
upgrade + read-only inspection, real sink durability/deduplication, source-to-sink
per-ID reconciliation, cancellation after possible sink persistence, pending-row
scale/EXPLAIN, and old exporter exclusion rehearsal. None has been run or passed
for this revision. No production, migration, build, or deployment was performed.
