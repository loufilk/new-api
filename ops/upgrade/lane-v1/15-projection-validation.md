# Sealed asynchronous lane statistics: source handoff

This is **unrun source**, not accepted production code, financial authority,
an enabled worker, a migration, or a measured performance improvement. All
four new tables are sealed. No constructor, environment flag or application
registration opens the private store. Do not install/unseal on a live database.

## Separation and recovery

1. A lane settlement commits its immutable event and original financial owner
   as before. This change adds **no event trigger or settlement hook** and
   no synchronous statistics operation. There is no new SQL dependency in that
   COMMIT. Shared pool/CPU/I/O can still delay settlement; this does not prove
   resource or timing isolation. Separate budgets and measurement are required.
2. A separate `discover` transaction locks one statistics-only sweep row. It
   captures the greatest visible source ID at the beginning of a sweep, then
   keyset-pages up to that fixed upper key using the settlement event primary
   key. `LIMIT` is applied **before** missing-queue/receipt lookup, so each call
   checks at most 32 visible source IDs and makes at most two bounded eligibility
   probes for each. It enqueues and advances scan progress atomically. Once
   the range finishes, it clears progress and restarts on the next call: an
   event committed after a page and behind its cursor is seen next sweep; growth
   above the fixed bound never extends the active sweep. This is **not** a
   request-ID/transaction-ID commit watermark. Neither `Enqueued=0` nor
   `SweepDone=true` means converged, drained, or no in-flight settlement.
   The 250 ms lock, 2-second statement and 5-second call timeouts fail closed.
   Physical pages visited/IO and maximum time-to-discovery are not bounded by
   SQL LIMIT; MVCC visibility, planner choice, retained history and call cadence
   matter. No trigger, destructive collection or assumed commit-order sequence
   is required for recovery. This is an isolated source candidate, not a claim
   that continuously scanning massive history is a production delivery design.
3. A different outer `project` transaction claims at most 32 pending rows with
   `FOR UPDATE SKIP LOCKED`. It validates the immutable event, inserts one
   retained applied receipt per original request, increments statistics only
   for a fresh receipt, and deletes pending rows in the **same transaction**.
   Exact restored pending duplicates only acknowledge the existing receipt.
   A conflicting receipt aborts the batch. Statistics grouping has deterministic
   lock order and only touches new statistics rows; it never locks or writes
   users, Keys, grants or request financial owners.
   FK checks may acquire KEY SHARE on the already-committed immutable event;
   this is not a claim of zero PostgreSQL locks.
4. COMMIT error/cancellation returns zero counts, not proof of rollback.
   Discovery and projection may safely resume; never resend inference,
   release a hold, or make an additional financial debit based on this result.
   Prepared events from the same transaction are rejected by both the consumer
   SELECT and applied-receipt trigger. Ordinary/user balances are not touched.

Totals are by original lane/epoch/generation/user/Key/channel, with counts,
quota and token quantities. They are not calendar-time buckets: current source
events do not carry a separately immutable settlement timestamp. Queue time is
operational backlog age only and is never relabeled usage time. An analysis
sink may later use these facts without becoming a money authority.

The applied receipt and original immutable event must be retained for replay
uniqueness. Do not purge either while queue repair/replay is possible. A future
statistics rebuild must replay original events into a **new isolated projection
namespace** and atomically replace only reports, never delete current guards
or edit wallets. This patch supplies no auto-rebuild, purge, activation or
production rollback command. A DB superuser can bypass guards; role separation
is still a prerequisite for deployment.

A corrupt oldest queue item fails the whole selected batch closed and can
block that batch repeatedly. This source does not auto-delete, skip or rewrite
such a receipt. Before a live worker is qualified, it needs an audited
quarantine/repair procedure with explicit alerting and retained per-ID evidence.
At present the operator may only inspect the isolated failure evidence; this
document is not authorization to repair production data. Automatic unattended
progress through corruption is not implemented.

## Source checks present, not run

- Canonical event hash changes with owner, epoch/generation, Key, channel,
  quote commitment or original spent offset, even when charge is equal.
- Invalid/zero/negative/mismatched event quantities reject before projection.
- Nil/unsealed capability, nested transaction, cancelled context and batch
  limits reject before SQL.
- Rollback-only real-PG fixture rejects a same-transaction prepared event and
  keeps financial counters unchanged. It is not positive COMMIT validation.
- A separate unrun real-COMMIT fixture covers normal commit, simulated ACK loss
  after a real commit, cancellation after commit and rollback before commit,
  plus exact pending replay and late lower request IDs. It depends on the
  independently reviewed `laneCommittedPostgresFixture` (`59cd680` or successor).
  It changes only COMMIT result delivery, not a real network/process failure.
  Select only `TestBillingLaneV1ProjectionCommittedPostgres` with both
  `TEST_LANE_PROJECTION_COMMIT=isolated-real-commit` and the existing
  `TEST_LANE_OUTER_COMMIT=isolated-real-commit` in a fresh fixture database;
  do not combine real-COMMIT top-level tests against one retained database.
- The same isolated fixture has source cases for an ACK loss around an actual
  committed discovery page, rejection before commit, a history-only page that
  must make progress without claiming drain, and both lower and higher IDs
  committed while a fixed-range sweep is underway.

## Required real isolated-PG acceptance after the test hold ends

Use the final integrated source and an empty `newapi_lane_fixture_*` database,
with the existing isolated GUC/capability fixture, not production or a real Key.
Pin PostgreSQL/Redis versions and record exact source SHA. Required cases:

| Case | Required result |
| --- | --- |
| Settle then commit, discover, project | One applied receipt, exact totals, empty queue, original wallet/Key/grant unchanged by projection |
| Duplicate discover / concurrent project workers | At most one fresh apply per ID, SKIP LOCKED distinct claims, exact sums |
| Reinsert a previously applied pending ID | Exact retained receipt ACK only; no second increment |
| Alter identity/amount/hash in a retained replay fixture | Reject atomically; pending retained and no totals delta |
| Cancel or crash before receipt/totals/queue ACK commit | No partial projection; resuming original events reaches exact totals |
| Server commits then connection loses COMMIT ACK | First call unknown; rescan cannot duplicate stats; final per-ID join exact |
| Late commit below active cursor / above fixed sweep bound | Neither invalidates the current range or disappears; both found in the next sweep |
| Discovery cursor and queue writes fail before / after real COMMIT | Both observed after commit or neither after rollback; zero-result error is not commit/rollback proof |
| Receipt/totals arithmetic overflow or hot statistics lock | Bounded failure, source financial state unaffected, retry retains evidence |
| Discovery on production-size synthetic retained history | EXPLAIN/latency/IO and sweep duration/backlog age measured with max batches; a logical row budget is not a physical I/O budget |

Do not report these rows PASS until actually run. The current source checks
do not establish multi-process recovery, throughput or physical durability.
