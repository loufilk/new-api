# Settlement recovery worker: isolated epoch contract (HOLD)

Source reviewed at `f2cd1a2dac529a113b3a50fac6e3dcb6d6d46f8c`.
This QA-only directory contains a proposed transaction contract and pure checks
of synthetic query-result shapes. It contains **no executable SQL or installer**,
no production predicate/caller, no connection, role, permission or schema
change, and no new worker. Real PostgreSQL enforcement, privileges, old-process
exclusion, rollback and performance have not been verified. Do not use a pure
check result as authority to start a separate worker or change money.

## Why the current master cannot be split yet

- `model/billing_settlement_recovery.go:63–84` claims an existing recovery row
  with a new `next_retry_at`. Its ten-second interval is a scheduling lease,
  with no worker-login binding or durable claim epoch; it is not exclusion.
- `model/billing_finalization.go:289–365` shares the terminal transaction between
  the synchronous ordinary request and background recovery. Both first call the
  ordinary intent writer, then do original wallet/Key/usage/terminal writes on
  the same unique owner. Without pending log repair, their terminal update can
  be the same. The old master's scheduler and request handlers also use the
  same general database identity. Statement shape, request IDs or the lease
  cannot selectively fence old recovery while old ordinary traffic keeps that
  identity. `RecordBillingSettlementFailure` also serves both callers.
- `service/billing_settlement_recovery.go:56–172` uses the existing ordinary
  funding transaction, then a bounded cache invalidation and failure-metadata
  tail. The same periodic pass also repairs reporting logs through `LOG_DB`.
  Despite the service's “SQL-only” comment, a nonzero Key delta with Redis
  enabled can call `invalidateTokenCacheForMutationContext` inside the current
  transaction (`model/token.go:820–843`), separately from the post-transaction
  user-cache invalidation. These operations do not prove financial custody.
  A dedicated SQL worker must not silently inherit broad Redis/log permissions
  or drop pre-commit Key cache fencing without an equivalent tested contract.
- The local runner's real join is useful for quiescing the application. It is
  not proof that another process, an old DB connection, or a supervisor cannot
  execute. The existing two-table `isolated-writer-fence` fixture is a useful
  synthetic reference, not coverage or least-privilege proof for these tables
  and operations. No new process-role option can bridge these gaps.

## Existing Key-cache failure semantics, not worker authority

For a nonzero quota delta, after locking and checking the original Key, the
current transaction calls the Redis invalidator with the same context. With
Redis enabled, it first sets a **ten-second quota-cache marker** and then deletes
the cached Key hash (`model/token_cache.go:47–70`). If SET errors, DEL is not
attempted; if DEL errors, a marker may remain while the cached hash was not
confirmed deleted. When Redis errors but the work budget remains live, the
current mutation logs a bounded category and continues its SQL update. When
that context is cancelled, expired, or its deadline is already elapsed before
the timer fires, it aborts before updating the counter (`model/token.go:830–844`).
Neither a partial Redis operation nor an uncertain DB COMMIT certifies rollback.
A successful marker is not removed just because the financial SQL rolled back.

The cache reloader checks a different permission-revision/pending fence and
avoids re-publishing while the quota marker exists (`model/token_cache.go:122–135`).
The known-permission reload may take the ordinary SQL path and still return its
snapshot even if the cache publication is refused (`model/token.go:375–387`).
Single reload/coalescing or an authoritative permission check does not prove
financial freshness, does not make the pre-commit quota marker redundant, and
does not grant a worker a Redis namespace or secret. Separately validate a
same-or-stronger invalidation/republication contract before any real split:
original-Key-only access, SET/DEL partial failure, ready and expired contexts,
rollback, unknown commit, concurrent readers from other processes and marker
expiry across a delayed writer. The synthetic PG protocol below has no Redis
access and claims none of those behaviours passed. After-commit user-cache
refresh and separate log repair cannot replace this Key-specific boundary.

## One narrowly typed synthetic protocol for a future isolated rehearsal

Use new fixed-purpose tables under a non-login owner in an empty **disposable**
PG 18.6 cluster. Before DDL independently pin the cluster, role, actual loopback
backend, empty database and lifecycle. Reuse the existing writer-fence harness's
pinned-session checks, password-authenticated non-owner fixture identities,
prepared-transaction prohibition and no logging of credentials. Do **not** use
an application database, shared DSN or normal test target. This directory adds
no adapter or operational bootstrap.

