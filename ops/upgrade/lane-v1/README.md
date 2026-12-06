# Lane v1 stage 1: sealed, not executable billing

Review-only independent branch. Do not cherry-pick or auto-migrate this batch
into the main upgrade candidate. The deliberately sealed DDL has no route,
flags, production migration runner, or executable wallet mutator. Do not
remove the seal just to exercise earlier prototypes. The API is not available.

## What this stage does

- Retains the only request owner in `public.billing_finalizations.request_id`.
  A lane reserve must attempt to create that row itself. An existing ordinary
  owner, or an existing lane owner at a different binding, always wins.
- Defines optional binding and immutable quote columns, a PostgreSQL FK
  to the exact funded epoch/generation and original user/Key identity, and a
  lock-and-verify interface required to run in the caller's existing transaction.
  No new per-request owner table exists.
- Separates `lane_paid_v1` and all lane states from ordinary wallet, task,
  refund and settlement schemas. An immutable trigger forbids converting a
  previously ordinary request into a lane request, changing amount, funding
  epoch, generation, or original quote/Key, and deleting its financial owner.
- Defines grant allocation/held/spent/returned conservation separately for
  paid balance and finite Key, with one non-drained epoch per lane; no runtime
  actor can create a grant yet. PostgreSQL has spending authority. Redis may
  notify or help admissibility but cannot allow dispatch or reclaim funds.
- Both owner and grant inserts are prohibited by schema seals. Existing normal
  rows have nullable metadata, are not rewritten, never visit the lane trigger
  function body, and remain accepted by the new constraints. This is not a
  same-DB rollout or rollback claim: no migration was run.

The version-only Go binding validation is structural (not a pricing oracle).
The final quote schema must store exact frozen price/rounding, max output and
proven input bound, request/adapter/model identity, and channel authorization
revision with no credentials or prompts. Only a validated immutable pricing
snapshot and authoritative terminal usage may compute actual quota.

## Ordinary-writer audit and required patch set

Before unsealing anything, implement explicit lane rejection/dispatch and
exercise the entire original writer matrix. At the pinned base the direct
root-finance seams are:

| File | Functions / rule |
| --- | --- |
| `model/billing_finalization.go` | `claimBillingFinalizationTx`, `sameBillingIdentity`, `validateBillingSourceWithWalletTimingTx`, `ApplyBillingTokenDeltaTx`, `settleBillingFinalization`, `ProbeBillingFinalization`: ordinary path fails for lane source before taking a root financial lock, validating root ledger shares, crediting a Key, or invoking money callbacks. Exact request collision never reaches fallback. |
| `model/billing_reservation.go` | `ReserveBillingFinalization`, `ReadBillingReservation`, `ReserveBillingTokenTx`, `MarkBillingDeliveryUnknown`, `RecordInitialReservationRefundFailure`: after the original unique owner is locked, reject cross-source replay before reads/writes that assume ordinary holds. Keep pre-dispatch Key authorization checks added by the wallet branch. |
| `model/billing_refund.go`, `model/billing_settlement_review.go`, `model/billing_settlement_recovery.go`, `model/billing_settlement_log.go` | Ordinary queue filters, direct request-ID lookups and compare-and-swap writes must all reject lane ownership. Source+lane state disjointness is defense in depth, not permission to skip review. |
| `model/task_billing_commit.go`, `model/midjourney_billing_*.go`, `model/task_submission_reconciliation.go`, `model/subscription_supplement.go` | Confirm task/subscribe/replay cannot transition or reconstruct a lane owner, even on original request ID. |
| `service/billing_reservation.go`, `service/billing_session.go`, `service/billing_settlement_recovery.go` | Select billing path once under the common owner. No lane-to-wallet fallback, re-pricing, wider Key scope, ordinary refund, retry with a changed amount, or automatic replay after possibly dispatched send. |
| `model/billing_projection.go` and financial reports | Use stable unique projection IDs and distinct lane source without applying a second debit. Reporting/totals must not expose quote or Key digest or equate allocated/held to final consumption. |

