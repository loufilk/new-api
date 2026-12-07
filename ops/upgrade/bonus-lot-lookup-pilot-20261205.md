# Bonus-source lot lookup: isolated PostgreSQL source pilot

This pilot does not modify `ensureBonusSourceAccountTx`, ordinary billing, the
bonus-source allocator, cache or any grant. It has no default build or runtime
caller. The tagged comparison reads an existing synthetic account under the
same account row lock. The original arm calls the actual existing source. The
compact arm retains the state scan, ordered invariant checks, accumulated total,
and final separate owner lot `COUNT`; only individual lot fetches are replaced.

For 2 through 128 distinct positive lot IDs, one `WHERE id IN ?` read collects
lots by ID. It deliberately does not filter owner or discard zero-available
states; every original state is checked against its lot in the original scan
order, including outstanding/expired/revoked/restored state. Batch-read errors
and missing members map to the original lot-lookup invariant error. Final
`COUNT` still catches orphans, and scan/count failures retain their different
ordinary error handling. The same individual lookup pattern is used for less
than two, more than 128, nonpositive or duplicate IDs. There is no retry after
an attempted batch read. The prototype is not an account bootstrap adapter;
its tagged wrapper refuses a missing account before entering either arm.

`TestBonusLotLookupDifferentialPG186` is isolated fixture source, not a measured
performance result. It requires both `newapi_bonus_lookup_pilot` and
`newapi_channel_counter_pilot` tags and the existing explicit disposable PG18.6
channel fixture preflight. It adds only `pg_temp` synthetic relations/columns
inside the already pinned single-connection outer rollback transaction. It
uses the same restricted database owner with no root/role privileges or live
endpoint. The non-parallel fixture refuses an initialized Redis client, changes
only its process-level Redis enabled flag after PG preflight, restores it on
cleanup, and does not initialize or connect to Redis. Missing account (no
bootstrap), missing lot, cross-account, orphan, invalid state, first-lot query
cancellation, paid-only historical zero bonus, bounds and fallback are covered
against the actual original source. The scan instrumentation counts only
lot-relation reads, not queries elsewhere in the debit transaction. A normal
state table primary key makes duplicate lot IDs impossible; the defensive
branch still exists if a caller gives a malformed state snapshot.

## Scope to qualify before any activation

- The account row lock by itself does not exclude old writers, direct SQL,
  disabled hooks, or statement-dependent RLS, mutable views and custom query
  callbacks. At PostgreSQL `READ COMMITTED`, individual `First` statements and
  one batched read can observe different interleavings if lots change without
  first acquiring the original account row lock. A single-row query failure
  and multi-row materialization failure have the same returned invariant class,
  but possibly different statement execution effects; certify a plain immutable
  lot relation with the exact required writers, query hook and privilege model.
- The one `pg_temp` session cannot validate a concurrent writer on the same
  shared row. A separately reviewed synthetic cluster fixture would need TWO
  pinned sessions and shared disposable unprivileged schema. Establish reader's
  exact `users.id = ?` live-row `FOR UPDATE` first. Concurrent authorized writer
  must take the same live user row lock, change that user's target lot/state in
  one committed transaction, and must demonstrably block while both original
  and compact readers are independently fault-barrier tested. After releasing
  the lock the next reader must observe the committed state. A different-user
  writer should remain independent. A bypass writer that ignores the lock is
  an intentionally unsupported negative control, not an equivalence claim.
- The tagged wrapper also checks actual temporary relation OIDs, the already
  approved fixture database/version/application name, naming scope and tx;
  these checks do not replace independently provisioned disposable PGDATA,
  no proxy and no shared/session preloads requirements of the external fixture.
- Full ordinary debit equivalence, user with more than 128 historical lots,
  real concurrency/fault matrix, query plans and same-condition throughput/
  lock-time measurements remain unverified. No tests, build, SQL or fixture
  execution occurred when authoring this source.
