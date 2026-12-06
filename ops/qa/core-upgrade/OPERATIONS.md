# CORE upgrade qualification and operational boundaries

This is a development/isolated qualification procedure, not a production switch
script. The December 5 implementation stage is **tests paused**. Finish the code,
cross-review overlaps, commit and non-force push the development branch, record
the independently read-back remote SHA, then authorize one consolidated batch.
The newly written checks are not an acceptance result until executed.

## 1. Preserve a reproducible candidate

- Pin the full source SHA, tree, harness SHA, all tracked harness file hashes,
  actual binary/seed SHA-256, Go build metadata, exact PG/Redis versions and
  effective feature configuration. Test executables must have clean Git source.
- An artifact built at a local commit with the same tree as a connected-GitHub
  commit is not the same source revision. Rebuild from the final remote commit.
- For an OCI release, independently record repository **digest**, architecture,
  complete `org.opencontainers.image.revision`, executable version and status
  version. The native harness cannot certify an image which it did not run.
- Keep baseline and candidate original source/events separated. Never replace a
  failed event by a later replay; count first result, retries and final result.
  Preserve all request IDs required to join client, upstream and PG ownership.
- Source ZIP, patch, harness and binary must identify their own SHA. A runtime
  overlay is a new candidate; include it in the pushed source before rerunning.

## 2. Count every pool before separating workloads

The read-only budget calculator accepts a **declaration**, not credentials or
database endpoints. It does not connect to PG, change settings, or infer the
topology. It counts primary and separately opened log/worker pools across every
simultaneously running process, including old workers, deploy surge and migrations.

```sh
python ops/qa/core-upgrade/preflight.py budget ops/qa/core-upgrade/connection-budget.example.json
```

The shipped example intentionally fails: old and new instances each permit 50
connections, but a PG cap of 100 must also reserve its protected and operational
slots. Two pools against the same database are still two pools. A declared pool
cap of zero is rejected because it may mean unlimited. Do not increase PG slots
or app pool limits merely to pass this calculator. Its passing result says
nothing about wallet-lock duration, capacity or allowed mixed-version writers.

`NODE_TYPE=slave` is **not a pure data plane**. Current code still registers the
full API/router, and some background functions are not master-gated. Do not claim
`gateway/admin/worker` isolation by renaming containers or setting NODE_TYPE alone.
Before a future role split, inventory both `service.StartRuntimeWorkers` and
model/other worker startups; assign every recovery/expiration/outbox job an owner,
retain per-node cache refresh and usage flush, and enforce route exposure at the
actual router. Losing a settlement worker is not a latency optimization.

Until role-specific implementation and regressions exist, use the existing
combined role and state the limitation. Edge routing alone cannot stop periodic
work or protect a shared SQL pool. Do not activate multiple masters to compensate.
The separately integrated `NEWAPI_PROCESS_ROLE` guard accepts unset or exact
`combined` only; it rejects `gateway`, `admin`, `worker` as unimplemented and
rejects misspellings. That guard prevents accidental false isolation; it does not
implement a separated topology or replace `NODE_TYPE`. Confirm the guard's actual
commit is in the final candidate before relying on it.

The serving Compose service explicitly passes `NEWAPI_PROCESS_ROLE` from its
launch configuration, defaulting to `combined`. Previously a role supplied only
in Compose's host environment or `.env` was not passed to the container at all:
an operator could request `gateway` and still boot a combined process. Managed
startup deliberately does not load an application-side `.env`, so it could not
repair that omission. With this binding, unsupported values reach the existing
application guard and fail before DB/Redis initialization and HTTP bind. This
requires an image containing that guard; the Compose text cannot add a guard to
an older binary. The one-shot migrator does not inherit this serving selector.

The binding preserves ordinary combined/master/slave behavior and does not
enable standalone roles, change worker placement, add a pool, grant database
rights or deploy a new process. The source-wiring regression is
`TestServingComposePassesRoleToFailFastGuard`; the existing
`TestServingProcessPolicyRejectsUnsupportedOrMistypedRole` covers the actual
guard. Neither is an executed result until the consolidated test hold is lifted.

## 3. Consolidated, isolated qualification order

1. Run deterministic unit and real-PG cases for the integrated changes: original
   wallet/Key owner, known/unknown usage, reserve and settlement, cancellation,
   stale generation, duplicate or lost acknowledgement, restart and recovery.
   Reject undispatched requests without charges; never infer safe refund from a
   lease expiry or unknown provider outcome. No real customer data or paid calls.
2. Build actual frontend/backend once from the locked candidate, verify desktop
   and 390px major flows, and embed the real frontend in both load executables.
3. Run startup/migration twice on isolated PG18.6/Redis8.8.0; preserve balances,
   existing Keys, long report fields, unresolved requests and new writes. Exercise
   the candidate's restart, not an unqualified old-version downgrade.
