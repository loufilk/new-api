# Sealed lane flow: integration boundary

This is a source inventory, **not a deployment guide or a passing acceptance
report**. The earlier review checkpoint was
`1f1715be10abb3ed1cdb6b07fdd0e491eec6fcc4`; the source inventory below includes
the subsequent reviewed settlement continuation and never-dispatched cancellation.
Follow-up work is confined to the same closed laboratory design. No runtime
constructor, route, flag, ordinary billing fallback, network sender or live
counter projector is authorized by this document.

## Ownership and acknowledgement contract

| Stage | Concrete source | Required meaning |
| --- | --- | --- |
| Funding | `model/billing_lane_funding_v1.go` | Transfer original paid wallet/finite-Key capacity into a bound grant, not consumption. A prepared transfer is not COMMIT or send permission. |
| Pre-hold coverage | `service/billing_lane_session_bound_v1.go` | Both sealed service reservation entries call the same admission helper before the only direct service Reserve call. It binds the original owner, frozen outbound bytes, immutable quote and independently selected provider/account/policy commitments. Missing or invalid coverage never calls Reserve. |
| Hold | `PaidLaneV1Store.Reserve` | One common request-ID owner and immutable quote. Only its own outer transaction may return `Committed`. Reserve is never a dispatch permit. |
| Readback | `PaidLaneV1Store.Lookup` | Read the original owner, without current-price replacement. A read ACK does not prove a write, a charge, or non-delivery. |
| Dispatch mark | `PaidLaneV1Store.MarkDispatch` | Delegate the original one-shot mark; fresh only on an acknowledged outer COMMIT. Replay/uncertainty/cancellation may not mint another send. |
| One-shot byte boundary | `service/billing_lane_dispatch_proof_v1.go` | Frozen outbound bytes, original contexts, shared one-shot state. Taking or claiming a ticket does not prove network delivery. |
| Native terminal proof | `service/billing_lane_terminal_proof_v1.go` | Exact same claimed attempt, original complete buffered response, matching model, bounded integer counts, no guessed fallback. |
| Observe | `PaidLaneV1Store.Observe` | Persist aggregate native evidence and original-quote result atomically. Outer COMMIT ACK plus an exact proof echo, never a caller-supplied amount. |
| Service/model connection | `service/billing_lane_session_model_v1.go` | Bind the existing sealed store's real Reserve/MarkDispatch/Observe/Settle methods, not a production factory. Source/synthetic transport only; observed remains pending until the original settlement ACK. |
| Settle primitive | `model/billing_lane_owner_settle_v1.go` | Original positive observed owner only; immutable per-request event and original grant delta. Prepared receipt alone is not a commit ACK. |
| Settle acknowledgement | `PaidLaneV1Store.Settle` | One original request per outer transaction. Recompute immutable evidence, require exact event identity, acknowledge only outer COMMIT, with no live statistics projection. |
| Service settlement continuation | `service/billing_lane_session_settle_v1.go` | Exact original owner, quote, actual amount and event must match. An uncertain ACK requires explicit original-ID readback before another settlement attempt; readback alone is not a settlement ACK and cannot authorize transport or a refund. |
| Never-dispatched cancellation | `PaidLaneV1Store.CancelBeforeDispatch` and `12-sealed-never-dispatched-cancellation.sql` | Only the original held owner with no durable dispatch or usage/settlement evidence can release to the same prefunded grant. One distinct immutable cancellation receipt, one outer COMMIT; no root wallet or Key credit. |
| Explicit cancellation recovery | `service/billing_lane_cancel_recovery_v1.go` | A separate original-owner handle verifies the exact cancellation receipt. It is never automatically called by a timeout, session, route or missing result. |
| Separate statistics projection | `model/billing_lane_projection_v1.go` and `14-sealed-projection.sql` | Separate post-commit discovery and bounded apply transactions retain one immutable applied receipt per request. They neither participate in settlement COMMIT nor change original money, grant or Key rows. No worker is registered. |
| SQL event guard | `10-sealed-settlement-event.sql` | Request ID, lane, epoch and generation stay bound. Each positive event has a unique monotone spent offset. The schema remains sealed. |
| Recovery contract | `service/billing_lane_owner_recovery_v1.go` | Recovery has no dispatch/refund operation. Only original persisted observed evidence may resume settlement. |

