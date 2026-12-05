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
- `-mode=once|worker -sink=<approved name> -batch=32` (maximum 128)

CLI is not compiled or run in this batch. The intended build command for the final
same-SHA acceptance is `go build ./cmd/billing-projection-exporter` and its targeted
packages are `./pkg/billingprojection` and the `TestBillingProjectionDelivery*`
model cases on disposable PostgreSQL 18.6. Do not run broader suites as a proxy.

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
canonical view grouped by (namespace, request_id); identical replay hashes map to
one event, while multiple hashes throw an error instead of quietly choosing a
winner. The independent conflicts view identifies poisoned IDs. Raw count/sum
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
- Real isolated CH inserts twice, canonical count/quota stable, raw conflict query
  detects tampered hash. Collect PG source vs CH export-map checksums per ID.
- End-to-end dedicated PG role cannot write wallet/events; CH role cannot read
  across namespaces. Verify an actual positive delivery, not a zero-row pass.
- The anti-join claim scanner restarts from source events each batch to avoid missing
  late commits. It may scan a large delivered history and is not yet a proven fast
  cursor. EXPLAIN, index/queue-scale and CH durability capacity must be measured
  before claiming hot-path improvement. The existing feature flag remains OFF.

`maintenance-readonly.sql` is a diagnostic template, not an instruction to alter
production autovacuum or indexes. 20% of 10 million tuples is ~2 million before
the scale term; apply per-table changes only after production-specific approval.
