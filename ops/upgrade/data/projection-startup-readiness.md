# Projection startup readiness, source candidate

This change is authored but not executed. It does not activate shadow reporting,
install schema, alter money semantics, or qualify a production rollout.

`BILLING_SHADOW_PROJECTION_ENABLED=true` now requires a bounded readiness read
after the main database is initialized and before listeners/background workers
start. All other flag values preserve the existing no-op behavior with **zero
readiness database calls**. The explicit PG projection CLI checks readiness for
`once` and `worker`; its existing explicit `migrate` and `inspect` modes are unchanged.

Checks use the configured native main PG pool, one read-only repeatable-read
transaction, a 3-second context, 2-second statement and 500ms lock timeouts:

- Primary, default writable PostgreSQL, with the inspection itself read-only.
- The three existing permanent public v1 tables, no RLS/user triggers/rules, and
  unqualified table resolution matching their exact public relations.
- Exact column names/types/nullability, non-generated/identity columns, primary
  keys and valid non-partial pending index. Version means this existing v1 schema
  layout. No table-wide scan claims historical payloads are valid Version=1.
- Producer SELECT/INSERT on events; worker SELECT on all three, INSERT on the
  applied/bucket tables and UPDATE on the events/bucket tables. No grant is added.

Readiness does not alter search_path, assume an index name proves its shape,
perform AutoMigrate, invoke payment or contact ClickHouse. Errors are a fixed
message, not DSN/query/row text. A missing or incompatible table refuses startup
instead of discovering that problem in a customer's settlement transaction.

This is not a continuous security or topology guarantee: the deployment must
still bind all pool connections to the intended primary, restrict DDL/role changes,
prevent unsafe mixed writers and provision the reviewed schema out of band.
Driver/network Commit/Rollback calls must have transport deadlines; context and
server statement timeout do not independently bound a blocked driver commit.
Readiness cannot replace per-ID reconciliation, permissions qualification,
payload/version checks during processing, durable export, or actual runtime tests.

## Regressions authored, not run

- Off/no database dependency; on/nil/canceled input refuses before access.
- Exact schema column identity rejects absent, duplicate, extra, wrong type or
  nullable fields.
- Source placement requires the main gate before listener/worker start and the
  standalone gate before its first batch.
- Existing disposable PostgreSQL harness migrates its own fixture and checks
  producer/worker readiness. Real restricted-role missing-grant/RLS/replica,
  deadline/lock and incompatible-index cases still need full isolated qualification
  before enabling; no such result is implied by these source checks.
