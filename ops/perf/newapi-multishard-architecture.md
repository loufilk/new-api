# NewAPI multi-lane architecture

This is the target design and acceptance plan, not a deployment profile or a
performance result. The starting implementation described here was inspected
at `c6123d1e3e98bcf42d1ae073e8a0eb164ffd2d20`. Use isolated infrastructure
and a local simulated upstream to qualify changes.

## Boundaries

| Layer | Responsibility and current boundary |
| --- | --- |
| Cloudflare CDN/WAF/LB | **Target:** route only to ready origins. Cache static assets, not authenticated responses or SSE; preserve streaming and request identity. The edge does not own dispatch, settlement, or payment retries. |
| Three Go gateways | **Target:** the same gateway binary serves authentication, request policy, routing and upstream relay on each replica; separate control-plane and background work by role and resource budget before splitting services. **Today:** channel snapshots and per-origin HTTP transport pools already exist. |
| PostgreSQL | **Today:** authoritative wallets, quotas, transactions and billing state. The `enterprise_lane_lab` build holds prefunded balances in escrow lanes within **one** PostgreSQL database. It is not physical database sharding or an ordinary-build feature. Other native custody experiments use a separate development build tag. |
| Redis | **Today:** cache and coordination where configured. **Target:** shared rate limits, revision-aware routing/cache coordination and advisory prechecks. Redis is not a second wallet or accounting ledger. |
| ClickHouse | **Today:** an optional ordinary log store; the isolated lane projection requires primary PG and rejects a separate `LOG_SQL_DSN`. **Target:** a rebuildable analytical projection fed by a durable PostgreSQL outbox, not an authoritative input to billing. |
| R2 | **Target:** authorized media, encrypted archives and backup artifacts only. Never use object storage to authorize requests, lock a wallet or act as the live database. |

## Three-replica connection and availability model

For each PostgreSQL server, cap the sum of every **distinct** pool that can
connect at once:

`Σ gateway pools + Σ independent log/worker pools + migration/observation capacity ≤ max_connections − reserved slots − operating headroom`.

A worker or readiness probe sharing a gateway pool consumes that pool's
capacity, not a second pool. Count replacement instances during rolling overlap,
retry/reconnect bursts and standby promotion. PostgreSQL reserve settings and
measured pool use must agree with the deployment budget.

- The [32-lane single-instance fixture](enterprise-lane-32-lab.md) allows
  `SQL_MAX_OPEN_CONNS=120` with PG `max_connections=150`. Three such pools
  allow **360** client connections before other users; copying the fixture is
  not a three-node design. Example only: with 150 slots and 30 set aside for
  all other consumers, reserves and headroom, the remaining 120 permit at most
  40 per gateway at three replicas or 30 each with four during overlap.
- The fixture's `96/8` limits are **per-process** SQL admission, released
  after dispatch and before upstream I/O. With three identical replicas they
  permit up to 288 concurrent admissions overall and 24 on one lane, not 96/8
  globally. They do not bound live SSE, earlier auth or later settlement.
  The existing lab refuses a pool no larger than its global admission setting,
  so lower pool caps require recalibrating admission too. Size active streams
  separately against CPU, FD, memory and upstream capacity. Do not hold a
  database connection or SQL-admission permit for a stream's lifetime.
- Existing [liveness and readiness probes](../../controller/health.go)
  separate process liveness from PostgreSQL, optional separate log DB and
  configured Redis pings. Keep replica liveness dependency-free. For the
  proposed topology, readiness must additionally express role-specific schema,
  snapshot freshness and drain state; a ping alone cannot prove a writer is
  safe. Remove a draining origin from new traffic and let existing SSE/WS
  streams and settlement finish. A shared PG/required-Redis outage is not
  fixed by rotating between three healthy processes. Verify failover and
  restart do not introduce two authoritative writers or duplicate workers.

## Financial and projection rules

- **Advisory Redis precheck:** it may short-circuit clearly ineligible work
  with bounded, versioned estimates or direct it to the existing PG admission
  path. Cache misses, stale/revoked policy and Redis failure must not create
  authorization or funds. Use versions, TTL and resync rather than assuming
  Pub/Sub delivery. Rate-limit failure behavior is a separate, explicit policy.
- **Any later Redis escrow:** first fund a finite, unique owner/epoch and
  associated finite-Key budget transactionally in PG. Redis may distribute
  only that allocation; it must not recreate it from an old balance after
  eviction, failover or a lost acknowledgment. An immutable durable request
  owner and dispatch fence must survive recovery before an external side
  effect. Keep unresolved owners held for reconciliation; never infer release
  from expiry, a disconnected stream or an uncertain commit. Reconcile the
  conserved balances and close the old epoch before reassigning its funds.
  Lua atomicity inside Redis is not a cross-store commit or proof of durability.
