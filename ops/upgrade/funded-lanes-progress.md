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

## Current code checkpoint

- The runtime request path is now measured at 40 client SQL statements plus
  five separate BEGIN/COMMIT pairs. Four one-owner Store operations retain
  complete authority and use their own outer transaction without redundant
  savepoints; three live User/Token/clock reads use one narrow query each.
  Dependent same-owner writes reduce Observe from seven to six statements and
  Settle from thirteen to ten. A fully qualified preflight then removes one
  authority round trip per transaction, keeping all five transaction boundaries.
- All fourteen new transaction/rollback/real lost-COMMIT-ACK cases passed,
  together with the original authority, runtime/wire, 26 usage-log and sealed
  savepoint regressions. Narrow snapshots passed real nullable/soft-delete,
  live-identity, wrong-pool, no-root-row-lock and revocation tests.
- Read-only rate-limit and price consumers keep a final primary group-version
  fence. Five new model cases, five original read-fence regressions, actual
  cross-process commits and four middleware/price consumer cases passed.
  The inspected fixed fixture path reduces group reads from 15 to 12; the
  three actual consumers separately measured three primary reads instead of six.
- The QA request-pool flag retains default 16 and validates 2..64 before setup.
  Four parser/manifest/env/receipt tests passed. Original test-fixture failures
  remain in their logs; only fixture setup was corrected, with no production
  guard relaxation. Full source and evidence hashes are recorded in
  `../qa/funded-lanes/results/sql-roundtrip-regressions-20261207.json`.
- Clean candidate `880e8263` was built with all four binaries pinned and ran
  the first fixed 16/4/16, GOMAXPROCS=2 diagnosis. It failed as detailed below.
  Its successor 300-second 5k and 10k steps, 1,800-second sustained run and
  original 90-second-lease gateway crash remain unstarted. Both bf capacity
  failures also remain failed. Performance qualification is pending.

## Fully qualified authority preflight checkpoint

- Each funded transaction now sends one pure query returning three independent
  booleans: the original session predicate and both complete guard catalogs.
  Every resolvable catalog operator, type, cast and function is explicitly
  pg_catalog-bound. IN/NOT IN uses explicit built-in ANY/ALL comparisons.
  Session/epoch/runtime must each be acknowledged true before the original
  separate definer query is even planned. Missing/NULL/scalar-multiple/error,
  cancellation or a changed runtime handle rejects authority.
- The session predicate, writer/runtime guard bodies, following guard query,
  exact source qualification and all privilege masks remain byte-identical.
  Both original SHARE locks and all five native transaction boundaries remain.
  The pure preflight uses one READ COMMITTED snapshot; the next original
  guard still obtains its current state and locks. Ordinary admission retains
  its original call ordering and uses the fully qualified shared catalog.
- All 65 real PostgreSQL leaf cases passed on their first run: 22 new preflight
  cases, ten original authority cases, eleven owner/unknown-commit cases, six
  actual-write fence cases and sixteen ordinary HTTP cases. Model completed
  in 9.908 seconds and ordinary HTTP in 7.956 seconds. Source and tests were
  unchanged throughout, with no corrected or repeated run.
- In both generic and custom prepared modes the hostile search-path test
  returned false/true/true, independently evaluating the complete catalogs
  without touching the malicious native-type operators, array equality or
  same-name domain probes. Separate positive controls demonstrated those
  probes execute when the unsafe unqualified forms are actually called.
  Session, catalog and scalar identity negatives still prevent definer calls.
- Native driver counters measured Reserve/Prepare/Send/Observe/Settle at
  9/8/9/5/9 = 40 SQL, with five additional BEGIN and five COMMIT calls. Real
  deferred failures, cancellation and post-COMMIT lost ACK retained original
  identities and holds. The PG18.6 fixture shut down normally, with its
  control state and stop logs retained before disposable test data removal.
- The six exact source/test/doc hashes, original logs and command bindings are
  recorded in `../qa/funded-lanes/results/authority-preflight-regressions-20261207.json`.
  No schema change, permission expansion, cache, pool or timeout change was
  introduced. Four clean binaries will run the unchanged capacity sequence.

## 10c18326 original 10k diagnosis and qualified-preflight candidate

- All four clean 10c binaries were bound before the original five-stage plan.
  The 30-second diagnosis retained all 5,030 planned requests. STOP was written
  at t26.3505 after observed saturation; 4,419 requests were issued, with
  4,415 successes, four ClientOSError outcomes and 611 unissued after STOP.
  There were no HTTP retries. All 440 issued long SSE completed 120 seconds.
- First-response P95 was 13,707.700 ms (13.708 seconds), P99 16.658 seconds;
  short/SSE/control P95 was 13.735/13.432/7.248 seconds. The 45-SQL change
  did not meet the fixed capacity limits. At scheduled SIGTERM 348 content
  streams were in flight; exit completed in 125.041 seconds within 180 seconds.
