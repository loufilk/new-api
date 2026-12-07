# Explicit PostgreSQL projection readback (source-only, HOLD)

This unit adds an **uncalled** read adapter, not a runnable acceptance command.
No database, endpoint, login, role grant or environment default is configured.
No source query, fixture, test or build was executed while preparing it. A
successful simulated driver test, when eventually run, is not a real PostgreSQL
acceptance result. Keep production rollout and all readers on **HOLD**.

## Required independent preflight

Before an authorized caller can use this source, verify the actual connection's
endpoint/TLS identity and the intended database. Provision/review a dedicated
SELECT-only login with access only to `public.billing_projection_sinks` and
`public.billing_projection_events` plus the required catalog observations.
Check direct, inherited, PUBLIC and SET ROLE privileges, table ownership,
security-definer functions, RLS policies, views/replacement relations and schema
ownership independently. The adapter rejects superuser, BYPASSRLS, CREATEROLE,
CREATEDB and replication roles and requires current_user = session_user = the
explicit pin, but those checks do NOT establish least-privilege authorization.
READ ONLY and a matching database/role name are NOT endpoint or grant proofs.
Do not pass the application's general-purpose pool or use `model.DB`.

The supplied `*sql.Conn` must be a dedicated already-open, independently
qualified connection. The caller owns its lifetime; do not share it concurrently.
Only `public` is supported. No fallback to another schema, ambient search_path,
primary/replica endpoint or credentials is provided. A copied database with the
same name and rows cannot be distinguished by these structural checks.

Pin a canonical `billingprojection.ClickHouseTarget` independently, and select an
explicit approved cohort of 1..128 distinct request IDs. Validate the actual
immutable sink registration; do not bind/rebind a sink as part of verification.
The stored destination digest binds the canonical namespace/database/table/URL.
Namespace is not independently stored in the PG sink row; equality establishes
only this existing digest binding, not authorization of an analytics endpoint.

## Read boundary

`NewBillingProjectionPostgresReadback` validates arguments but performs no I/O.
A future explicit `ReadCommittedProjectionSample`:

1. validates the bounded canonical cohort before BEGIN;
2. opens one repeatable-read READ ONLY transaction with a five-second context;
3. sets local statement (4s), lock (1s) and idle-in-transaction (5s) timeouts;
4. observes database, session/current role, role flags and transaction settings;
5. selects the exact sink by bound ID, LIMIT 2, and rejects missing/duplicate or
   mismatched stored registration;
6. selects explicit source columns for only the requested IDs with placeholders,
   LIMIT n+1 and no offset; detects missing, extra, duplicate, malformed, scan,
   iteration, close, timeout and cancellation failures;
7. validates original private checksum, original numeric Key identity and
   `common.MaxQuota` with the existing pure helper, then produces only the public
   wire tuple with its separately computed public checksum;
8. returns exhausted evidence only after confirmed COMMIT and a post-COMMIT
   cancellation/deadline check. No private checksum,
   numeric Key ID, DSN, driver detail or raw rows enters the result/errors/logs.

The five-second context does not by itself hard-bound driver Commit/Rollback,
whose database/sql driver methods have no context parameter. Independently
configure and verify finite driver/network read/write timeouts for those calls.
The reader never starts a goroutine to abandon a transaction. A driver returning
success after cancellation cannot yield evidence because context is checked
after COMMIT. Real driver disconnect/timeout closure remains an acceptance gate.

There are no writes, migration, grants, delivery claims, ACKs, dispatches,
settlements or financial mutations. No user or provider request data is read.
There is no automatic retry or partial repair. Missing rows cannot be filled from
another transaction; an explicitly authorized retry must repeat the whole cohort
and is a different observation. Errors yield zero evidence. On uncertain COMMIT
or disconnect the caller must not query CH using a partial/previous sample.

Only after successful return may a separately authorized CH reader run. PG and
CH do not share an atomic snapshot; a mismatch/lag must never be called a proven
financial loss or repaired by changing either store. A comparison of this cohort
is not a continuous/full-ledger audit. No verifier command/caller is installed.

## Unrun regression source and required real-PG acceptance

The companion `_test.go` uses an injected database/sql fake connector, with no
sockets, to exercise typed transaction options, parameterization, bounded results,
fail-closed identity checks, malformed/checksum/MaxQuota data, cancellation,
iteration/scan/close/commit failures and exact public-wire output. These tests are
source only and have NOT run.

**Do not run `go test ./model` without the separately approved disposable PG
fixture.** The existing package TestMain opens/migrates unrelated model tables
before any selected test and otherwise defaults to SQLite. That is not this
reader's connection or authorization. No TestMain changes are part of this unit.

Before integrating any caller, run focused real PostgreSQL 18.6/18.7 acceptance
in the approved isolated fixture with the separately reviewed SELECT-only role:

- committed source pair succeeds; an uncommitted event is absent; a concurrent
  insert/update after the first snapshot observation cannot complete a partial
  cohort or change the sink/event pair;
- changed sink digest, moved schema, wrong database/session role, insufficient
  SELECT, RLS-hidden cohort and non-table replacement fail without any writes;
- canceled query, lock timeout, statement timeout and socket loss yield zero
  evidence, roll back, and leave no idle transaction; COMMIT ambiguity yields no
  evidence; close/discard the dedicated connection after an uncertain outcome;
- verify private original Key hash changes are checked, >MaxQuota is rejected,
  repeated/missing/extra IDs are refused, and raw driver errors never leak;
- record request IDs privately and prove transaction closure before the CH
  request, bounded total duration and unchanged financial/projection records.

No runtime success, PG-version compatibility, read-role qualification or
performance claim is made by this source-only delivery.
