# Wallet timing: pool-wide evidence alongside transaction phases

This is an additive source-only diagnostic. It does not change pricing,
reservation, settlement, admission, pool size, transaction ownership or SQL.
It reuses the existing `WALLET_LOCK_TIMING_SAMPLE_PERMILLE` switch (default `0`)
and the existing `wallet_lock_timing` log. It starts no monitor, goroutine,
HTTP endpoint, gauge or database query. Only already-selected ordinary-wallet,
PostgreSQL, non-nested transaction samples collect these fixed-size snapshots.

## What the new `process_pool` field means

`scope` is always `process_shared_sql_pool`. `before_begin`, `after_begin` and
`after_return` each contain these six **pool-wide** numbers:

- `max_open`, `open`, `in_use`, `idle`: the same `*sql.DB` pool's instantaneous
  capacity and connections, not active gateway requests or SSE connections.
- `wait_count`: cumulative number of connection waits in this process/pool.
- `wait_duration_us`: cumulative connection-wait duration, in microseconds.

The first snapshot is immediately before the existing transaction measurement.
The middle snapshot is immediately after the transaction callback starts, and
the last snapshot is after transaction return. If BEGIN never enters the
callback, `after_begin` is omitted, not fabricated as zero. Unknown/wrapped pools
are omitted rather than unwrapped to a potentially different underlying pool.
The same captured pool is used throughout, even if the global DB is replaced.

`DB.Stats()` reads in-memory counters with the standard library's brief mutex;
it does not wait for a database connection, ping, run SQL or wait on a wallet
row. The middle snapshot's small observation overhead is inside the measured
callback. Collection therefore is not literally zero-cost: compare sampled and
disabled runs before adopting a sample rate. Sampling never changes its error
or accounting path. There are no request/user/Key IDs, amounts, DSNs, SQL texts,
provider payloads or error strings in this schema.

## Attribution limits (important)

All reservations, settlements, admin/report queries, workers and other users
of this same pool contribute. Sample windows overlap. Counter deltas are
**not per-request wait**, must not be added across samples, and must never be
subtracted from a request's latency. Sum-of-waits may exceed window wall time.
Wait count and duration are not necessarily the same cohort: a wait can start
before a snapshot and finish after it. Zero delta does not prove there was no
waiting, particularly while a wait remains in progress. Compare only snapshots
from the same process lifetime/pool; do not stitch counters across restarts.

This does **not** turn `pool_and_begin_us` into pure connection checkout time or
`wallet_lock_query_us` into pure PostgreSQL row-lock time. Their definitions in
[wallet-transaction-timing.md](wallet-transaction-timing.md) remain unchanged.
Server/network BEGIN time, before-wallet owner/identity queries, settlement
intent persistence outside the measured transaction, COMMIT acknowledgement,
other SQL and retry/admission time still require separate attribution.

For a later isolated 3000-RPM exercise, use the existing phase log plus:

1. Rising pool wait counters and pool saturation support **process-pool
   pressure**, even when PostgreSQL shows few sessions waiting. They do not
   identify which account caused it.
2. A large wallet-query span plus existing PostgreSQL `pg_blocking_pids`/Lock
   evidence in a controlled single-wallet fixture supports **wallet row
   contention**. Query elapsed alone is insufficient evidence.
3. Both can be present: blocked wallet transactions occupy pool connections.
   More connections are not a proven fix. Small values at a coarse sample
   interval also cannot exclude short bursts.

No new SQL sampler is added, and no existing QA file is changed. Keep load,
pool limits, durability, release/recovery semantics and host identical between
baseline/candidate before making performance claims.

## Regression source and current status

`model/wallet_pool_timing_test.go` contains deterministic source fixtures for:
no connection acquisition/SQL, callback-not-entered state, unknown/typed-nil
pools, fixed sanitized field schema, pool-wide counter projection, and unchanged
transaction-phase arithmetic/failed-ack semantics. The pre-existing PostgreSQL
wallet-lock fixture remains unchanged.

These new fixtures have **not been executed**. Tests, builds, PostgreSQL/Redis,
servers and load runs are paused by the owner until the planned source changes
are complete. The fixture text is not evidence of success or a performance gain.
Before acceptance, run source fixtures and the existing disposable PostgreSQL
row-lock fixture, then deliberately saturate a separate disposable application
pool and verify that pool pressure is distinguishable from row-lock pressure.
No production database, runtime configuration or traffic has been touched.
