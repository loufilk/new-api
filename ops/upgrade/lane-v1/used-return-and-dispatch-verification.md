# Used-grant closure and final dispatch verification

Review date: 2026-12-07. Database contract exercised on isolated PostgreSQL 18.6
with `fsync`, `full_page_writes` and `synchronous_commit` enabled. The source
remains sealed: these SQL companions retain the existing `CHECK(false)` seals,
are not runtime migrations, and do not create a production store factory.

## Durable return of a used allocation

`PaidLaneV1Store.CloseUsedGrant` owns its outer transaction. It locks the original
namespace, user, finite Key, control and stopped grant, then reloads the entire
original epoch's owners, usage, settlement events, cancellation events and
funding ledger. Caller-supplied offline assessments cannot authorize a return.

Closure requires every retained owner to be either settled from its original
committed usage or canceled before dispatch. The settled-spend intervals must
cover exactly the grant's spent total. Held, dispatched, unknown and review
owners prevent closure. The original grant, owners and terminal evidence stay
retained after closure.

`17-sealed-used-return.sql` adds a separate immutable receipt and deferred
conservation checks. A positive remainder credits only the original paid wallet
and finite Key's remaining quota. A fully spent grant receives a zero-amount
closure receipt with no wallet operation. Closure does not project usage or
increment Key used quota. The existing never-used-return contract is preserved.

An acknowledged repeat of the same return ID verifies the original receipt,
full terminal cohort digest and original credit ledger. It can recover a lost
COMMIT acknowledgement after reconstruction on another connection, after funding
a newer generation, or after a later Key change. A different return ID cannot
credit the same allocation again. Unknown COMMIT returns no success receipt.

The complete evidence bound is 4,096 original owners per grant. SQL 08 now
enforces that lifetime limit when admitting a fresh owner, under the grant's
existing `NO KEY UPDATE` lock. Its `VOLATILE`, `READ COMMITTED` count includes
the new row and every earlier owner in the same lane and funding epoch,
including settled and cancelled owners. `row_security=off` rejects filtered
inventories. The 4,097th insert fails atomically before any grant-money update;
an outer rollback does not consume a history slot. An exact existing-owner
replay does not enter the fresh-insert trigger or consume another slot.

### Handling a full grant

`ErrBillingLaneV1GrantFull` identifies only PostgreSQL's named capacity
constraint on `public.billing_finalizations`. The sealed service reports
`grant_capacity_exhausted`, keeps the original attempt for reconciliation and
does not mark dispatch, call transport, or fall back to the ordinary wallet.
The error requires grant rotation; refunding an earlier request releases its
money but cannot release its retained history slot.

1. Stop admitting new request IDs to the full original grant. Existing owners
   retain their original request, quote, grant and generation. Do not delete
   old owners, rewrite their binding, or reconstruct an attempt to resend it.
2. Resolve existing owners using their original terminal evidence. Only a
   proved never-dispatched owner may be cancelled. Dispatched, unknown and
   review owners continue to hold funds and prevent closure.
3. Stop the grant through its control fence, drain the original requests, then
   close it using one stable return ID. The full 4,096-owner history remains
   present; exact terminal reconciliation returns the original remainder once.
4. A future allocator may fund a new epoch only after the existing qualified
   funding/generation protocol accepts that transition. Independent lanes may
   drain separately. This error itself grants no funding, replay or send
   authority, and it does not enable the sealed production factory.

At 3,000 RPM for 30 minutes, 90,000 new request IDs require at least 22 such
history cohorts across the account's lanes. Both the rollover scheduler and
its concurrent-stream acceptance must be implemented before live lane use.
An already oversized historical grant remains blocked for explicit exhaustive
reconciliation; this change does not truncate its evidence to make it close.

## Dispatch is fenced at the transport callback

`PrepareFencedDispatch` creates an opaque process-local attempt only after the
store's own fresh dispatch-mark COMMIT acknowledgement. A repeated mark, missing
ACK, canceled original context, zero value or reconstructed receipt cannot
produce another attempt. Copies share its atomic consumption bit.

`PaidLaneV1DispatchAttempt.Send` reloads authoritative scope and holds the
following locks through one complete buffered transport callback:

| Record | Lock | Purpose |
| --- | --- | --- |
| Namespace / group version | Shared advisory / SHARE | Freeze the original group policy |
| Original user and finite Key | SHARE | Prevent a concurrent scope change while the callback runs |
| Original lane control | SHARE | Exclude stop and generation change |
| Original request owner | SHARE | Keep this original attempt's state fixed |
| Grant | KEY SHARE | Protect identity while allowing same-generation money updates |

`stopBillingLaneV1GrantTx`, also used by the credential-stop primitives, takes
control `NO KEY UPDATE` before taking the grant lock. It either commits before a
send can enter, or waits for the active control holders. Same-generation reserve
and settlement need no exclusive control lock and can complete while another
HTTP response is still being read.

`18-sealed-dispatch-control-fence.sql` adds a phase-change trigger. Raw phase
updates must acquire the same control lock with `NOWAIT`; they fail if a sending
transaction holds it. This prevents a direct phase update from bypassing the
control and avoids waiting with the reverse grant-to-control lock order. The
dispatch SQL entry point verifies that the trigger exists and is enabled before
it accepts the current generation. Missing or disabled guard means no HTTP.