- The original full 300-second financial observation failed. Final original
  inventory has 4,310 settled lane owners, 27 ordinary settled owners and
  78 dispatched lane owners. All 4,337 settled original IDs match every PG/CH
  event tuple, payload hash and ACK; CH raw rows are 4,337, identical replays 0.
  All original attempts, body identities and both financial equations pass:
  64,000,000 = 63,938,490 available + 1,170 held + 60,340 spent.
  The hot root wallet and finite Key each retain 936,000,000; ordinary spent
  is 378. All 64 grants remain open with no return or used-return.
- Every unresolved owner has a single complete non-stream Chat HTTP 200,
  original attempt and matching frozen quote/body hash. Native proof passed,
  but Observe returned through the unavailable/unconfirmed branch after
  5,000.011–5,044.820 ms; P95 was 5,005.130 ms. Settle was not called.
  No usage-evidence or settlement event exists in the final original snapshot.
  Trace review is not database review: all 78 remain lane_dispatched_v1, and
  their last_error_code is empty. Inner SQL/pool/COMMIT cause was not recorded.
- Original and same-identity read-only reopened processes all stopped normally,
  and before/after inventories were identical. Original acceptance stays false
  for financial/performance, short-run steady-window and missing original
  completion-receipt gates. Source/config hashes stayed unchanged. Binary
  startup hashes/build settings/service identities and final file lengths
  matched; no final binary-payload rehash was run during the new PG regression.
  The post-cleanup receipt records this method. Original failure gates remain.
- The 10c-based qualified-preflight successor passed the 65-case checkpoint
  above and measured 40 client SQL statements. Its capacity campaign is still
  pending; the original 10c result remains failed.
- All four successor stages of the 10c plan remain unstarted. The following
  candidate retains the original rates, denominators, resource settings,
  fault points, shutdown/financial budgets and acceptance limits.

## Dependent same-owner writes checkpoint

- Live Observe now inserts immutable evidence and updates its original owner
  in one dependent SQL statement. Fresh Settle keeps its event INSERT and
  grant CAS as the original two separate statements, then executes owner CAS,
  generic outbox, statistics queue and display queue through a RETURNING chain.
  Every write has an independent count that must equal one. No CTE rereads a
  sibling write's base table, and no failed or unknown response falls back to
  the old write chain.
- Original hashes, identities, row predicates, event fields, two-second log
  retry delay and financial triggers remain. A failure aborts the original
  outer transaction. Settled replay only verifies its stored outbox and never
  recreates already-consumed statistics/display jobs. The sealed fixture keeps
  its prior SQL and savepoint behavior; no schema or runtime permission changes
  are needed.
- All 76 focused cases passed on the first run: 73 real PostgreSQL leaf cases
  and three Store boundary unit cases, including 21 new CTE cases. The main
  model group completed in 18.577 seconds; sealed settlement/Store cases in
  1.266 seconds. Real driver observation measured Reserve/Prepare/Send/Observe/
  Settle at 10/9/10/6/10 SQL and exactly five BEGIN plus five COMMIT calls.
- Coverage includes grant/owner/evidence/outbox/statistics/log zero-row writes,
  original outbox/log conflicts, statistics uniqueness failure, a failure
  after the final row write, cancellation blocked after evidence insertion,
  later callback rollback, actual deferred-COMMIT rejection, successful COMMIT
  followed by a lost application acknowledgement, original proof replay and
  conflicting proof, review outcomes, and replay after queue consumption.
  Snapshots also verify root wallet, finite Key and root ledger consistency.
- All six source/test/doc files stayed byte-identical during validation. The
  owned PostgreSQL fixture shut down normally and its disposable data directory
  was removed after stop evidence was saved. Production/base schema, pools,
  five authority stages, timeouts and all capacity limits remain unchanged.
  The exact evidence is in `../qa/funded-lanes/results/write-cte-regressions-20261207.json`.
  This verifies the changed accounting contract; the original capacity plan
  must still be run against all four clean candidate binaries.

## 1ee3ace0 original 10k diagnosis and next write candidate

- The original 30-second 10k plus 60-control plan issued all 5,030 requests:
  4,845 succeeded and 185 ended with ClientOSError; zero unissued and zero
  retries. Complete 120-second SSE count was 483/500. First-response P95 was
  11,105.866 ms, P99 13,681.366 ms; short/SSE/control P95 was
  11.134/11.100/3.618 seconds. The fixed performance limits did not pass.
- The scheduled SIGTERM observed 378 content-producing streams; the gateway
  exited successfully 126.216 seconds later within its original 180-second
  budget. All HTTP and owned fixture processes were drained and stopped.
- The full original 300-second financial observation failed. Exact original
  reconciliation found 4,785 settled lane owners and 28 settled ordinary
  owners: all 4,813 original event tuples, payload hashes and PG/CH ACKs agree,
  with no identical replays. Thirty-two original owners remain dispatched,
  holding 480 quota. All 64 grants remain open, with no return:
  64,000,000 = 63,932,530 available + 480 held + 66,990 spent.
  Root wallet and finite Key each retain 936,000,000; ordinary spent is 392.