| Contract object | Content and intended authority |
| --- | --- |
| Principal binding | An immutable, distinct authenticated `session_user` role OID for each `settlement_recovery` epoch. Never reuse the old LOGIN for a later epoch. `current_user`, `SET ROLE`, `application_name`, client GUCs and Redis do not identify it. Fail if the pool maps different clients to the same original login. |
| Purpose gate | Exactly one private `settlement_recovery` row: positive epoch and the current approved principal. Ordinary work and unrelated recovery tasks cannot opt in under a different purpose. Absence/mismatch denies rather than falling back. |
| Claim evidence | One original synthetic owner ID and existing measured v1 wallet intent, frozen actual and ledger-policy evidence, original wallet/Key or explicit no-Key, positive per-owner claim generation, worker principal+epoch and bounded retry time. No missing owner insertion or eligibility of pre-send, unknown usage, subscriptions, tasks or lane owners. |
| Handoff receipt | Immutable transition ID, previous and next purpose/epoch/principal pair; a unique, exactly increasing epoch. Advance and receipt are one transaction. Application readers and workers have no writes to the gate or receipt. |

Worker LOGINs get **only** EXECUTE on fixed claim, complete and bounded metadata
operations appropriate to their purpose, plus minimal necessary connection/schema
access. No direct wallet, Key, usage, log, gate, grant, DDL or generic query/write
privilege. Routines must be fixed statements, fully qualified, with fixed
`pg_catalog` search path, an audited NOLOGIN owner, and no default/PUBLIC
execute. Treat the arguments as identifiers of already committed evidence, not
user input to construct a charge. The fixture's ordinary path uses a separately
authorized fixed ordinary operation on the same synthetic owner, never the
worker's claim functions. The administrative handoff capability is separate
from either worker or ordinary authority. Preserve ACL denial on unrelated
relations and scope any operation by the single checked original owner.

1. **Claim.** On the transaction that writes the claim, acquire a current
   `FOR SHARE` on the fixed purpose row **before** any owner lock. Match the
   independently bound `session_user` OID and expected approved epoch. Lock the
   existing due owner `FOR UPDATE`, verify original v1 measured intent and state,
   then lock/compare the private claim generation. Allocate a new monotonically
   increasing claim generation and persist exact evidence and a short database-
   timed due window. A stale claimant must not increment attempts. Never use
   the returned in-memory claim if the COMMIT result was uncertain.
2. **Complete.** With a separate claim/complete transaction, re-lock and verify
   the *same* purpose gate `FOR SHARE`; re-lock original owner and claim in the
   same order, and verify exact epoch, principal, generation, ownership and
   persisted immutable evidence. An expired/replaced claim must re-claim; it is
   not inherited by the stale attempt. Hold the gate and owner through the real
   transaction end, including the single-owner wallet/Key/usage/terminal and
   configured projection writes. Do not use an autocommit precheck as proof
   inside another transaction. If claim and complete are later combined, retain
   the same `FOR SHARE` until the combined transaction ends. No provider I/O,
   redelivery, generic refund, repricing or profile write. The synthetic
   transaction is network-free; this does not authorize removing the real Key
   cache fencing or moving it across the real transaction boundary.
3. **Failure / acknowledgement.** A failure-metadata tail is a separate bounded
   transaction and must re-fence the same claim before changing anything. Treat
   a fence refusal as stale local admission, **not** a charge/attempt failure.
   Only the original owner state, amount, input evidence and atomic ledger/Key/
   usage markers prove settlement. On lost ACK, reconnect with separately
   authorized readback and reconcile before classifying. A same-amount settled
   owner never reopens or repeats a debit; an absent/mismatched/unknown state
   is quarantined, never refunded or re-dispatched based on a lease. Projection
   hints committed by the settlement remain recoverable; the independent log
   repair pass is outside this worker's authority.