The new flow DTO contains aggregate counts and digests only and is excluded from
JSON payloads. Neither the DTO type nor a digest authenticates provenance. Only
the trusted original transport boundary may produce it; a client request, log,
other attempt, synthetic estimate or rewritten response cannot stand in for
upstream usage. Current source fixtures are synthetic and are not a claim of
real transport integration.

## Transaction and failure rules

- A savepoint success cannot become `Committed=true`. Store methods reject a
  caller transaction and own the outer transaction themselves.
- Errors, including unknown COMMIT results and canceled contexts, return no
  fresh permission and no acknowledged observation proof. They do not release
  the original hold or create a new request ID.
- Settlement is not a second wallet debit. Money was transferred into the
  original grant. Consumption and unused reservation release occur there.
- A settled receipt must be backed by the exact durable per-request event;
  an arbitrary event-ID string or a log record is insufficient.
- Unknown, over-cap, over-output-bound, invalid or incomplete usage stays held
  for reconciliation. Lease expiry and client cancellation are not evidence
  that a paid request was not delivered.
- Existing one-request store wrappers are not a guarantee that an arbitrary
  caller can compose multiple low-level helpers in one transaction. Preserve
  the owner-before-grant order and the settlement single-owner transaction gate.

## Explicit gaps before any enablement

1. Trusted live transport integration, frozen routing, current authorization and
   a proven input-plus-output reserve. The narrow buffered text fixture does not
   qualify SSE, Responses, Claude, tools, cache, expressions, plugins, media or
   all-site traffic.
   The reviewed service call sites now invoke `paidlanebound.CheckHold` through
   the bound admission helper before Reserve. This closes the isolated source
   wiring gap, not the live-provider proof gap: no native provider implementation
   currently supplies qualified coverage or pins an actual external account.
2. Once-only counter projection remains a separate sealed source candidate. The settlement continuation
   reads the original state after uncertainty and asks the same store to confirm
   the exact immutable event; its readback cannot claim the uncertain transaction
   committed. No existing statistics or log writer may be treated as that proof.
   The new candidate still needs scale/liveness evidence: discovery now pages
   at most 32 committed source IDs in a fixed range before receipt/queue probes,
   advances progress with enqueue in the same transaction, and wraps to catch
   late/lower IDs. This does not bound physical I/O or prove backlog drainage.
   A corrupt oldest pending event fails its batch rather than being discarded.
3. True outer-COMMIT, disconnect, crash, ambiguity, cancel, revocation, stale
   generation, original-Key and grant-drain fault regressions in isolated PG.
4. Production-aligned upgrade/rollback, request-by-request conservation and
   comparative load evidence. Source tests being present is not them passing.

### All-writer and rollback boundary

The source-only laboratory gate is not an all-writer production fence. Dispatch
currently relies on every relevant User/Key writer synchronously stopping the
same grant while holding the original identity. A revision check alone does not
establish this. Existing ordinary token updates still address root Key quota;
legacy master startup may migrate; standalone process roles are not enabled.

Before any live pilot, separately prove the effective database role memberships
and writer permissions, terminate/drain old workers and pools, and show that old
writers cannot reconnect or produce side effects. Lock the exact schema, image
and writer generations. A rollback must understand lane recovery and retain all
original owner, event and idempotency rows. Stock im.22 is **not** automatically
an eligible writer or same-database rollback target. None of these checks has
been executed by this source-only integration.

At this checkpoint only source review, formatting, Git integrity checks and
private backup are performed. No source tests, builds, database statements,
services, real inference, production migrations or production configuration
changes are part of this checkpoint.

## Source-only exit matrix (2026-12-05)

