# Legacy batch write drain witness (private, source only)

Base: `b96cf0debb3dd9b3d9fa814d868478b85faead72`. This does not change
production writers, prepare a switchover, activate lanes, or replace the
existing financial owner. There is no flag, scheduler, endpoint, startup,
shutdown, or privilege-change integration. The existing ordinary batch runner
passes no witness and issues the same statements in the same order with the
same log and error handling. Source fixtures were not executed.

## What the witness can and cannot say

The private `batchUpdateWithDrainWitness` can share the existing detach and
single SQL attempt per update, if a future isolated caller runs the process's
batches under one witness from before admitting any producer. Its generation
number is a local comparison label, not a PostgreSQL role, lease or fence.
No user, Key, request, delta, SQL text, credentials, or raw errors are added to
the evidence. The ordinary legacy logs are untouched.

- **Detached:** intended SQL operations from the maps that were swapped out;
  used-quota and request-count entries for one user are counted as one
  operation. An unexpected entry in the retired wallet slot is uncertain,
  not applied or allowed to reach SQL.
- **Applied:** one existing SQL call returned with no error and exactly one
  affected row. This is a driver acknowledgement, not a per-request billing
  reconciliation. Prior accumulation, overflow saturation and quota math are
  unchanged.
- **Uncertain:** detached units without that acknowledgement, including errors
  with positive affected rows, zero or multiple rows, and unattempted units
  after interruption. They are never requeued or replayed, even if a
  particular error might imply PostgreSQL did not mutate.
- **Samples, active and interrupted:** cumulative observations and active ones
  not yet included in their totals. Panic propagation is unchanged; the
  interruption flag is sticky if capture or application did not return. A
  truncated total at the counter limit is explicitly flagged. A clean or
  empty final sample cannot clear earlier uncertainty.

The synthetic fixtures use the same detached-store iteration with fake result
functions, including the existing user-counter combining rule. No test was run
and these test functions do not set up or access a database. The model package's
existing `TestMain` does open and migrate a database: when authorized to run the
fixtures, use a fresh disposable PostgreSQL 18.6 database selected explicitly,
never inherit any test DSN, and do not point the package runner at an existing
database.

## Why it cannot yet qualify a handoff

`service/billing_session.go` can submit non-durable refunds through `gopool`.
`model/token.go` can separately dispatch cache work. `runtime.go` does not
join those detached producers. A query that already executed before privilege
revocation can still be in an old transaction. Empty batch maps, a nil
`FlushRuntimeData` result, or a witness with `Uncertain=0` cannot supply any
of these missing proofs. A killed process also cannot return this in-memory
witness. There is deliberately no predicate that turns this witness into a
successful handoff receipt.

Future isolated activation would first need all of the following:

1. Exact old writer generation, image, database identity/role and affected
   processes, with every producer (including queued detached refund and cache
   work) stopped and joined and no collection gaps.
2. Evidence durably preserved outside the exiting process, and independent
   per-request reconciliation. A failed, uncertain, interrupted, missing,
   overflowing or generation-mismatched observation must block granting a
   new lane budget until reconciled from authoritative existing records.
   Aggregate evidence cannot recreate a non-idempotent delta safely.
3. Separate owner/migrator, old, new and compatible rollback credentials;
   drain old in-flight transactions, then verify that old active sessions,
   reconnects and privilege inheritance cannot perform a write. Keep all
   original funds, owner, grant and idempotency evidence. Stock legacy
   startup is not an authorized recovery writer.

When tests are authorized, run only the matching witness regression first and
then an independently reviewed isolated PostgreSQL role-handoff fixture. Do
not run it on the production cluster. A fixture's aggregate SQL results still
must not stand in for cluster-wide role fencing or financial reconciliation.