The private model-backed service session now wraps its actual `transport.send`
call with this fence. It does not accept terminal usage if the fence loses its
connection or COMMIT acknowledgement, even when HTTP completed. The service
callback itself also rejects repeated invocation.

The buffered callback has a maximum lifetime of 30 seconds and retains the
original request's cancellation. Root wallet/Key writes and namespace mutations
can wait behind these shared scope locks; no production latency or throughput
claim follows from the contract tests. Streaming transport needs a separate
qualified lifecycle.

## Verification and reproduction

The commit fixtures require a **fresh, empty disposable database for each test
process**, a literal loopback connection, a restricted owning role and database
whose names begin `newapi_lane_fixture_`, and the explicit outer-COMMIT opt-in.
Their pre-DDL checks reject existing money, privileges, fallback hosts, disabled
durability and unsupported server versions. TestMain must be configured for
PostgreSQL; the lane store requires Redis to remain disabled in this fixture.

After provisioning the fixture, run each committed suite against its own fresh
database, setting `TEST_MODEL_POSTGRES_DSN` and
`TEST_LANE_OUTER_COMMIT=isolated-real-commit`:

```sh
go test ./model -count=1 -run '^TestBillingLaneV1UsedClosurePostgres$'
go test ./model -count=1 -run '^TestBillingLaneV1OuterCommitRecoveryPostgres$'
go test ./model -count=1 -run '^TestBillingLaneV1FinalDispatchFencePostgres$'
```

With `TEST_SERVICE_POSTGRES_DSN` set to an isolated PostgreSQL database, the
affected service composition checks include:

```sh
go test ./service -count=1 -run '^(TestPaidLaneAdapter|TestSealedSession|TestSealedSettlement|TestSealedPaidLaneHandoff)'
```

The used-closure suite covers additive/repeated schema application to existing
terminal history, positive and zero remainders, canceled-only history, bare
drain rejection, refusal of same-transaction terminal evidence, preservation of
unused returns, lost ACK, cancellation after COMMIT, rejected COMMIT, a real
deferred database rejection, independent-connection replay and newer-generation
funding. The fault proxy changes the result at a real COMMIT boundary; these ACK
tests do not simulate a physical database crash.

The dispatch suite uses actual loopback HTTP and observes request arrival,
response headers and complete response body separately. It proves:

- A stop committed after the dispatch mark prevents HTTP from starting.
- While one body is blocked, another owner on the same grant completes reserve,
  dispatch, HTTP, observation and settlement; a raw phase update is rejected
  and the regular stop is observed waiting in PostgreSQL's lock graph.
- After drain and exact closure, a newer generation sends and settles while
  the old process copy and a reconstructed old request cannot send again.
- Original-context cancellation cannot be replaced with `Background`;
  cancellation while waiting for control causes no HTTP, and cancellation after
  headers retains the original hold without accepting complete usage.
- A changed body, revised original Key, missing/disabled phase guard or database
  connection closed before send causes no HTTP.
- Lost mark/fence ACKs cannot create another attempt. A database backend
  terminated after HTTP headers causes the completed body to remain unconfirmed
  for accounting and leaves the original dispatched hold intact.

The capacity regression builds 4,095 genuine committed histories, including
one charged request and 4,094 never-dispatched cancellations, then exercises
outer rollback, deferred COMMIT rejection, multirow insertion, hidden RLS
history and a stale isolation level. Two independent sessions contend for the
last slot; PostgreSQL's lock graph witnesses the wait before the winner
commits, and the loser must leave no owner or money change. The resulting
4,096-owner grant is then stopped and closed, preserving all owners and
returning the exact remainder once, including on close replay.

## Conditions for production activation

These are tested store/service contracts. Production route and provider
registration, Redis/cache coordination, lane recovery scheduling and the
30-minute lane-profile load acceptance still need to use one integrated SHA. The
store's private fixture capability and credential-integration source seal remain
in place.

Database locks do not retract an already transmitted upstream request. If a
database connection disappears between validation and network I/O, an isolated
process may lose its database lock while still owning upstream credentials.
Production cutover therefore also needs ingress closure, original-request drain,
old-writer termination or independently controlled egress. Unresolved dispatched
owners continue to retain money and prevent used-grant closure; no lease timeout
turns that uncertainty into a refund.

The authorization review references [OWASP ASVS 5.0.0](https://github.com/OWASP/ASVS/blob/v5.0.0/5.0/docs_en/OWASP_Application_Security_Verification_Standard_5.0.0_en.csv),
particularly `v5.0.0-8.2.2` (original resource authority), `v5.0.0-8.3.1`
(trusted service enforcement), `v5.0.0-8.3.2` (current authorization changes)
and `v5.0.0-8.3.3` (original subject rather than intermediary privileges), plus the official
[Authentication](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html),
[Session Management](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)
and [Authorization](https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html)
guidance: authoritative server-side permission checks, explicit revocation,
default rejection, and safe error handling. This change does not qualify the
unregistered runtime or claim application-wide ASVS compliance.