- Each unresolved owner has one complete non-stream Chat HTTP 200, one
  original upstream attempt and matching frozen quote/wire body SHA.
  Observe lasted 5,000.011–5,003.734 ms, Settle was not called, and no durable
  usage evidence or settlement event exists. The recorded uniform unavailable
  error does not distinguish pool wait, an inner SQL step or a missing ACK.
  The complete 32-owner index retains source hashes and exact row locations.
- Same-identity read-only PG/CH export left before/after inventories identical
  and stopped all reopened processes. Original financial/performance failures
  remain false. This 30-second diagnostic also lacks formal steady windows;
  the failed drain prevented the original campaign completion receipt, so the
  original provenance/profile gate remains false rather than being repaired
  into a pass. Independent source/binary/config bindings remain unchanged.
- The dependent-write successor was developed in a separate 1ee-based
  worktree and passed the regression checkpoint above. It has not yet run a
  capacity campaign; 1ee's original failure remains unchanged.
- The next five-stage template keeps the original 16/4/16 pools, GOMAXPROCS=2,
  two-second headers, 120-second SSE, shutdown/financial deadlines and limits.
  No successor is started before a clean source and all four binary manifests
  are bound and the preceding required gates pass.

## Complete-scope CASE guard checkpoint

- The writer guard now keeps the complete namespace equality, public namespace
  and original five relation kinds inside CASE around the unchanged native
  owner/table/column predicates. Its original JOIN/WHERE, complete live role
  checks, two authority locks, 49 client SQL statements and five financial
  transaction boundaries remain. Both installers and the verifier match body
  SHA256 `8d196a19630c048a1b0c8dbf5bc46d89a2906e9ce2110d2f5f25b9427ed03e2f`.
- Independent complete-schema read-only ABBA measurements compare the prior
  materialized predicate with the complete CASE: generic 0.535961/0.501844 ms
  and custom 0.612153/0.547702 ms. Each variant had 1,000 measured executions
  per mode after equal warmup. This measures the isolated predicate, not HTTP
  capacity. The first instrument setup error and the earlier incomplete CASE
  variant without a demonstrated improvement remain in the original evidence.
- Real PostgreSQL 18.6 coverage passed 77 distinct leaf cases: 59 original
  model/authority/transaction/wire cases, two new plan/live-guard cases and
  16 ordinary HTTP cases. The first model package preserved two failed new
  assertions: a bare prepared predicate in a long READ ONLY transaction showed
  preceding ACL state on its first EXECUTE after external DDL. Six independent
  backend comparisons and 24 flips reproduced that behavior equally for the
  frozen old, materialized and CASE predicates. Production code did not change.
  The corrected tests retain the actual generic/custom plan gate and run live
  permission flips through the real complete VOLATILE old/current functions,
  each in one long transaction; SAVEPOINT precedes external DDL and the guard
  is the first subsequent command. A first ordinary HTTP invocation skipped
  for missing fixture environment; the correctly provisioned 16 cases passed.
- All five owned regression PostgreSQL fixtures stopped and their stop logs and
  control-file hashes were retained before disposable test data was removed.
  Original failed campaign data and holds remain unchanged. The frozen 880
  reference body and other 29 implementation files were unchanged.
- CDF's raw diagnostic archive is saved and verified: 15,800,013 bytes,
  SHA256 `05e2c02e25e74f2bf4f08bc11e4fb28a080d4b84d720d03219783c5514cedc1f`.
  Every one of its 577 members was read back and hash checked. The archive
  includes both failed campaigns, all original finance/PG/CH records, profiles,
  the three-owner index and ACL regression evidence. Its receipt records the
  persistent file identity. CDF's Go comparison also shows DB.conn waiters at
  t20 falling from 920 to 485, with no mutex/semacquire waits in the four sampled
  stacks; this does not establish the absence of short lock contention elsewhere.
- All four components were built from clean published revision `1ee3ace0`
  with unchanged compiler, flags, GOCACHE and runtime resources. Its first
  original 10k diagnostic completed with the failure recorded below; the
  four successor stages remain unstarted.

## cdf8128e instrumented cost checkpoint

- A separate, frozen no-fault profile reused all four clean CDF binaries and
  the original 30-second 10k/60-control arrival plan, 64 grants, 16/4/16 pools,
  GOMAXPROCS=2, two-second headers and complete 120-second streams. It has no
  SIGTERM and retains its declared 30-second financial observation and false
  formal acceptance.
- All 5,030 planned requests succeeded, including all 500 long streams, with
  zero retries, unissued requests or active work after natural HTTP drain.
  Successful-response first_ms P95 is 8,631.95 ms; short/SSE/control cohorts
  are 8,698 / 8,338 / 5,172 ms and still exceed the fixed latency limits.
  Buffered Chat first_ms measures complete-body receipt; SSE measures first
  content. It is not raw transport TTFB.