Do not mount code above wallet edits until agreed. Audit raw SQL/bulk scripts
and administrative top-up, Key quota edits, revocation, rotation and deletion.
A migration-aware gateway is necessary but not sufficient: earlier workers and
old approvals that could write with the same DB role must not remain connected.

## Required stage 2 handoff

Start with a single explicit finite-Key paid-wallet account, protocol
OpenAI Chat → native OpenAI, complete plain-text-only known usage, fixed trusted
provider and bounded verified end-to-end prices. Keep subscription, reward,
bonus, tools, multimodal, conversion, provider replay, and unsupported grouped
pricing out. No plan flag may accept a request that cannot prove all boundaries.

1. Funding locks user then original Key then current lane/control; transaction
   establishes exact paid/finite quota transfer plus unique immutable receipt
   and grant. Keep exact replay, ambiguous COMMIT lookup, quota/counter bounds,
   wallet and Key cache invalidation/fencing, and stopped old writer controls.
2. Per-request reserve locks unique owner first and then grant; use already
   prefunded bounded allocation, no root-user lock as a round-trip per request.
   Direct write is legal only after definitive eligibility, fixed quote, and
   original Key status/generation check. The cap is immutable; unsupported
   behavior must fail before a lane owner or upstream attempt is created.
3. Dispatch gets a one-way durable transition `lane_held_v1 → lane_dispatched_v1`
   against the same live holder generation and strictly valid original Key as
   part of its transaction. Invalidate dispatch when revocation wins that order;
   already committed dispatch precedes revocation and is in-flight, not
   refundable. Stop wins against a not-yet-committed dispatch. Lost ACK never
   grants a second send. Lease expiry is loss of dispatch authority only.
4. Definitive never-dispatched refund or authoritative observed settlement
   updates existing owner and grant together. Amount over cap becomes review,
   possible delivery without proof stays unknown, never re-sent/refunded based
   on expiry, no balancing difference taken from normal wallet. Duplicate
   operations only acknowledge the same previously committed result.
5. Drain locks financial user, Key and grant, after stop and complete resolution.
   Reconcile all original owner receipts without taking a request-owner lock
   while holding the grant lock. Atomic return proves accounting and returns
   unused paid + Key under original identifiers; no new Key or automatic credit
   for an uncertain request. Do not reassign generation while live exposure
   remains. Use immutable transfer/refund records with proof of replay.

After code completion and a saved checkpoint, rehearse schema timing on an
isolated copy; this script deliberately excludes index creation/scans on the
main owner table from stage 1. Before a pilot, use a separately reviewed
concurrent partial drain index on owner binding and validate constraints under
measured conditions. Lock cap must fail rather than waiting through serving.

No original code writer may coexist after lane activation. Enable only after
reader/refund/task/admin/recovery paths are complete, old app and worker access
is fenced, intentional human funding is separately authorized, and switch/drain
and wrong-version behavior have been verified. On rollback retain historical
ownership rows and use a compatible recovery binary; never drop ownership
or return funds merely to satisfy a downgrade. A fresh test from PG18.6
must prove an existing ordinary row remains unmodified and both sealed writes
are rejected before funding prototypes can be exercised.

## Stage 2a: pure transition plans (still sealed)

`model/billing_lane_plan_v1.go` is a private deterministic state/counter model.
It never connects to a database, reserves money, changes a Key, activates a
worker, or sends an upstream request. It cannot supply missing final usage or
a pricing proof. Its event amount is explicitly not authority. Test sources
cover stop/expiry/generation isolation, unknown holding, same-amount observation
replay, over-cap review, one-way dispatch, settlement/refund conservation and
empty drain. No tests or compilation were run under the current owner's hold.

