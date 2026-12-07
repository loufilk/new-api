# Funded wallet lanes and strict settlement batches

Branch: `dot/newapi-funded-lanes-20261207`  
Base: `f4e8f54ef83ff3c8bb44f1ba690047890b2455cc`

## Delivery stages

1. Authorize an independent runtime installation with pinned database identity,
   writer generation and paid-only wallet/finite-Key escrow. Preserve sealed
   laboratory fixtures and all ordinary wallet behavior by default.
2. Route enrolled native Chat requests through immutable funded lane owners,
   a single fenced outbound attempt, complete buffered/SSE usage evidence and
   per-request durable settlement. Allocation and return touch the root wallet;
   individual lane requests must not.
3. Add opt-in, bounded same-user refund settlement batches with one user-wallet
   update, exact original-owner identity, continuous ledger balances and atomic
   owner/counter/outbox commits. Preserve ambiguous-commit recovery.
4. Isolate lane/ordinary/recovery database capacity, supervise admission and
   drain, and export actual per-request timings and pool/lock evidence.
5. Validate PostgreSQL 18.6 fresh installation and upgrade/idempotency, ordinary
   regressions, replay/crash/revocation and ClickHouse catch-up. Use a pinned
   binary and fixed-arrival-rate real HTTP/SSE harness, including long streams,
   a 30-minute hot-user/ordinary-user run and higher-rate stair steps.

## Progress

- Independent checkout and remote branch created from the reviewed base.
- Development PostgreSQL fixtures use new data directories and dynamic ports.
- Runtime model, strict microbatch and acceptance harness are being implemented
  independently; the serving adapter and lifecycle are being integrated here.
- Strict paid-only measured-refund batching passed PostgreSQL 18.6 model and
  service tests. Coverage includes continuous per-ID balances, one wallet/Key/
  channel update per batch, overlapping batches, original Key revocation and
  deletion, rollback boundaries, ambiguous COMMIT, duplicate waiters, queue
  bounds, cancellation, shutdown drain and recovery takeover.
- Opt-in batch observation reports actual job queue/settlement time, unique
  request count, SQL statement and root lock counts, including poisoned-item
  retries. The first focused runs completed in 6.118s (model) and 2.586s (service).
- The independent acceptance harness has 29 passing validation tests and real
  PostgreSQL 18.6 / Redis 8.8 / native HTTP+SSE infrastructure smoke results.
  An owned ClickHouse 26.11.12.3 instance also passed pinned TLS and separate
  reader/writer privilege checks. These infrastructure results do not qualify
  gateway performance or accounting; the pinned end-to-end campaigns follow.


- The qualified funded runtime now has a real installer, restricted roles and
  executable/database/generation binding, independently owned request/control
  pools, explicit provider billing bounds and a version-2 immutable quote.
- The native HTTP path reserves before its single fenced dispatch, captures
  complete buffered or SSE usage, commits per-ID settlement/event/outbox, and
  supervises original-evidence recovery, batched usage counters and durable
  usage-log correction. Partial or ambiguous delivery retains the original hold.
- Repeated operator funding and gateway restart passed the real CLI diagnostic
  after the retained-state startup guard was qualified. A second real-ingress
  diagnostic exposed the valid initial group configuration version 0; runtime
  authorization and quote v2 now support that baseline while preserving the v1
  fixture contract and fencing first INSERT/rename of the group version.
- PostgreSQL 18.6 model tests passed both baseline-0 and positive-version
  installations, exact replay/return, same-Key grants, immediate revocation and
  original sealed regressions. Root wallet and Key rows held FOR UPDATE by a
  separate transaction did not block the funded request path; observed root
  financial lock counts were 0/0.
- The upgraded service fixture passed 15 scenarios through real GenRelayInfo,
  token estimation, output reservation, native body preparation, final validation
  and HTTP/SSE. Provider-qualified holds remain independent of local input-byte
  estimates. Native usage collection does not depend on ForceStreamOption or
  generic body conversion settings. The package completed in 7.925 seconds.
- Usage-log reconciliation passed 15 PostgreSQL scenarios in 3.296 seconds,
  including original-quote correction, delayed log arrival, lost display ACK,
  identity conflicts and bounded concurrent claiming. Runtime drain tests passed
  in 0.076 seconds, including joining settlement workers before final flush.
- The harness now defaults to 64 grants, preserves complete compressed process
  logs, verifies the terminal usage frame separately from the finish frame,
  records database/WAL/free-space observations, and drains the independent usage
  log queue before financial reconciliation. Its 33 directed checks pass.
- Core implementation is checkpointed; full gateway throughput, 120-second SSE,
  30-minute stability, rate stairs and analytics/fault recovery remain acceptance
  work. Existing short fixture success does not substitute for those campaigns.

Acceptance results belong to the exact tested commit and binary. A successful
ordinary-wallet run does not qualify the funded-lane path. Incomplete evidence
keeps a stage open.
