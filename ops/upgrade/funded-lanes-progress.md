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


- Core runtime and native serving checkpoint was pushed as `c78677ed`. The real
  gateway diagnostic then completed all six requests (buffered, SSE and ordinary)
  with exact owner/ledger/usage/return reconciliation and zero lane root locks.
- A fixed 3000 RPM, six-second diagnostic with a real two-second upstream header
  delay reproduced connection-pool exhaustion despite zero root financial locks.
  Buffered hot-request first-content p95 was 33.994 seconds (31.973 seconds of
  gateway overhead); the funded pool reached 16/16 and accumulated 5667 seconds
  of connection wait. Ordinary/control pools had no wait. All 306 HTTP responses
  succeeded, but 94 lane owners still retained their holds after the full
  180-second financial drain, so the diagnostic correctly failed accounting.
- Serving now releases the SQL dispatch fence after a verified complete socket
  write and acknowledged COMMIT, before waiting for response headers. The owned
  HTTP/1 transport verifies actual Content-Length/body digest, retains connection
  reuse and normal TLS verification, and joins active writes before failed ACKs.
  A real Go 1.27.4 experiment proved WroteRequest fires before the final buffered
  socket flush; that callback is not used as write evidence.
- Model PostgreSQL concurrency/commit tests passed in 5.897 seconds. Service
  integration passed 16 scenarios in 8.432 seconds, including six concurrent
  delayed-header requests with only two SQL connections, both available while
  all six providers withheld headers. Transport tests also cover old receipt
  cancellation racing a new writer on a reused connection.
- Ordinary PostgreSQL regression tests passed: model 4.668 seconds and service
  21.626 seconds, covering original-owner refund, rollback/unknown-COMMIT,
  Key identity/deletion, policy-preserving settlement and durable recovery.
- The saved clean `40a66308` candidate completed the identical delayed-header
  diagnostic: all 306 first attempts succeeded; all 300 lane and six ordinary
  owners settled exactly; all eight grants closed; held quota and statistics/log
  queues reached zero. Hot buffered first-content p95 fell from 33,993.71 ms to
  2,075.13 ms, with per-ID gateway overhead p95 falling from 31,972.61 ms to
  53.92 ms. The request pool peaked at 2/16 with zero connection waits.
- Actual socket-write fence p95 was 17.961 ms, separately from the 2,022.185 ms
  upstream headers wait. Final owned transport race tests passed in 1.118 seconds.
  Full before/after metrics and exact binary identities are saved under
  `ops/qa/funded-lanes/results/headers-*-20261207.*`.
- Final acceptance preparation adds native received-body digest verification,
  a valid isolated analytics namespace, a cancellation inventory index, and
  source-specific financial-state checks in the operations reconciliation SQL.
  Full PG-to-ClickHouse integration, graceful 120-second SSE drain, sustained
  load, rate stairs and actual process-fault recovery remain the next gates.
- Final harness validation completed 66 checks: 65 passed in the unified run;
  the environment-dependent PostgreSQL check passed separately against a real
  PostgreSQL 18.6 fixture. The saved limits now bind two-second headers, 64 real
  grants, exact native request-body identity and one financial owner per actual
  attempt. Five-second observations cover all four background queues, including
  events never claimed by the exporter, with fixed depth/age/growth gates.
- The formal sequence is fixed before execution: 306-request graceful/analytics
  integration; 3,000 RPM for 1,800 seconds with a ClickHouse/exporter fault at
  second 600; 5,000 RPM for 300 seconds; 10,000 RPM for 300 seconds with a worker
  restart at second 30; then a separate unknown-hold gateway-crash diagnostic.
  Real process death, unchanged original claim evidence and natural lease expiry
  are required. HTTP arrival denominators include the full fault periods.
- Clean candidate `4ebe2430` completed the real 306-request integration: all
  first attempts succeeded, all 300 lane and six ordinary owners reconciled,
  all 64 grants closed, and all 306 original events matched PostgreSQL and
  ClickHouse. With 25 content-producing streams in flight at SIGTERM, the
  gateway completed the actual 120-second streams and exited naturally in
  121.008 seconds. This remains a short integration result, not a sustained pass.
- Its first sustained campaign exposed a generator defect during the planned
  ClickHouse restart: synchronous SHA-256 of the 731,177,800-byte executable
  blocked the shared arrival event loop for about 618 ms, leaving six original
  arrivals unsent against the predeclared 500 ms limit. The original failure
  rows were retained; the campaign stopped future arrivals safely and drained
  all in-flight requests. It is explicitly not a formal acceptance pass.
- That interrupted diagnostic still completed exact financial and analytics
  reconciliation for all 42,106 actually sent requests (41,280 lane and 826
  ordinary, 589,484 quota), closing all 64 grants. All 56 original failed export
  claims (55 lane and one ordinary) recovered after their original lease/retry
  deadline with a higher claim generation and identical payload. The full
  planned denominator and the 49,688 arrivals unissued after the safe stop are
  retained in `results/interrupted-steady-20261207.json`.
- The harness repair moves executable hashing and process identity checks out
  of the arrival event loop while retaining owned-child cleanup and identity
  verification. Both real-child scheduling/cancellation checks passed; the
  unified harness completed 68 checks, with 67 passing and the separately
  proven PostgreSQL environment check skipped in that invocation. A fresh clean
  candidate will rerun the unchanged sustained and
  rate-step limits. The focused PostgreSQL 18.6 history-upgrade test passed
  (1.82-second case, 2.792-second package): original ordinary epoch/policy,
  wallets, Keys, terminal and unfinished owners, ledger and outbox survive
  installation and rejected reinstallation unchanged; original recovery and
  replay coexist with a new funded settlement and return. Production billing
  code remains unchanged.

Acceptance results belong to the exact tested commit and binary. A successful
ordinary-wallet run does not qualify the funded-lane path. Incomplete evidence
keeps a stage open.
