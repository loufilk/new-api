# Ordinary wallet and recovery capacity evidence, source-only

The collector checks the report contract inspected at
`240fecb5781a0e5066433a5bb9879621b3d53450`, unchanged at its integration base
`ff41955f2a0254c1e9ccaab68670a443bb5b7036`. It is a passive offline reader, not a
worker, scheduler, admission policy or rollout qualification. No tests, builds,
services or SQL were run. No production setting, database, pool limit, billing
owner or runtime file changed.

## Existing source contracts

- `model/wallet_lock_timing.go` emits opt-in `wallet_lock_timing` JSON only after
  the transaction returns, without IDs, amounts, SQL or raw errors. It samples
  PostgreSQL top-level wallet transactions only; default sampling is disabled.
- `model/billing_reservation.go` observes original reservation transactions.
  `model/billing_finalization.go` separately labels normal settlement and
  `recovery_settlement`. Recovery starts timing only after its immutable
  settlement snapshot transaction; the earlier worker claim is outside it too.
- `service/runtime_billing_settlement_recovery.go` admits 32 items per pass with
  an eight-second pass context and two-second periodic interval. The pass has
  up to four workers and each item a five-second context. These bounds are not
  reserved database capacity or measured settlement throughput.
- `service/billing_settlement_recovery.go` returns the number enqueued, not the
  number settled. Row errors are logged; a pass may return nil even if some
  rows failed. Local `lastPassFailed=false` is not proof the backlog was cleared.
- `model/main.go` aliases `LOG_DB` to `DB` when `LOG_SQL_DSN` is empty. Auth,
  relay, recovery, management and other workers can share that pool. A slave
  still runs durable workers. `process_role_policy.go` rejects standalone roles.

## Offline use, only after the required source checkpoint

The collector reads stdin only, performs no networking or SQL, and emits fixed
aggregate categories. It does not echo log prefixes, unrecognized fields or raw
records. Use only isolated synthetic logs in this qualification.

```sh
python3 ops/qa/recovery-capacity/summarize.py < isolated-gateway.log > wallet-stage-aggregate.json
(cd ops/qa/recovery-capacity && python3 -m unittest test_summarize.py)
```

Both commands above are instructions, **not completed validation**. Exit 2
means malformed records, oversized lines, unreadable input or no accepted
samples. An aggregate printed on exit 2 is partial. Missing samples are not
zero latency; ignored ordinary log lines are counted but not reproduced.
The bins are noncumulative and fixed-memory. P50/P95/P99 are nearest-rank bucket
upper bounds, not exact quantiles; null indicates no samples or the unbounded
overflow bin. Never subtract aggregate percentiles to claim a measured stage.

## What remains unmeasured

Pool-and-BEGIN combines pool checkout, connection setup and BEGIN. It is **not**
pure pool wait. Before-wallet-query includes receipt insertion, lookup, locking
and source validation. Wallet-query includes server work, lock wait, transport
and scan. After-wallet-query-to-return is only a client-side lock-hold proxy;
failed COMMIT acknowledgement does not prove rollback. The wallet timing source
exports no database/sql DBStats WaitCount/WaitDuration counters. The parser
cannot invent those counters or distinguish hot/ordinary users from ID-free data.

The snapshot transaction, recovery claim, failure recording, quota cache refresh
and whole-pass lifecycle are outside existing wallet timing. No stage-specific
capacity conclusion is allowed until the owning runtime code adds separately
reviewed bounded aggregate instrumentation. Preserve original error/context and
money semantics; measurement callbacks must not block a locked transaction.

At the inspected base, the core-upgrade `sample.py` performs an all-receipt
`GROUP BY state` every sampling cycle and its blocked-session query is not
database-scoped. That is not a production-scale diagnostics design. Any sampler
change must keep exact post-run and quiet-drain evidence separate from coarse
online samples. Sampled absence of blockers does not prove no short lock waits.

## Narrow next qualification gate

First correlate same-window process-pool counter deltas with the original
reservation/settlement/recovery categories, separately record recovery-ready
age and actual terminal state changes, and preserve ordinary request service
levels. Collect unknown gaps as unknown, not zero. Pool deltas are process-wide,
not per-account or per-operation attribution; PG wait snapshots are sampling.

Do not add fixed split pools, fair queues, batching, or a local semaphore under
an asserted global-protection guarantee. All writers, DB budget, lease rules,
cancellation, crash acknowledgement and drain must be accounted for before any
capacity gate can change runtime admission. Independent per-ID financial
reconciliation remains required and is intentionally **not** replaced by this
privacy-safe aggregate report. This package delivers no measured performance
gain, protected recovery slots, production capacity, or successful acceptance.
