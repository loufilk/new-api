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

Acceptance results belong to the exact tested commit and binary. A successful
ordinary-wallet run does not qualify the funded-lane path. Incomplete evidence
keeps a stage open.