- **Proposed PG → ClickHouse:** commit settlement and an immutable, versioned
  outbox event together. Use a stable event ID, request ID and payload hash.
  Claim bounded batches; release the PG transaction before network I/O. Mark
  delivery only after ClickHouse acknowledges persistence (use
  `wait_for_async_insert=1` for asynchronous inserts). Lease expiry, crash and
  lost acknowledgments can cause redelivery: retain idempotent projection
  semantics for old events too; ClickHouse's finite insert deduplication
  window is not sufficient by itself. Deduplicate per event ID and version
  before aggregating, even if CH has not merged any parts. Surface lag and
  quarantined mismatches, and keep an auditable rebuild source. Do not drop
  mandatory usage evidence. Stale analytics must not grant credit or trigger
  a refund.
- **R2 and recovery:** minimize stored fields, encrypt archives, restrict
  access and configure retention. Record checksums/version and rehearse
  restoring PG backup plus WAL to a consistent point, then rebuild analytics.
  Declare and measure recovery time and data-loss objectives; an upload receipt
  is not a restore test.

## Phases and exit gates

1. **Establish a reproducible baseline.** Pin source, harness, runtime versions
   and image digests; rehearse isolated upgrades/rollback and read back actual
   versions, pool limits and durability. Compare 16 vs 32 lanes with the same
   environment, traffic, limits and durability, then separate the effects of
   other tuning. Measure offered/accepted throughput, drop reasons, P95/P99
   first content and completion, pool queue/lock/commit time and lane skew.
   A 10,000 RPM run is not 10,000 concurrent requests.
2. **Qualify replicas and hot paths.** Exercise ready/unready/draining origins,
   concurrent requests for one account/Key, Redis loss/recovery, gateway
   restart, PG failover and bounded backpressure. Track admission separately
   from actual in-flight requests, and size N−1 capacity without relaxing
   isolation. Reconcile every synthetic request ID across relay, durable
   owner, usage, Key, wallet and ledger after drain; each authorized success
   settles once, unsent rejects never charge, and ambiguous delivery is
   explained without automatic retry or refund.
3. **Decouple analytics first.** Shadow PG outbox delivery to ClickHouse and
   compare both projections. Test outage, duplicate/lost ACK, bounded backlog
   and rebuild/restore before directing analytics reads to it. Keep existing
   lane projection until its guarantees are preserved in the new path.
4. **Evaluate funded Redis escrow only if PG remains the bottleneck.** Keep
   it behind an isolated experiment until crash/replay/stale-epoch invariants
   and same-condition performance both pass. Consider physical PG sharding
   only if measurements justify it and a separate design accounts for
   cross-shard money, identity, failover and migration.

## References

- Protocol behavior only: [SoleAPI streaming](https://soleapi.com/zh/docs/guides/streaming)
  documents SSE and usage semantics, not its private billing/storage topology.
- Fork code pinned to reviewed commits: [Steve3184 quota reserve](https://github.com/Steve3184/new-api/blob/78418e453c8dfd9e1e2f9769701d1e4923ecb721/model/quota_reserve.go#L105-L130)
  uses Redis Lua but keeps a synchronous conditional SQL debit;
  [micro-one-api task acceptance](https://github.com/mengbin92/micro-one-api/blob/6291256a966b47d1d4ee03d5948363ce57ef2c1f/app/billing/internal/biz/async_billing.go#L366-L425)
  provides a reference for durable settlement input before background handling.
- Platform contracts: [PG 18 connection settings](https://www.postgresql.org/docs/18/runtime-config-connection.html#RUNTIME-CONFIG-CONNECTION-SETTINGS),
  [Redis persistence](https://redis.io/docs/latest/operate/oss_and_stack/management/persistence/),
  [Redis Pub/Sub delivery](https://redis.io/docs/latest/develop/pubsub/#delivery-semantics),
  [ClickHouse async inserts](https://clickhouse.com/docs/concepts/features/operations/insert/asyncinserts),
  [ClickHouse retry deduplication](https://clickhouse.com/docs/concepts/features/operations/insert/deduplicating-inserts-on-retries),
  [Cloudflare LB monitors](https://developers.cloudflare.com/load-balancing/monitors/) and
  [R2 durability](https://developers.cloudflare.com/r2/reference/durability/).
