# Scoped Chat ledger: isolated intermediate source checkpoint

This source is **not runtime-qualified**, not an enabled route, and not a
production upgrade. Do not infer passing tests from the presence of fixtures.

## Preserved original contract

- `ReserveBillingFinalization` always passes a nil private receiver. Ordinary,
  unsupported, subscription and non-scoped traffic do not gain a scoped ACK,
  hashing/allocation, second debit or additional SQL from this feature.
- The original financial owner and its paid/bonus/reward shares remain the only
  source of truth. No lane balance is substituted for an ordinary hold.
- A fresh scoped ACK can only follow the original native PostgreSQL outer
  COMMIT through a private receiver, never held-row readback or public flags.
- The unpublished receiver is single-use and binds one exact invocation,
  original authorization, pinned pool, canonical quote, body digest, target,
  revisions, client-IP facts and settlement recovery. There is no public issuer.
- Claim journals and `held_v2 -> delivery_unknown_v2` share one transaction.
  Manual exceptions/overflow keep `delivery_unknown_v2` and **no executable
  recovery payload**, so a zero amount cannot become a normal settlement.
- Only a bounded valid terminal can admit original-source settlement recovery.
  Observation replay compares the whole journal and financial owner.

## What this does NOT yet establish

1. No genuine service issuer currently joins ordinary TokenAuth, registered
   route, body receipt, final route credentials, original quote and hold. Test
   construction of a private receiver is explicitly synthetic.
2. The existing ordinary billing session uses a separate five-second context,
   canceled immediately after return. It must not be confused with an ingress
   lifetime. A future checked adapter must separate these lifetimes without
   weakening request/receiver identity, rather than reuse this canceled context.
3. No provider input-bound verifier certifies implicit remote context. Local
   token estimates, a public URL or a fixture response do not supply that proof.
4. Local `writerAlive` cancellation is not a post-COMMIT database-generation
   recheck at network send, not old-writer fencing and not network recall.
5. The private table schema is fixture-only and has no startup migration,
   installer/ACL grants, live product factory, background recovery entry or
   automatic cleanup. Replacement processes cannot reconstruct a send permit.
6. The schema, pure source regressions and mechanical ACK fixtures are unrun.
   Real original-hold PostgreSQL COMMIT/ACK-loss, concurrency/lock ordering,
   replay/cancel/settlement/refund and same-ID end-to-end acceptance remain due.

## Exact next evidence required before activation

Use an owned loopback-only disposable PostgreSQL 18.6 and Redis 8.8.0 fixture,
with durability enabled and a local mock upstream. Prove fresh original hold,
claim, one send and one settlement through normal auth/rate checks; reject old
held/replayed/unknown receipts and changed Key/body/route/quote. Inject failed
COMMIT, lost ACK and cancellation before and after claim/send. Manual overflow
must preserve hold, refuse ordinary `Settle(0)`/refund, and replay identical
observation without creating funds. Inspect each request and original wallet,
Key and source-ledger identities. None of these runtime outcomes are claimed
by this checkpoint.

## Legacy callback database-type boundary

The process database-type global has public setters; it is not immutable.
Scoped reservation rejects a non-PostgreSQL mode and explicitly locks the
original User row on the pinned native PG transaction before invoking wallet
callbacks. It rechecks mode before callback and COMMIT/ACK. Existing generic
nil-receiver calls do not take additional queries. The original order remains
receipt -> User -> original funding rows -> Key. The superseded early-Key-lock
source prototype was discarded without execution; it must not be integrated.

The original token callback still consults the mutable process mode. Point-in-
time checks do not prove that no callback can switch and restore that mode.
Therefore **full callback/native-PG qualification remains HOLD**, not a complete
independent-pool lock proof. A future exact callback integration must preserve
its existing lock position and use the pinned transaction's dialect; do not
invent a new lock order to avoid this proof. No public receiver issuer exists.
The added negative source fixture is unrun and changes/restores mode serially.

## Same-call and observer closure (dormant bridge)

The scoped-only reserve derives a private bounded five-second PG operation
from the **exact pinned ingress pointer**. The database child is not a send
identity. COMMIT/ACK checks require the same live parent and child; the child
is stopped after minting and dispatch only accepts the still-live parent.
Ordinary service continues its existing detached reservation lifetime and has
no scoped receiver. No product service entry or permissive receiver issuer was
added. This split does not qualify the parent's route/auth/provider proof.

`observeOwnedTerminal` is package-private, uncalled and accepts only an
opaque model-side envelope bound to the original committed claim's private
terminal actor. That actor exists only after the exact permit consumption and
can nominate one terminal, not re-send, refund, or produce another reservation.
The model envelope has no product constructor. The SQL keeps its conflict and
identical durable replay checks, but the same live handle cannot submit again
on an unknown COMMIT; durable recovery needs its own witnessed path.

The real buffered/SSE transport envelopes belong to `relay/channel`, which
imports `service` which imports `model`. Those envelopes retain the exact
transport attempt, ingress and permit. They cannot construct this ledger's
private envelope. Any future bridge must preserve both the concrete
transport-owned response and this original terminal actor; a generic scalar
callback, serialized bytes, detached DTO, or cloned wallet debit policy would
erase that authority. No cross-package mint or real ledger admission is
asserted by these source-only tests.

## Executable settlement publication and real fixture gap

The existing ordinary settlement worker resolves the package-global `model.DB`
root. A guard-store connection to PostgreSQL, or even a second GORM handle
sharing one `*sql.DB`, is insufficient. Before a measured scoped observation
can publish executable ordinary recovery, its already guarded native
transaction now requires the exact host root, consistent native pool captured
from the actual opener's Statement and Config before Begin and matched to the
native transaction's Config, standard schema naming, PostgreSQL main mode,
and that session's `pg_catalog, public` resolution/unchanged role. If not eligible, keep measured usage in the private
journal and mark the original owner `delivery_unknown_v2` with
`settlement_authority_unqualified`, no executable recovery. Reobserving that
same manual record does not upgrade it. A detected root switch or SQL failure
aborts publication; a failed transaction is not represented as observed.

This check is only in the scoped observation source. It does not synchronize
mutable application DB globals, make all pool sessions identical, prove
ordinary workers on other processes target the same writer, or revoke old
writer permissions. Existing ordinary recovery is unchanged. Genuine isolated
qualification still needs an independently provisioned restricted runtime
writer and its separately owned guard, no old worker or real provider egress,
and real original-source accounting under the same isolated DB. The existing
outer-COMMIT lane fixture uses a database-owner role and cannot stand in for
that writer guard. A successful isolated run must show actual native COMMIT
of the original wallet and Key hold, one native receive bound to that claim,
then exact original wallet/Key/usage settlement and a no-settle isolated
store mismatch. A synthetic ACK, altered account order or raw usage envelope
cannot close the real chain.