Neither `DispatchRecorded` nor a previously persisted dispatched row permits a
fresh send. A future SQL adapter must return a one-use dispatch decision only on
a fresh acknowledged transaction; commit ambiguity stops sends. `reserve` is
only for a caller-proven fresh common owner, never replayed. `drain` additionally
needs an independent same-epoch receipt reconciliation, not counters alone.
These missing adapters are intentional: applying the plans piecemeal would
expose a money-mutating half implementation. The schema remains sealed and no
service references these functions. This is NOT completed funding, a rollout
candidate, or evidence of performance gains.

## Stage 2b: durable lease and frozen authorization (UNRUN)

The independent source now persists grant lease expiry in database epoch seconds,
plus frozen `Token.CacheRevision`, `User.AuthVersion` and `User.CacheRevision`
on both grant and request owner. These are identity snapshots, not usable keys.
The existing composite FK and immutable-owner trigger bind all three revisions.
`01-sealed-schema.sql` is still a fresh isolated review schema, not a migration
for an existing deployed lane table; no existing lane deployment is assumed.
`02-sealed-lifecycle.sql` forbids grant rebinding, allocation changes, deletion,
stopped-to-open resurrection, expired renewal and stop-with-refund. It requires
an already-stopped, empty old state before drain. Owner-aggregate reconciliation
and an exact return receipt remain required beyond those local checks.

Private transaction-scoped stop/renew primitives now exist. They operate ONLY
on a previously funded exact grant, never insert, debit, dispatch, settle or
return funds. Renewal reads wall time after the grant lock, with another clock
check in UPDATE/trigger. It uses previous expiry as a compare-and-swap token;
acknowledging a same-deadline replay never grants permission to send. Caller
transaction COMMIT is still not handled here. Both schema seals remain intact.

Required administrative contract before activation:

| Change | Required atomic ordering | Pending integration |
| --- | --- | --- |
| Key or user revoke/disable/expiry | stop every original grant while serializing against dispatch; retain unresolved money | no normal user/Key writer has been modified |
| Key rotation, quota override, user balance override, group/model/IP/scope change | stop, reconcile and drain all affected original grants before applying mutation; new epoch/holder only after resolved return | no authenticated UI/API path currently enforces this protocol |
| In-flight known usage after revocation | settle against original Key/revisions and original frozen price | no receipt/grant SQL settlement adapter exists |
| Unknown send/commit or lost holder | stop dispatch, retain owner/hold; never refund by lease expiry or auto-send again | no durable recovery adapter exists |

A snapshot mismatch is a stop/review condition, not permission to update the
original binding. A cache revision check without writer serialization is not
revocation safety. Existing normal Key auth still reads root remain_quota,
so preallocation cannot be enabled yet. The ordinary quota/auth writers and
counter aggregation still need the full coordinated design described above.

Source specifications include pure renewal/revocation cases and a PostgreSQL
fixture `03-isolated-lifecycle-fixture.sql` that exercises the trigger on a
transaction-local temporary table only; it proves the actual grant seal still
rejects INSERT. The temporary copy alone omits its seal. Run only after the
owner releases the test hold, with an isolated empty PG18.6 database. No tests,
builds, database statements or services were executed for this increment.
This is implemented source groundwork, NOT production sharding or acceptance.

### Independent static review corrections

The sealed grant cap is now the same `common.MaxQuota` (2147483647) in SQL and
Go. This is a conservative **per-grant**, not per-user lifetime, limit; widening
it requires a separately reviewed aggregate-width change. Both lock primitives
use explicit FOR UPDATE only after validating the actual transaction is PG,
not the generic helper whose behavior depends on global main-database type.
The owner transition trigger rejects backward state changes, unknown refunds,
and changed observed amounts. It does not authorize any writer or settle money.

Important limitation: the grant trigger does not and cannot prove that a direct
counter UPDATE matches request receipts. A writer that independently rewrites
held/open/available could still manufacture an empty state across two statements.
Therefore no activation or direct runtime table privilege is justified by these
triggers. The required owner+grant atomic adapter, independent aggregate
reconciliation, immutable transfer receipts and original-writer fencing are
still missing. The fixture demonstrates local lifecycle constraints only.
