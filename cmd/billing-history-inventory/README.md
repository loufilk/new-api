# Isolated billing history inventory

This command is a **read-only, bounded inventory for a dedicated synthetic
PostgreSQL 18.6 fixture**. It is not connected to gateway startup, migrations,
recovery workers, public APIs, or an administrator action. It does not enable
history deletion, movement, archiving, partitioning, or a production scan.

## Current validation status

Source and regression cases are authored. They have **not been built or run** in
this development stage. No database was provisioned, connected, changed, or
queried for this handoff. A source review does not establish PostgreSQL driver,
permissions, schema, planner, cancellation, or runtime compatibility. Follow the
parent project's integration, checkpoint/push, and isolated acceptance order
before running the commands below.

## Fixed scope and limits

- One direct `tcp4` connection to `127.0.0.1:55486` only. No DNS, Unix socket,
  DSN flag, connection fallback, pool, proxy selector, or caller-supplied SQL.
- Database `newapi_billing_history_inventory_fixture` and role
  `newapi_billing_history_inventory_ro`, neither of which is a production role.
- Exact server version `180006`, UTF-8, a restricted non-owner login with no
  role memberships, no bypass-RLS, no schema creation, and no temporary-table
  or database-creation privilege. No fixture provisioning is performed here.
- A separately provisioned server/session marker must equal
  `newapi-billing-history-inventory-fixture-v1` in
  `newapi.billing_history_inventory_fixture`. A marker alone is not authority:
  endpoint, database, role, TLS, privileges, relation, schema, and plan checks
  must also pass. Do not connect this endpoint to a production tunnel.
- TLS CA and exact leaf SHA-256 pin, hostname verification, minimum TLS 1.2,
  SCRAM-SHA-256 with required TLS channel binding, and no client-certificate
  lookup. Passwords and TLS material are never printed.
- Connection timeout 2 seconds and total command deadline 12 seconds.
  Statement, lock, and idle-transaction limits are checked at at most 5, 1,
  and 3 seconds respectively. PostgreSQL protocol messages are bounded to
  32 KiB. A cancelled or failed read publishes no report.

Every read is in one **repeatable-read, read-only transaction**. The command
qualifies the permanent ordinary heap table `public.billing_finalizations`,
rejects RLS, partitioning and inheritance, holds an `ACCESS SHARE` lock, then
rechecks relation identity and permissions. This read lock can delay DDL for
the bounded transaction lifetime; it is not a lock-free query.

The fixed query projects only request ID for pagination, state, source,
timestamps, and booleans identifying task/recovery references. It never selects
wallet amounts, user IDs, Key IDs, token fingerprints, request or response
bodies, or recovery payload content. Request IDs, cursor values, query plans,
raw state/source values, and driver errors stay out of emitted reports and
diagnostics.

Pagination is primary-key ascending, with 128 counted rows plus one lookahead
per page, and at most 4,096 counted rows. A valid forward canonical primary
index plan is required for **each page** using `EXPLAIN` without `ANALYZE`.
There is no sequential-scan, sort, forced planner, or full-table-count fallback.
A small or empty fixture can legitimately choose a sequential plan; the command
then refuses instead of silently widening its resource use. Missing schema,
index, permissions, or prerequisites likewise produce a fixed failure message.

## Running after the integration gate

Use a clean checkout of the exact accepted source revision with the root
module's pinned Go version and dependency lockfile. Do not disable build VCS
metadata. Build outside the checkout so the command can require a valid clean
40-character `vcs.revision` and `vcs.modified=false`.

```sh
go test ./cmd/billing-history-inventory
go build -trimpath -o /tmp/newapi-billing-history-inventory ./cmd/billing-history-inventory
/tmp/newapi-billing-history-inventory --isolated-pg18.6
```

The independent fixture owner must first provision the dedicated database,
restricted role, marker, TLS endpoint and original compatible table schema. It
must grant only the fixed required reads, not any table/column write privilege.
No such setup or migration is part of this command. Supply these explicit
process variables through the fixture's secret mechanism, not command-line
arguments or committed files:

- `NEWAPI_HISTORY_INVENTORY_PASSWORD`
- `NEWAPI_HISTORY_INVENTORY_TLS_CA_PEM`: exactly one CA certificate
- `NEWAPI_HISTORY_INVENTORY_TLS_LEAF_SHA256`: lowercase 64-hex leaf digest

All `PG*` environment names and `SQL_DSN`, including empty values, are refused.
This prevents ordinary production configuration or libpq service/passfile
configuration from being inherited. Do not paste credentials or raw environment
dumps into reports. Configuration refusal exits 2; connection/query/cancellation
failure exits 1; a successfully committed read snapshot emits one JSON report
and exits 0. No partial progress report is emitted.

## Reading the report

- `snapshot_exhausted=true` means this bounded snapshot contained no further
  rows. `bounded_prefix_only=true` means there were more rows after the 4,096-row
  prefix. A prefix is **not a representative statistical sample** and its state
  proportions must not be extrapolated to the complete history.
- `pg_stat_estimated_live_rows` / `pg_stat_estimated_dead_rows` are advisory
  PostgreSQL statistics, not exact snapshot counts or verified table bloat.
  Missing values are `null`, not fabricated zeroes.
- `settled_refunded_last_update_age_proxy` uses the last-update timestamp of
  ordinary settled/refunded rows. It is **not terminal age**; later log/recovery
  activity can change the timestamp. Null, future, nonpositive, or inconsistent
  timestamps are reported separately. Historical null creation time is counted
  as a null-field blocker even when a usable last-update proxy exists.
- Lane-owned rows, including lane terminal names, remain a separate owner
  category rather than ordinary removable terminal rows. Unknown states,
  sources and bindings do not acquire cleanup eligibility.
- `archive_authorized=false` and `deletion_authorized=false` are unconditional.
  Even an empty result or zero blockers must never become deletion approval.

## Original idempotency remains authoritative

The original `billing_finalizations` receipt participates in wallet and finite
Key settlement, subscription supplement idempotency, task ownership, ordinary
confirmation, refunds, and lane owner/foreign-key relationships. Removing an old
terminal row can make a previously used request ID appear new and permit a
second financial action. A projected ClickHouse acknowledgement, aggregate
counter, or operation header alone is not an equivalent replacement.

This inventory is therefore only evidence for a later lifecycle design. A
future archival implementation must independently preserve global request
identity, original owner and funding sources, duplicate rejection, pending
tasks, retries and recovery, foreign-key references, and supported old-reader
semantics. No retention period, financial mutation, automatic cleanup, or new
archival authority is introduced here.

## Regression scope and remaining acceptance

Authored pure regressions cover anonymous output, original receipt byte-length
validation, empty and capped snapshots, lookahead and duplicate/null keys,
unknown/null/invalid states and timestamps, age boundaries, planner refusal,
and foreign process configuration refusal. They open no socket and use no real
data. They are not substitutes for the still-unrun isolated PG 18.6 checks:
restricted-role/TLS verification, canonical schema and primary index, chosen
plans for exact page sizes, repeated read consistency, cancellation and timeout,
commit failure with no output, and zero data/schema mutation. Record those
results against the same final source revision before calling this tool usable.
