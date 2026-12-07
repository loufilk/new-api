# Sealed per-request settlement: source-only handoff

Status: implemented source, **NOT RUN / NOT ACCEPTED**. No test, SQL, build,
service, transport or production operation was executed for this increment.
No live constructor or worker registers `PaidLaneV1Store`; all table seals remain.

## Boundary

`PaidLaneV1Store.Settle(ctx, originalRef)` owns exactly one outer transaction.
It rejects an incoming transaction before SQL. The internal helper claims a
transaction-local original request ID before locking owner then grant. This
prevents successful helper calls for different requests from batching with
owner→grant→another-owner order. Failed savepoints release both their new
binding and locks. Existing arbitrary caller-held locks are NOT made safe by
this latch; external SQL writers must remain fenced. The GUC is trusted-adapter
ordering protection, not a privilege or security boundary.

The receipt's event ID alone is a prepared identity, not proof of COMMIT or
counter projection. Only the outer facade's successful ACK plus live context
sets `Committed`. Error/cancellation/ACK loss returns an empty receipt without
asserting rollback. An exact original-ID lookup/retry can resolve a persisted
terminal event; it never sends again, changes price or switches billing owner.

Settlement rechecks immutable native usage and the original quote; review,
unknown, absent/malformed evidence and zero charge cannot settle. It releases
only that request's unused hold to the SAME prefunded lane. Root paid wallet,
original Key remaining/used quota and live counters do not change. There is no
live settlement projector. Same `(lane_id,funding_epoch,spent_before)` cannot
support two distinct positive event deltas; a distinct holder generation may
not rebind an old event.

## Added regression sources (all UNRUN)

`model/billing_lane_owner_settle_v1_test.go` includes:

- event original lane/epoch/generation/Key and actual-positive checks;
- exact usage/quote recomputation and malformed/review rejection;
- zero/default capability and caller-owned transaction rejection before SQL;
- already-cancelled context returns no receipt and issues no SQL;
- real PG rollback-only schema fixture, reserve→dispatch→observe→settle;
- original frozen price still used after group-version/Key status changes;
- same original event replay, root quota/counters unchanged;
- a different second request rejected after successful first settlement;
- failed first savepoint does not strand a later valid second request;
- unknown/review/cancel leave holds intact and produce no settlement event;
- independent SQL UNIQUE-offset probe plus adjacent-positive-offset acceptance;
- deferred orphan-event refusal and deferred constraint checking.

The independent UNIQUE probe disables only the prepare trigger inside an
isolated rollback-only transaction to reach that specific constraint. It is
NOT a supported settlement writer or a whole-system correctness claim.

## Still required after the user's test hold is released

Use the dedicated empty `newapi_lane_fixture_*` PostgreSQL fixture selected by
`TEST_MODEL_POSTGRES_DSN`; never production or SQLite. All new source tests are
uncompiled. They intentionally roll back and do NOT prove outer COMMIT ACK loss,
process crash, after-COMMIT context cancellation, or two-process cancellation
races. Add a separately gated disposable-PG outer-COMMIT fixture before any
runtime qualification; compare original-ID event/wallet/grant before/after,
including a real committed transaction whose ACK is deliberately lost.

Concurrent owner/grant ordering, original-writer fencing, dispatch transport,
live counters/projector and public API integration remain outside this slice.
