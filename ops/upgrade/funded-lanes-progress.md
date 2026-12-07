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

Acceptance results belong to the exact tested commit and binary. A successful
ordinary-wallet run does not qualify the funded-lane path. Incomplete evidence
keeps a stage open.