- Final original finance is 4,997 lane settled, three lane dispatched and 30
  ordinary settled. The three dispatched owners retain 45 quota; lane spent
  is 69,958, all 64 grants remain open and returns/replays are zero. All 5,027
  settled original IDs match complete PG/ClickHouse tuples, hashes and ACKs.
  Original attempts, body digests, root and per-grant paid/finite-Key budgets,
  and used statistics reconcile. The original financial observation failed.
- The three unresolved original IDs each have one complete buffered HTTP 200
  attempt and matching body digest. Observe consumed 5,000.029 to 5,033.725 ms,
  Settle was never called, and neither durable usage nor a settlement exists.
  The existing unified unavailable error cannot distinguish pool acquisition,
  a specific authority SQL, or a missing acknowledgement; the full input-hash
  and original-line evidence index preserves that diagnostic boundary.
- The matched before-http through second-35 PGSS window confirms the scoped
  permission repair reduces the nested retired predicate mean from 2.380 to
  1.496 ms while its calls rise from 27,011 to 30,689. Completed owner INSERT
  calls rise from 4,844 to 5,000 and settlement INSERT calls from 3,020 to 4,161;
  these statement counts do not replace final transaction reconciliation.
- During matched seconds 5 through 30, request-pool cumulative wait falls
  from 14,925.7 to 8,722.1 seconds; both runs still show all 26 sampled request
  pool observations at 16/16. PG commits rise from 82,210 to 89,842. Top-level
  SQL execution is 99.453 versus 95.393 seconds, with the two top-level guards
  comprising 64.94% versus 57.36%. Nested execution is recorded separately and
  never added. Stable-PID backend CPU is at least 102.32 versus 107.45 CPU
  seconds; new/disappeared PID coverage is retained, and SQL elapsed is not CPU.
- Idle-in-transaction cumulative time remains about 396.05 versus 387.40
  seconds. Writer/runtime shared-row-lock statements average about 0.041 /
  0.036 ms in CDF; the sampled waits do not establish a MultiXact bottleneck.
  This evidence supports reducing transaction service and client round-trip
  costs, rather than attributing the complete tail to the permission query.
- All 11 additional identity-fenced process observations recorded actual
  GOMAXPROCS=2 with GOGC/GOMEMLIMIT/GODEBUG unset. The namespace exposes no
  matching cgroup2 mount, so CPU-limit observations remain explicitly missing.
  Added observation cost is retained: median 11.07 ms, maximum 93.05 ms.
  This is an instrumentation difference from the 880 profile.
- All services and readers stopped. Source, four binaries, configuration and
  external diagnostic scripts match their original hashes after cleanup.
  Successor formal stages remain unstarted. A separate read-only complete-schema
  experiment is evaluating a CASE-gated query plan before any further source
  change; every live authority predicate and all five financial stages remain.

## cdf8128e end-to-end diagnostic checkpoint

- Clean candidate `cdf8128e4d4171d44545f9932d59455fcc7d176f` includes the
  permission-scan repair and all four matching binaries. Its original graceful
  10k diagnosis failed. The original denominator stays 5,030: 4,959 were sent,
  4,661 succeeded, 107 received admission 503, 191 had ClientOSError, and 71
  were unissued after STOP at second 29.577. There were no retries.
- Whole successful-response first-content P95 was 23,942.6 ms. Hot short/SSE/
  ordinary cohort P95 was approximately 23,989 / 23,798 / 11,835 ms. All in-flight
  HTTP work drained, including 459 complete long streams. The 251 streams
  already producing content at SIGTERM completed; natural shutdown took
  134.761 seconds, within the original 180-second deadline.
- The original 300-second financial drain failed. Read-only original PG/CH
  export confirmed 4,398 lane and 28 ordinary settled owners; all 4,426 settled
  original IDs match their complete projection tuples, hashes and ACKs. The
  235 dispatched owners retain 3,525 quota, lane spent is 61,572, all 64 grants
  remain open, and returns/replays are zero. Original IDs, attempts, body
  digests and root/per-grant paid/finite-Key conservation passed. Original and
  read-only-reopened services all stopped, with identical before/after state.
- The matched second-5 through second-25 window recorded gateway CPU falling
  from 26.94 to 21.32 CPU seconds (about 1.319 to 1.048 cores), while request
  pool wait grew from 6,973.95 to 12,370.24 seconds and ordinary pool wait from
  24.55 to 2,450.30 seconds. PG commits fell from 69,982 to 54,816. Logged slow
  Group SELECT rows rose from zero to 3,556; those are slow-log rows, not all
  SQL calls. Neither noninstrumented run captured actual PG backend CPU.
- The frozen configurations, explicit resource/cache/batch settings and
  relevant harness/build metadata show no behavioral drift. GOGC/GOMEMLIMIT/
  GODEBUG were inherited but not recorded in the old process receipts, so
  their effective equality remains unknown instead of being reconstructed.