4. Run same-harness baseline/candidate first-attempt load with durability and pool
   budgets unchanged. Capture pool acquisition, lock/transaction time, dispatch,
   final usage, settlement and release separately. Retain raw timestamped resource
   curves; sequential cloud-host results alone do not prove a code improvement.
   The paired `compare.py --formal` gate, not a single runner exit or diagnostic
   comparison, locks CORE baseline `a20c3cddc26056d37b5430a70f44a64901cab283` and an
   explicitly supplied full candidate SHA. Use the README's exact30-minute
   3000/60RPM profile,120s assigned SSE, unchanged runtime and common harness.
   Shortened loads and different versions/topologies remain labelled diagnostics.
5. Stop arrivals, drain streams and workers, export per-ID records, reconcile all
   wallet sources and original Keys, and explain each unresolved row. HTTP 200
   with settlement-review is a failed accounting gate. Report error/rejection
   classes separately rather than assigning every 429 to one concurrency limit.
   Bind each mock-generated native attempt ID independently through client wire
   output, gateway response ID and persisted usage. Recompute reconciliation
   from raw records and validate original reservation/terminal operation IDs;
   zero net debit alone is insufficient. The two quiet pre-shutdown observations
   and post-shutdown consistent export must agree with final queue/mock counts.
   Forced shutdown, timed-out drain or partial exports cannot qualify this gate.
6. Freeze and durably archive evidence **before** starting another stage. Retain
   source/harness, original event streams, reconciliation, synthetic selected-table
   export, versions and resource curves. Do not upload `fixture.private.json`,
   runtime secrets or a production database dump. Protect the private artifact;
   a public development repository is not an evidence/credential store.

The formal stop-file path is documented in the README. A partial interrupted run
is useful diagnosis but cannot be stitched to another window for acceptance.
When storage or the cloud session fails, preserve what exists and name the gap.
Default `compare.py` output is always labelled diagnostic and never claims formal
qualification. Formal exit0 only certifies its fixed fixture/profile predicates;
the remaining runtime, fault, UI, protocol and release qualifications above still
need their own evidence. No authored test or source review counts as an executed
result, and a correct ledger does not erase failed first attempts.

## 4. Release and rollback remain separate

No test permission authorizes production traffic, real inference, payments,
schema change or deployment. Keep the experimental reservation, analytics and
lane flags disabled until their exact supported scope passes qualification.

The existing [CORE safe rollout](../../upgrade/core-im21-safe-rollout.md) remains
the release control. This upgrade does not make old and new billing writers safe
to mix. A rollback target needs an explicit compatible source/image pair and a
same-database **upgrade → new writes → rollback → upgrade** rehearsal preserving
new writes and unresolved ownership. Otherwise fail closed and use a forward fix.
Never restore an old snapshot as though it preserved post-upgrade charges.

The current `run.sh` bootstrap option exercises only baseline startup followed
by candidate startup/load. It does **not** execute the four-step rollback cycle
or kill/restart a live claimant. A formal capacity PASS cannot fill either gap.
Until an independently reviewed compatible rollback source/image is locked,
mark downgrade qualification **not run / blocked on compatible target**, never
use the production binary as an assumed safe rollback. Preserve the four long
report fields, wallet sources, original Key ownership, new charges and unresolved
request IDs across every lifecycle stage. Compare schema and raw records before
and after each stage; health/status HTTP200 alone is insufficient.

Crash/fault qualification is a separate isolated leg with its own immutable run
ID and source. Record the actual kill/cancel/connection-loss point and observed
PG blocker/transaction state; an authored fault fixture is not proof the fault
occurred. Retain first attempts, any explicit retries and their final outcomes
separately. Unknown dispatch/usage must retain ownership without automatically
refunding or replaying a billable request. Do not splice fault-run events into
the uninterrupted capacity plateau. The isolated-writer-fence fixtures have a
separate owner and acceptance; this runner does not substitute for them.

Analytics qualification is also separate: the fixed capacity profile locks
`shadow_sink=disabled`. Enabling an actual ClickHouse or PostgreSQL read-only
projection adapter creates a different recorded profile, not a silent change to
the original A/B. Use only own isolated services and synthetic IDs; qualify
server version, read-only role, TLS/pinned trust, query bounds, deduplication,
snapshot and cancellation behavior with the projection owner's tests. Compare
each exported ID/hash/amount to authoritative PG evidence, reject missing/extra
or conflicting rows, and preserve the same raw source evidence used to compute
the result. A loopback stub or injected readback fixture cannot establish actual
ClickHouse/driver/ACL readiness. No metrics report grants rollout approval.

PG19 migration/performance is a separate window and comparison; upgrading its
major version is not a fix for same-wallet row contention. Keep PG18.6 and Redis
8.8.0 in the original app qualification until the user approves an independent
database version experiment. No environment is upgraded by these scripts.