4. **Switch or recover.** A separate administrator takes `FOR UPDATE` on the
   same gate, compares exactly the expected purpose, epoch and principal, and
   advances by one to a pre-bound **different** LOGIN with the receipt in the
   same commit. The lock must wait for already-admitted work; a timeout changes
   nothing only if independently confirmed. A lost transition ACK requires
   authoritative joint gate/receipt readback with exact identity. A matching
   receipt with a newer current gate cannot give the earlier worker authority.
   A stale repeatable-read transaction must serialize-fail, not use an old
   gate. Rollback is another **forward** handoff to a compatible fenced runtime
   and distinct new LOGIN. Never decrement the epoch, revoke the fence or replay
   an obsolete transition to get the stock master back. Retain all new writes.

A time-limited retry decision is not permission to change or release funds.
A disconnected process cannot be declared gone because its timer expired. A
worker's allowed read may be advisory; all guarded mutations must take the lock
on their actual transaction and recheck. Only the fence plus authority map and
transactional tests can establish exclusion, never a returned flag, environment
setting, process-local join, or duplicate billing key alone.

## Subsequent executable acceptance matrix (not written or run here)

Add a separate guarded real-PG fixture only after a review of its isolation and
narrow SQL grants. Require a fresh cluster for each run; no inherited credentials,
pooled transport, old executable startup or production contact. Check the precise
failure class and per-ID row counts/amounts, not just command success:

- Before handoff, new principal cannot claim or write; afterward, old pre-opened
  and reconnected sessions cannot finish/claim/fail, even with inherited/SET
  roles or mutable labels. Reject direct DML, owner/routine escalation, changed
  schema lookup, metadata writes and unrelated scope. Inspect actual object ACLs
  and rights for both authenticated identities and all reachable definer paths.
- Hold a real admitted tx open and verify handoff blocks; test lock timeout and
  independent readback, then let commit or rollback resolve. A pre-handoff RR
  snapshot must not pass the current gate (`40001` or verified stronger denial).
  Verify rejected transactional writes leave both owner and ledger intact.
- Disconnect before claim commit, after claim commit before acknowledgement,
  after claim before complete, before financial commit, after commit before
  acknowledgement, and before the metadata tail. Re-open approved connections
  and inspect original snapshots, exact claim generation, owner terminal status,
  wallet, Key, counters, projection and any remaining holds. No lost ACK can
  produce a second charge, resize the hold, or authorize a provider request.
- Let a claim expire/re-claim with a new per-owner generation in the same epoch;
  stale complete or metadata must not mutate anything. Advance epoch between
  claim and complete and repeat the same check. No new temporary claim can
  authorize a different owner, Key, amount, policy or unmeasured state.
- Race the compatible ordinary synchronous settle against authorized background
  complete for the same original owner. One complete financial result, same
  original ownership, no duplicate terminal/projection or counter change. A
  lease is not allowed to disable the ordinary path. Unrelated ordinary requests
  still settle without relying on the worker's credential or availability.
- Mask handoff COMMIT ACK, read exact committed receipt and gate; test duplicate
  exact receipt, altered replay, later epoch and rollback to a **new** principal.
  Proof is per observation/session/version. Keep the original audit idempotency
  keys and all post-handoff transactions, never restore a pre-handoff snapshot
  over new receipts or treat stock im.22 as a compatible writer.

For real NewAPI wiring, first physically retire the unfenced old shared master
identity (including preopened sessions, memberships, owner/definer routes and
supervisors), or redesign ordinary write permissions to be independently
provable. Inventory alone cannot replace this. A generic GORM callback with
broad financial privileges is not the worker's fixed-purpose SQL capability.
A later design must either provide a narrow DB-owned financial entry preserving
actual current wallet/bonus/Key/usage/projection semantics and cache consistency,
or prove enforced coverage of every corresponding DML path without weakening
those rules. **Until then: HOLD even if every
synthetic test is green.**

## Current regression source

`protocol_source.go` compares exact typed synthetic observations for epoch and
claim readback. It does not read `session_user`, acquire a DB lock, classify
partial commits or confer permission. The callbacks/events of the real runner
are unchanged. The source-only unit was formatted and reviewed statically;
no test, build, migration, database, worker run or push was performed. Once
allowed, the **pure** checks alone can be run with:

```sh
go test -tags settlement_worker_fence_source_qa ./ops/qa/isolated-settlement-worker-fence -count=1
```