- An independent read-only physical copy of the stopped 880 profile database
  preserved the original database/role identities and complete application
  schema: 214 public tables and 2,595 live columns. Generic/custom plans still
  show the old namespace-filter ordering and the new correctly bounded scope.
  Eight warmed quiet EXPLAIN observations had old/new means 0.7970/0.6385 ms
  (generic) and 0.8225/0.5925 ms (custom). Source data inventory/pg_control and
  cloned financial summaries remained unchanged, and the clone stopped.
  These small static observations do not explain the load-time regression.
- All successor formal stages remain unstarted. The next separate diagnostic
  will capture CDF's actual PG statement/backend CPU and Go costs under the
  original instrumented workload, with explicit process-environment and visible
  CPU-limit observations. Production source remains frozen pending that data.

## PostgreSQL permission-scan repair checkpoint

- PostgreSQL execution plans reproduced the retired-login hotspot: the original
  relation scan evaluated owner/table/column privileges before joining to the
  public namespace. In the isolated plan fixture it scanned 479 catalog
  relations, while only 64 public tables belonged to the intended scope.
- The writer guard now materializes exactly the original public r/p/v/m/f
  relation set before those same native privilege predicates. Retired roster,
  owner, role attributes, both membership directions, database/schema/session,
  epoch and prepared-transaction checks remain unchanged. All original shared
  locks and commit boundaries remain. Both installers and exact-body verifier
  pins match the Go body byte for byte.
- First-pass real PostgreSQL regressions passed: 24 new differential, prepared
  plan and concurrent-DDL cases; 10 existing authority, 14 outer-transaction and
  6 wire cases; 5 writer unit cases; and 16 existing ordinary HTTP cases,
  including the original 1,021-relation allow and 4,097-relation deny boundary.
  The frozen previous guard is the differential oracle. Normal owner SQL is
  still 49 client statements plus five BEGIN/COMMIT pairs.
- A separate warmed single-connection ABBA comparison used 64 synthetic public
  tables with 24 columns each, one retired role, 100 warmups per version, one
  PGSS reset and four 1,000-call blocks. Mean top-level server execution fell
  from 0.66245 to 0.41270 ms (37.70%); its nested retired predicate fell from
  0.49030 to 0.22279 ms (54.56%). These elapsed SQL costs overlap and are not
  added or substituted for HTTP capacity. Cold initial EXPLAIN timings are
  excluded from the comparison.
- Raw plan, PGSS microbenchmark and regression/source hashes are saved under
  `../qa/funded-lanes/results/writer-epoch-*-20261207.json`. Independent static
  review passed, and every owned regression database stopped before cleanup.
  A clean build must now rerun the original fixed 16/4/16, GOMAXPROCS=2 sequence;
  neither earlier 10k failure has been relabelled.

## 880e8263 SQL-roundtrip diagnostic checkpoint

- All four binaries were built from clean commit
  `880e82639d883d1755aabaff4e8cfd9c7c9030c0`. Removing fourteen measured
  request-path SQL statements did not make the 10,000 RPM profile pass.
- The original 30-second profile sent all 5,030 planned requests exactly once:
  4,861 succeeded and 169 ended with ClientOSError. Retry and unissued counts
  were zero. All 30 ordinary requests and 481 complete 120-second SSE requests
  succeeded. The successful-response first-content P95 was 10,475.189 ms;
  this metric uses the complete parsed body for buffered Chat and first parsed
  content for SSE. It is not a per-stage SQL time or a raw network TTFB.
- The gateway had 371 already-content-producing streams at the predeclared
  SIGTERM. Those streams drained and the gateway exited naturally with code
  zero after 125.737 seconds. All HTTP work completed, while the original
  300-second financial drain failed. The diagnostic remains failed under the
  original performance, completion and evidence gates.
- Read-only reopening of the same original PostgreSQL and ClickHouse state
  found 4,811 lane and 30 ordinary settled owners. Every one of the 4,841
  original settled IDs matched the exact projection tuples and acknowledged
  payload hashes. Twenty dispatched owners retain 300 quota; lane spent is
  67,354, all 64 grants remain open, and paid/Key returns are zero. Original
  IDs, received-body digests, root balances and both per-grant conservation
  equations passed. No upstream attempt was replayed.
- Original services and the read-only reopening all stopped successfully,
  with unchanged owner/grant state across the reopening. Raw failed summaries,
  hold-conservation proof and the reopening receipt are saved as
  `../qa/funded-lanes/results/sql49-graceful-10000-20261207.json`,
  `sql49-graceful-10000-held-20261207.json` and
  `sql49-graceful-10000-readonly-20261207.json`.
- The next investigation uses the same frozen binaries and request load in a
  separate owned fixture, with predeclared PG statement/wait/backend-CPU and
  Go profiles. Its instrumentation overhead and shorter diagnostic financial
  observation are recorded separately; it cannot replace formal acceptance.

## 880e8263 PostgreSQL cost investigation

