# Scoped native Chat pre-send claim: isolated contract (HOLD)

Inspected NewAPI commit `882f1e084ae1a2ca1c030748d8fa6ed0e196071c`. This
directory specifies a proposed offline protocol and synthetic transition
checks. It contains no DDL, executable database operation, real claim issuer,
network transport, configuration, binding, financial mutation, or rollout.
Current native Chat is still unarmed and fails closed if a selected fixture
reaches the scoped boundary.

## What the existing owner can and cannot prove

- `model.BillingFinalization` has a unique RequestID and exact original wallet
  source, user, Key fingerprint and held amounts. `sameBillingIdentity`
  compares those amounts and the original authorization, not Key cache
  revision, native body, tariff, channel attempt, or a dispatch claim.
- Ordinary `ReserveBillingFinalization` may return a successful same-held
  replay and must not issue a dispatch claim. `ReserveBillingTokenTx` locks and
  checks the original Key for a positive delta, but returns without a lock for
  zero delta and does not compare CacheRevision. The immutable finite-Key
  middleware witness is an authenticated earlier snapshot, not the locked
  current row and not a hold. Never rely on the advisory cached balance.
- Existing `MarkBillingDeliveryUnknown` is an idempotent held→unknown update
  after uncertainty. It does not bind native wire data or grant permission to
  send. At the inspected version, plain settlement intent and refund
  admission both deny unknown (`billing_settlement_review.go:45–70`,
  `billing_refund.go:22–37`), the refund worker exclusively requires
  `refund_ready_v2` (`billing_refund.go:60–65`), and the reserve path refuses
  non-held owners. Older binaries and all operational tools still require
  separately verified checks; do not infer release-wide compatibility.

## Proposed minimum persisted contract

A new append-only private claim relation is proposed, not created here. It
belongs to the same PostgreSQL owner/transaction domain, with exactly one row
per existing `billing_finalizations.request_id` and a unique server-generated
claim nonce. The first scope permits only **attempt 1**, no lease, replacement,
retry, reopen, expiry-based return, or second logical sender. A later version
must deliberately review any change of that contract.

Bind the original wallet owner and finite Key (server-authenticated owner/Key
IDs, exact revision, existing fingerprint comparison), exact immutable held
amount/splits, route/format/model/group and selected server-owned channel/egress
epoch, frozen tariff identity, original bounded decoded-body digest and
transformed native-wire digest/positive token cap/stream mode, and the existing
server-generated RequestID. Persist only scoped private identifiers, bounded
digests and scalar values. Do not store request text, Key/plain credential,
request headers, raw provider URL/secret, or user-provided IDs. Start with the
isolated native TLS short-request path; streaming and the public upstream
must qualify independently. The fixed mock policy is not authorization to
operate a loopback service or recognize one from request input.

### Fresh attempt transaction

1. Select, authenticate and moderate using explicit trusted scoped route
   control flow, capture the original body-to-DTO receipt and finite-Key
   revision, qualify concrete direct sender and render exact bounded final
   wire; no legacy fallback, billing, response commit, or network has yet
   acquired permission merely by passing those checks. A separate scoped
   pre-hold port must provide positively acknowledged **fresh original hold**
   custody for that exact live invocation. An already-held row, same-held
   replay, later readback, or ambiguous hold acknowledgement cannot replace
   it. This port and its trusted witness do not exist in this slice.
2. In a scoped-only transaction lock the **existing** held owner. Do not use a
   generic owner helper that inserts a `building` row if absent. Require exactly
   unmarked `held_v2`, match the original identity and exact positive held amounts,
   validate original authoritative wallet evidence, then lock the original
   Key under the existing owner→financial user/ledger→Key order. Match
   owner/fingerprint, original revision and current finite/enabled/unexpired/
   nondeleted state. Verify original split conservation and current locked
   scope; don't create a replacement hold, treat a no-op reserve as proof, or
   compare current funds as a substitute for the original debit.