Pinning is deliberately explicit. The sealed integration inherits public archive
`8bb2dec7f8bbf60e4b4c7ef89f95aaa575d7fac0`, whose sole parent is
`29bd94b09f5a93a8dd4a37c35be0ef4ca774ea30`. The reviewed connected-source point
before this matrix is `a176420aa94cee73f0c2fc2e0e2653f6d5520f63`, tree
`49e1def62825b7a4304d825bde834f1a8f8909f8`. The later source assembly
`51c2a35` additionally includes explicit cancellation recovery, the corrected
real-COMMIT fixture and separate projection; `d8f164a` includes the independently
reviewed bounded-candidate discovery follow-up. The independently published tool
archive is `67f69ae42efe0bbc2ea2ff4ea06f9c1363cf116b`, tree
`d365eceb839f6d785fe8f370708393ad444a3baa`. At sealed commit `d0cd468` its
10 previously missing inert edge/preflight/reconciliation source files were
explicitly imported with identical modes and blob IDs. Later public changes must
likewise be pinned, not copied in as untracked runtime overlays. Equal intent,
cherry-pick equivalence or source review is not same-SHA acceptance.
The separate `ops/qa/paid-lane-sealed/reconcile.py` is a bounded synthetic
checker with a 16 MiB input cap, not a whole 90,000-request run reader. Formal
3000-RPM evidence must retain the existing per-ID load-harness raw joins. If a
compact/chunked exporter is later selected, it must preserve all request IDs and
global cross-chunk uniqueness; summing individually passing chunks is insufficient.

| Original goal | Present source and limits | Required before describing it as completed |
| --- | --- | --- |
| Input/output reservation and account exposure | Ordinary opt-in output reservation and original atomic account/Key holds; sealed scope checks run before both reserve seams. Ordinary default-off and unsupported protocols remain unchanged. | Final-body/protocol, inadequate balance, multi-Key total exposure and unknown-usage regressions on the integrated candidate. Synthetic provider coverage is not live provider qualification. |
| Single execution/financial owner and recovery | Sealed original request, funding grant, identity generation, immutable quote, dispatch mark, aggregate native evidence, settlement and explicit never-dispatched cancellation recovery are connected in independently reviewed source. | Execute real outer-COMMIT/ACK ambiguity, original-ID replay and conservation cases after the source phase. The source fixture returns a simulated lost ACK after an actual COMMIT; it does not prove a physical network/process crash. |
| Reduce hot-wallet contention | One prefunded original grant and same-grant settlement avoid a second root debit in the sealed path. | No ordinary per-user batching or measured speedup is claimed. Representative same-condition load, distribution, first-attempt failures and per-ID drain reconciliation remain required. |
| Isolate forwarding/admin/workers | Existing combined-role inventory, unsupported-role rejection, pool-budget guard and an inert edge-routing example. | Actual router and worker ownership/isolation is **not implemented**; neither a slave label nor edge routes establish it. This remains a separate implementation gap, not a passed gate. |
| Durable settlement and analytical projection | General optional PG shadow events plus separately disabled CH delivery candidate; sealed immutable settlement event and independently reviewed post-commit discovery/apply source. | No statistics delivery success follows from a financial receipt. Discovery-scale and corrupt-head recovery remain liveness gaps; PG and CH runtime/durability/duplicate/conflict verification remain unrun. |
| Configuration/authorization versions | Narrow original-Key/current-validity and lane identity checks exist. | The all-writer fence described above and complete cross-instance update/refresh coverage are absent; do not infer them from a version field or Redis notification. |
| Hot/history separation and maintenance | User log-stat display cache plus read-only PG maintenance/connection observations. | No automatic financial-history partition/archive or lifecycle deletion is implemented. Global idempotency and retained recovery evidence must be designed before changing retention. |
| Fault-safe release and compatible rollback | Fail-closed source checks, corrected actual-PGX/dedicated empty fixture guard before TestMain DDL, and written qualification/rollback constraints. | Execute final-source regressions, actual image/version validation and compatible same-database forward/reverse rehearsal. No production change is implied. |
| Selected upstream fixes and UI | Earlier general candidate contains selected timing/path/discovery/console adaptations, not wholesale upstream replacement. | Re-read the upstream adaptation list and run only affected contract/UI regressions against the final integrated source. No dependency major upgrade is implied; original app comparison remains PG18.6/Redis8.8.0. |

The cancellation recovery, post-commit projection and safely guarded real-COMMIT
fixture source are now integrated and independently reviewed. The **sealed
closed-loop source batch** may exit implementation only when its final source
map, harness and source hashes agree and any newly found blocking defects are
resolved. Preserve that exact private snapshot;
explicitly incorporate any approved public tooling changes rather than testing a
different overlay. Before executing tests, the coordinator must also reconcile the
original plan's still-unimplemented rows and the owner's source-first pause.
This narrow batch criterion is **not** completion of the whole production upgrade
or authorization to enable lanes. Do not make production/all-site claims while
any of the live-provider, all-writer, rollout or measured-capacity gates is absent.