- A separate predeclared instrumented profile used the same clean 880 binaries,
  30-second 10k/60 RPM arrivals, 64 grants, 16/4/16 pools, GOMAXPROCS=2,
  two-second headers and full 120-second streams, with no early SIGTERM or
  fault. PostgreSQL statement/activity/SLRU and identity-fenced backend CPU
  sampling ran every five seconds, alongside a 25-second Go CPU profile.
  All sampler overhead remains in the measured timings.
- All 5,030 original requests succeeded, including 500 complete long streams;
  first-content P95 was 14,643.8 ms. The explicitly declared 30-second financial
  observation failed: 4,882 lane plus 30 ordinary owners settled, while 118
  dispatched owners retain 1,770 quota. All 4,912 settled original IDs match
  PostgreSQL/ClickHouse tuples, payload hashes and ACKs. Root/per-grant paid
  and finite-Key conservation passed, with zero returns and no upstream replay.
  This diagnostic remains acceptance=false and cannot replace the original
  300-second financial drain or the formal performance gates.
- In the frozen before-HTTP through second-35 window, the two top-level writer
  authorization queries used 91.873 of 140.069 seconds of SQL execution elapsed
  time (65.591%). Their nested retired-login permission scan used 64.275 seconds
  across 27,011 calls. Nested and top-level execution overlap and are never
  added. The two nested FOR SHARE row-lock statements used 2.342 seconds.
- In the separately matched second-5 through second-30 window, stable-PID
  PostgreSQL backends used at least 102.32 CPU seconds over 25.033 measured
  seconds (about 4.087 cores); PID arrivals/exits leave partial intervals
  explicit. The Go profile sampled 31.30 CPU seconds over 25 seconds (about
  1.252 cores). Database connection waiters grew from 204 at second 5 to 920
  at second 20; no group RWMutex waiters appeared in those two snapshots.
- The original graceful run's twenty unresolved IDs were all complete buffered
  HTTP 200 responses. Their traces show Observe consuming 5,000.016 to
  5,004.607 ms, no Settle call, and no durable usage evidence. That is the whole
  Observe call's wall time; it does not isolate server SQL execution from pool
  acquisition or commit. The original unified error cannot distinguish these
  substeps, so no narrower cause is invented.
- The permission-scan repair above preserves every transaction's live checks,
  original locks and commit ACKs. Its plan and real PostgreSQL differential
  tests are complete; formal validation awaits a clean candidate. All profile
  services stopped and source,
  binaries, helpers and configuration remained identical through cleanup.

## bf5437fb diagnostic checkpoint

- Clean candidate `bf5437fb1f228c76bbf012b234ce6fd202dc23df` binds all
  four binaries and includes the three request-path repairs below. Its original
  16/4/16-pool, 30-second 10,000 RPM graceful diagnostic **failed**. All 5,030
  planned requests were sent once: 4,782 succeeded and 248 had ClientOSError.
  There were no retries or unissued requests. All 248 failures have no owner
  and no actual upstream attempt; the original denominator is retained.
- Hot short/SSE/control first-content P95 was 12,606.485 / 13,223.061 /
  7,155.780 ms. Request-pool saturation and seconds of Reserve/Dispatch/
  Observe/Settle delay were present before SIGTERM; native headers remained
  about 2.02 seconds. The full 16-connection diagnostic did not satisfy
  performance or financial completion. Its original 300-second financial
  deadline and every original formal threshold remain unchanged.
- The 363 streams already producing content at SIGTERM completed, and the
  gateway exited naturally with code zero after 126.392 seconds. All original
  in-flight HTTP work ended; 477 long streams succeeded and 23 failed before
  an upstream attempt. Whole-run errors must not be attributed solely to pool
  capacity because this run also contains the scheduled graceful shutdown.
- Read-only original PG/CH export confirmed 4,698 lane and 29 ordinary settled
  owners, with all 4,727 settled IDs matching every original projection tuple.
  Fifty-five dispatched owners retain 825 quota, lane spent is 65,772 quota,
  and all 64 grants remain open with zero returns. Root and per-grant paid/
  finite-Key conservation passed. Original business and reopened read-only
  services all stopped; no unresolved owner was closed or refunded.
- The independent 32/4/16 capacity diagnosis also **failed** on the same
  binaries, with no early SIGTERM. STOP at t27.8387 ended arrivals at t28.0003:
  4,668 sent (4,520 successes, 148 admission 503s), 362 unissued of the original
  5,030 planned, and zero retries. Successful-request first-content P95 was
  17.1468 seconds. All original 120-second streams drained naturally.
- Forty-eight dispatched owners retain 720 quota; 4,444 lane and 28 ordinary
  owners settled, lane spent is 62,216, and all 64 grants remain open with no
  returns. All 4,472 settled original IDs match PG/CH tuples and hashes.
  Original-ID/body checks, per-grant and root paid/Key conservation, read-only
  before/after identity and state, and every process cleanup passed. Financial
  completion and performance remain failed, including all unissued requests.