3. Insert the unique immutable claim only if absent. In the same transaction
   mark the exact held row `delivery_unknown_v2` with a distinct bounded
   `scoped_dispatch_claimed` diagnostic and require one mutation. The future
   implementation must bind the exact pre-hold financial and wire facts under
   lock; row identity/do-not-mutate checks and scope authorization cannot be
   supplied as arbitrary booleans. Reject a duplicate, even one with identical
   facts. Do not use a same-held owner, older unknown, normal
   MarkBillingDeliveryUnknown success, intent number, or a readback as
   permission to reissue.
4. Only the original issuance call with a positively acknowledged **fresh**
   COMMIT could eventually own an opaque local one-shot; a duplicate response,
   unknown COMMIT/driver acknowledgement, or readback after loss never mints
   one. The commit is the Key authorization point, so a revocation winning
   before it prevents admission; a revocation after does not create a second
   admission or revoke this one original acknowledged attempt. No database
   transaction or Key lock spans a provider call. Existing exact root-owner,
   cache/revocation and fence behavior must still be proven in a disposable
   isolated PostgreSQL and Redis qualification before enabling anything.

The eventual concrete choice is one local atomic consume from a shared private
state cell, not an exported copyable bool. Keep both client and fully rendered
request private to the same native sender; check final digest/method/origin/
headers/cap/body and claim identity, then consume once immediately before the
owned Do. No generic client, GetBody, provider/adaptor fallback, override hook,
retry, redirect, proxy-from-environment, downstream SSE header/keepalive or
callback may slip into that final gap. The exact native transport must be
qualified as one submission; no Socket, HTTP2/3, or transport retry preference
is inferred from an application flag.

### Unknown and terminal ownership

If COMMIT acknowledgement is lost, do not send. If the process stops after the
mark but before the local consume/Do, durable evidence intentionally still
says **unknown**. If it stops during/after Do without exact authoritative usage,
same result. An existing claim never grants another attempt, no expiry
automatically returns money, and no request timeout means zero cost. Readback
can identify exact reconciliation records only, not emit a permit. Known
rollback with held owner and no claim is not scoped dispatch authority; the
caller still must not silently fall back or retry the same workflow.

A separate scoped terminal operation must consume matching original claim
and measured usage evidence (request/claim nonce, custody generation, exact
amount and tariff/wire binding), then transition that exact unknown owner to
settlement review and commit single original-wallet/Key fulfillment and
accounting evidence under the established domain. It must not temporarily
restore Held or widen the existing generic settlement intent. Bounds and
unknown use remain quarantined; exactly-once applies to measured ledger
accounting, not a cross-system transaction with the provider.

A proven-unsent resolution would be a **separate** explicit scoped terminal
contract with authoritative no-send evidence and audit, not generic refund
ownership, a caller claim, timer, stale local marker or loss of process. This
first slice has no refund authorization at all, even for a known before-Do
crash from which independent no-send evidence is unavailable. Historical
ordinary emission of `delivery_unknown_v2` without this matching private claim
must retain its current manual review path.

Rollback first disables the scoped ingress and fences/drains the exact source
cohort; preserve the additive claim relation and unknown holds until reconciled.
No downgrade should restore Held, remove a unique claim, auto-refund,
re-dispatch unknown traffic, or drop evidence. Test mixed current/old writers,
old workers, config/pubsub/cache drift, lost ACK and crossed rollback in the
isolated fixture with no production/paid network. No rollout, backward
compatibility or capacity claim is justified by this static protocol.

## Synthetic source scope

`scoped_chat_dispatch_claim_source_qa` is a separate build tag with no default
application imports. The conformance functions compare declarative fixture
observations only. Matching holder/mark/claim output is named a shape, not a
capability, commit witness or execution claim. The fixture's Key row represents
the historical locked pre-send observation, never a terminal re-authorization
using current Key state. The fixture-only hold status and invocation match
declare a modeled fresh acknowledgement. They do not authenticate a real
issuer, prove a commit or serve as inputs for a real pre-hold port. There is no synthetic successful refund, and the
matching measured form merely outlines prerequisites for a future terminal
port. Actual DB transaction freshness, unique constraints and fences, native
send ownership and authoritative measured terminal operation are all unbuilt.
Source was formatted and inspected, **not executed**.