- A fixed pre-SIGTERM t5..25 comparison explains why more connections were
  insufficient: gateway CPU was approximately 1.371 versus 1.382 cores.
  Request-pool wait increments fell from 9,741.27 to 6,694.05 seconds, while
  ordinary-pool waits rose from 68.42 to 10,450.98 seconds. Group-version slow
  SELECT records rose from zero to 15,775 (their P95 was 1,005.393 ms).
  These are logged slow statements, not all SQL calls. PG commit increments
  were 75,183 versus 65,517, with no checkpoint; PG backend-child CPU remains
  unobserved. Original complete runs have different shutdown conditions and
  must not be used to claim a pure pool-size latency effect.
- The next isolated implementation removes four runtime-only SAVEPOINT/
  RELEASE pairs and combines each of three live User/Token/clock snapshots.
  Real PostgreSQL now observes 49 client SQL statements (10/9/10/7/13) plus
  five separate BEGIN/COMMIT pairs on a normal funded request. All fourteen
  new outer-transaction cases, the original authority/wire/runtime cases and
  26 usage-log cases pass; initial fixture-preparation failures were
  corrected and their focused reruns passed without changing production guards.
- Read-only rate-limit and two price calculations retain the original final
  primary version fence while omitting redundant opening reads. The current
  fixture's ordinary group-version reads fall from 15 to 12. Initial
  authentication, pre-consume, routing-affinity and sensitive-check opening
  semantics remain unchanged. Cross-process and actual consumer verification
  have passed. No throughput improvement is claimed before the new clean
  candidate repeats the unchanged 16/4/16 formal sequence.

## c3a45d1e checkpoint

- Clean candidate `c3a45d1e506417fc0686fedc4edec68b91f21d27` is saved with
  all four executable identities. Seven actual projector CLI checks passed.
  Its 306-request graceful diagnostic passed every functional gate: 4,284
  quota, eight closed grants, exact PG/ClickHouse IDs, and 25 already-producing
  streams at SIGTERM. The gateway exited naturally after 121.274 seconds.
- The complete 5,000 RPM, 300-second formal step **passed all ten gates**.
  All 25,300 requests succeeded once; all 2,500 full 120-second streams ended,
  354,200 quota reconciled, and all 64 grants closed. Hot short first-content
  P95 was 2,105.229 ms, with exact per-ID gateway-overhead P95 82.793 ms.
  Lane-log growth was -0.001541/second (peak 221), PG-projection growth
  0.014332/second (peak 11), and request-pool cumulative wait 27.227 seconds.
  The corresponding `02fc8cb6` failures remain unchanged below.
- The 10,000 RPM step **failed before its scheduled worker fault**. Both
  request and ordinary pools saturated. Safe STOP ended original arrivals at
  91.001 seconds: 15,204 sent (7,329 successful, 7,874 rejected, one stream
  timeout), 35,096 unissued of the original 50,300 planned, with no retries.
  The original in-flight requests drained naturally before financial checks.
- The original financial drain correctly rejected unresolved owners. Read-only
  reopen/export preserved PostgreSQL identity and state: 5,054 lane owners and
  91 ordinary owners settled; 2,230 original dispatched owners retain 33,450
  quota; all 64 grants remain open with no returns. Per-grant and root-wallet/
  Key escrow conservation passed, and all 5,145 settled IDs match PG/ClickHouse.
  These invariants do not turn the incomplete load/settlement run into a pass.
- Before the t30 worker SIGKILL, PG samples already showed 16-22 idle-in-
  transaction/ClientRead connections, little lock wait, no deadlocks and no
  checkpoint. Slow main-pool group-version reads were frequent. The existing
  process sampler did not measure PostgreSQL backend child CPU. A separate
  30-second diagnostic on the same clean candidate captured CPU and goroutines:
  at t20, 855 goroutines waited for the funded request pool across Reserve,
  dispatch, Observe and Settle. All 5,030 HTTP requests succeeded, but P95 was
  14.093 seconds and 121 dispatched owners retained 1,815 quota. Its 30-second
  financial drain failed. Full sampling overhead and unavailable PG child CPU
  are retained in `profile-10000-c3a45d1e-20261207.json`.
- Three repairs have now passed focused verification. Same-identity grant-hint
  refresh coalescing passed six concurrency cases. Funded authority preserves
  all original checks and five financial transactions while combining five
  round trips into three; ten real PG cases and the original runtime, wire,
  unknown-ACK and 26 usage-log cases passed. Normal request client SQL drops
  from 73 to 63 by static count, not a measured throughput claim.
- Statistics-only updates no longer keep resetting the unrelated ten-second
  token quota fence. Real PG18.6/Redis8.8 tests prove unchanged auth hashes and
  hot reads with zero PG queries, current usage from PG, and preserved Fund,
  Close and permission-mutation fences. Independent reviews passed. These
  changes do not change any original financial acknowledgement boundary.
- The resulting bf candidate's first 30-second 10,000 RPM graceful diagnostic
  failed as recorded above. Its original 5,000/10,000 RPM, 1,800-second steady
  and gateway-crash successor stages were not started. The new runtime remains
  unqualified until a newly declared, fixed-configuration sequence actually passes.

## 02fc8cb6 checkpoint

- Core funded serving, strict ordinary refund microbatching, socket-write fence
  release, recovery, independent pools and real PostgreSQL history-upgrade
  regression are implemented. Production activation remains explicit.
- Clean candidate `02fc8cb6` passed the combined real ClickHouse/exporter
  restart diagnostic and the 306-request financial/PG/ClickHouse graceful
  shutdown diagnostic. All 30 full-length SSE streams completed; SIGTERM
  drained 25 already-producing streams and exited naturally in 121.121 seconds.
- Its complete 5,000 RPM, 300-second step sent all 25,300 requests exactly once
  and all succeeded. All P95 and 20-second completion gates passed; 354,200
  quota, all 64 grant closures and every financial/PG/ClickHouse ID reconciled.
  Formal acceptance is **failed**: hot short outstanding growth was
  1.57143/minute, lane-log growth 3.48546/second and PG-projection growth
  0.256014/second. The original report and detailed diagnosis remain under
  `../qa/funded-lanes/results/*02fc8cb6*`. Later stages were not started for
  this candidate.
- Matched snapshots show actual log input/output of 83.289/78.037 jobs per
  second. The log consumer now claims and verifies at most eight original
  jobs in one qualified transaction, performs per-ID display operations, then
  ACKs or retries in a second qualified transaction. Whole original claim
  tuples protect ACKs; bad evidence and unknown display commits remain
  isolated per ID. Unknown claim COMMIT preserves the entire original lease.
  All 26 real PostgreSQL log cases passed (package 8.847 seconds), including
  batch boundaries, concurrent takeover, cancellation tails and unknown ACKs.
  Independent review and affected service compilation also passed.
- The PG reporting worker's old one-second polling caused a periodic queue:
  417 successful batches, none full, and no event delivery delay above two
  integer seconds. It now accepts a strictly positive `-poll-interval`, with
  its existing one-second default. Acceptance explicitly uses 100 ms to reduce
  the actual waiting interval. Batch size and transaction semantics are unchanged.
- The next clean candidate will rebuild all four executables from one saved
  revision, then run the 6-second/8-grant graceful diagnostic, the original
  5,000 and 10,000 RPM steps with 64 grants, the complete 1,800-second sustained
  run with 64 grants, and the 90-second-lease gateway crash. The 10,000 RPM step
  kills the recovery worker; the sustained run kills ClickHouse and its exporter.
  All formal limits, two-second upstream headers and full 120-second streams
  remain unchanged. These stages remain open until executed and reconciled.

## Previous candidate checkpoint

- Clean candidate `8e85a460` passed the 306-request financial/PG/ClickHouse and
  in-flight 120-second SSE graceful-shutdown integration.
- Its full 1,800-second run sent all 91,800 planned requests exactly once; all
  succeeded. All 64 grants closed and all original financial/PG/ClickHouse IDs
  reconciled. Formal acceptance is **failed**, retained unchanged in
  `../qa/funded-lanes/results/steady-8e85a460-20261207.json`.
- Failures in that candidate: several 20-second throughput/latency windows, two lane-log
  samples older than the 30-second limit, and incomplete initial ClickHouse
  command-line identity sampling. The last issue is an evidence-collection
  defect; it does not excuse the independent performance/queue failures.
- Candidate `02fc8cb6` added an independent one-second finish budget for an already
  acknowledged log claim, retain the original 30-second lease on unknown claim
  COMMIT, and record safe per-stage errors. All 20 real-PG log scenarios passed,
  including five new deadline/cancellation/unknown-ACK cases (4.60 seconds;
  package 5.194 seconds). The affected service compiles successfully.
- Process evidence now preserves initial, actual spawn, ready and pre-signal
  identities. Its 36 focused tests passed. The unified Python harness ran 76
  checks: 74 passed; both environment-dependent checks passed separately in the
  16-test PostgreSQL 18.6 resource/pipeline run. Gateway-crash scripts now live
  in the repository and bind the configured exact candidate to actual Git,
  Go build, component binary and harness fingerprints.
- Candidate `02fc8cb6` used a declared 1 GiB WAL budget, unchanged 128 MiB
  shared buffers, 192 database connection limit, three durability settings on,
  and additional PG/owned-process resource observations. Startup disk budget is
  at least 3 GiB. Its 5,000 RPM arrival samples recorded no WAL-triggered
  checkpoint and one timed checkpoint start. This removed the prior frequent
  WAL-checkpoint pattern; the independent growth failures above remain recorded.

## Historical checkpoints

The entries below retain the state when each checkpoint was recorded. The
current status above takes precedence over earlier descriptions of pending work.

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
