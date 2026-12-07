# Funded lane runtime v1

This installation gives an explicitly enrolled paid-wallet account independent
funded lanes. One finite Key can fund several lane IDs. Allocation removes paid
wallet funds and Key remaining quota once; each request reserves and settles on
its original lane. User and Key root rows are written by allocation, return and
the separate bounded statistics worker.

The original `ops/upgrade/lane-v1` sealed experiments remain independent. These
scripts create a fresh authorized runtime schema and refuse any existing lane
table, owner column or control namespace. They never remove a seal from an
experiment or impersonate its database/GUC authorization.

## Installation and runtime authority

Use PostgreSQL 18.6 with `fsync`, `full_page_writes` and `synchronous_commit` on,
and `max_prepared_transactions=0`. Stop ingress and old workers, finish or retain
their original outstanding owners, revoke the retired logins and terminate their
sessions. The retired-login roster is explicit and canonical; runtime checks
their lack of login, membership, connection, table and column write authority.

Provision a restricted LOGIN runtime role, separate NOLOGIN lane/epoch owner and
NOLOGIN account-policy owner. Runtime must not own the database, base financial
tables or controls and must not have DDL, TEMP, role membership, superuser,
replication or RLS bypass authority. The control owner needs `EXECUTE` on
`pg_catalog.pg_control_system()`. Runtime and PUBLIC must not have that EXECUTE
privilege. The installer checks this precondition and does not change a shared
cluster's function privileges itself.

Base application tables, bonus provenance tables and the existing generic
analytical projection schema must already be installed by the ordinary offline
migration. Give runtime the base application's necessary SELECT/INSERT/UPDATE
permissions and sequence access. Give it USAGE on `public`; base roots remain
owned by the maintenance owner. The lane installer grants its own table/function
permissions and gives runtime SELECT-only account enrollment access.

Supply these psql variables to the maintenance-owner connection:

| Variable | Value |
| --- | --- |
| `lane_runtime` | Restricted runtime role name |
| `lane_owner` | NOLOGIN lane and writer-epoch owner |
| `lane_policy_owner` | NOLOGIN ordinary account-policy owner, for script 00 |
| `lane_system_identifier` | Exact observed PostgreSQL system identifier |
| `lane_database_oid` | Exact target database OID |
| `lane_generation` | Positive writer handoff generation |
| `lane_candidate_sha256` | SHA-256 of the exact gateway/worker executable |
| `lane_retired_login_ids` | Sorted unique JSON OID roster, for example `[16401,16402]` |

Run `00-install-writer-epoch.sql` only when the ordinary policy/epoch controls do
not exist. It creates a qualified production writer epoch with no fixture-name
assumption. An already independently qualified ordinary epoch can be reused.
Then run `01-install.sql`; it includes financial constraints and runtime fences
inside one transaction. Both installers reject pre-existing target schemas.
Installation requires no other connection to the target database. There is no
startup auto-migration or partial activation.

Create the ordinary enabled account-admission policy under its separate policy
owner, then run `05-enroll-account.sql` with exact `lane_user_id`,
`lane_policy_revision`, `lane_max_pending`, and `lane_max_reserved_quota` values.
Enrollment requires a pure paid wallet and no outstanding ordinary owner. While
enrolled, creating a new ordinary owner is denied. An existing original terminal
owner can still be replayed or probed with its exact identity. An empty lane set
remains a funded capacity failure instead of selecting another billing path.

`TestFundedLaneUpgradePreservesOrdinaryHistoryPostgres` verifies installation
over populated ordinary history, rejected reinstallation, enrollment guards,
unchanged original epoch/policy/ledger/outbox, original terminal replay and
unfinished-owner recovery alongside a new funded settlement and return.

The JSON `FundedLaneRuntimeConfig` has these exact fields:

```json
{
  "version": "funded-lane-v1",
  "system_identifier": "<observed decimal identifier>",
  "database_oid": 16400,
  "login_oid": 16403,
  "owner_oid": 16404,
  "generation": 1,
  "candidate_sha256": "<64 lowercase hex characters>",
  "retired_login_oids": [16401, 16402]
}
```

This is the inner `runtime` object. The actual
`BILLING_FUNDED_LANE_CONFIG_JSON` setting requires exactly six top-level fields:

| Field | Meaning |
| --- | --- |
| `runtime` | The complete identity object above |
| `user_ids` | Explicitly enrolled user IDs |
| `providers` | Explicit provider qualification objects described below |
| `request_connections` | Per-process funded request pool limit |
| `control_connections` | Per-process funded maintenance pool limit |
| `trace` | Whether to emit actual request/pool observations |

Funded serving is disabled by default on an installation without the funded
schema. Once that schema exists, startup requires its valid serving manifest;
clearing the environment setting does not restore ordinary admission. Ordinary
refund microbatching is separately opt-in through
`BILLING_SETTLEMENT_BATCH_CONFIG_JSON`. Each process owns its own pools, so the
database connection budget must include every gateway and worker process.

The model constructor verifies the running executable, native PostgreSQL pool,
main database identity, exact writer guard and independently owned lane guard.
The request pool must be separate from the main authentication/ordinary pool.
`ConfigureMaintenancePool` independently qualifies a third pool before ingress
and workers start. The immutable capability binds each transaction to its exact
native pool, observed database/role, epoch, binary and original retired roster.

Each transaction performs two authority round trips. The first query returns
three independent predicates: the original session check and both complete
guard catalogs. All resolvable relations, functions, operators and types in
these predicates belong to `pg_catalog`, including membership and ACL
comparisons. They can be planned before the session result is known without
resolving a user-defined operator or type. Only three acknowledged true results
allow the next query to plan or call either definer routine. The writer guard
executes once, its complete system/database/login/generation identity must
match, then the runtime guard executes. Both original shared row locks last
until the outer transaction ends. Function signature, language, volatility,
planner-support, source and configuration checks retain their original gates.
The pure preflight predicates share one READ COMMITTED snapshot; the independent
guard statement still reads current authority and takes its original locks.
These reads are never replaced by cached authority, and the five request
transaction boundaries remain.

The writer guard puts the complete namespace equality, `public` namespace and
original relation kinds inside a CASE condition around PostgreSQL's native
owner/table/column permission predicates. The original JOIN and WHERE remain;
the CASE keeps native evaluation inside that scope without materializing the
relation set. Roles, memberships, sessions and privileges are checked afresh in
each transaction. The two shipped installers and verifier bind the same revised
function body. A reused ordinary epoch must match that shipped body exactly.

The live Store's Reserve, Prepare, Observe and Settle calls each own a native
outer transaction. A private, single-use mutation scope binds that runtime and
transaction, so these four operations omit their redundant inner savepoints.
Any body error or panic aborts the outer transaction, including when a caller
catches the error. Only the original outer COMMIT acknowledgement can produce
a committed receipt. Other callers and sealed fixtures retain savepoints.

Reserve, Prepare and Send each load a fresh, narrow User/Token/database-clock
snapshot after their original locks. The query contains every field used by
the unchanged key authorizer, preserves soft-deletion and nullable-field
semantics, and retains Send's explicit finite-Key predicate. It adds no root
row lock and never reuses a snapshot across transactions. Expiry predicates in
the actual financial writes remain in place.

Live Observe writes immutable evidence and its original owner transition in one
dependent data-modifying CTE. Fresh Settle keeps the event INSERT and grant CAS
as separate statements, preserving their trigger-visible pre-state and applied
grant snapshot. Its terminal owner update, generic outbox, statistics queue and
log queue form a second dependent chain. Each write consumes the preceding
write's `RETURNING` row; independent counts must all equal one. The query never
relies on reading a sibling CTE's modified base table, following PostgreSQL's
[data-modifying WITH visibility rules](https://www.postgresql.org/docs/18/queries-with.html).
Any failed count, conflict or query error aborts the original outer transaction.
An unknown acknowledgement keeps the original request identity for readback;
there is no fallback write chain. Exact replay retains the existing evidence
checks and never recreates consumed statistics or log jobs. Sealed fixtures
retain their original statements and savepoints.

By static call-path count, a normal fresh runtime request issues 40 client SQL
statements: Reserve 9, Prepare 8, SendUntilWritten 9, Observe 5 and Settle 9. Five BEGIN
and five COMMIT calls are additional. Authentication, routing/group-version
reads, ordinary logs and background projections are outside that count.

Read-only rate-limit and group-price calculations keep the admitted version
under the local runtime read lock and verify it against primary at Finish.
Callers discard the calculated result on failure before consuming a rate-limit
slot, billing or sending. Initial authentication, the pre-consume point check,
channel affinity and sensitive-check opening fences retain their contracts.
By static call-path count, the fixed fixture makes 12 ordinary group-version
reads per fresh hot request; this is separate from the 40 funded SQL statements above.

## Funding, request lifecycle and account caps

`FundGrant(ctx, originalGrant, transferID, quota, lease, limits)` transfers equal
paid and finite-Key budgets. The original User/Key IDs, Key fingerprint, auth
and cache revisions, LaneID, funding epoch and holder generation are immutable.
Allocation does not change authorization revisions. Success means the outer
transaction acknowledged COMMIT. Any error retains the same original ID and
parameters for replay; it never authorizes a replacement allocation or request.

Each grant allocates a positive `max_pending` and `max_reserved_quota`. Funding
holds the financial user row while checking the sum across all undrained grants
against the independently enrolled account policy. Fresh request transactions
check only their grant's `open_requests`, `held`, available budget and limits;
they do not aggregate all account owners. Up to 64 undrained grants are allowed
per account. Each grant retains at most 4,096 original request owners, including
terminal ones. Operators must stop and close a resolved grant and fund the next
epoch before its retained history or available funding is exhausted.

The one-second grant-selection hint cache joins concurrent refreshes only for
the same User, Key and fingerprint. The first caller performs the live read in
its own call; other callers can cancel their own wait independently. Errors are
not cached or implicitly retried. This hint chooses a candidate lane; Reserve
and dispatch still verify its current funding, limits and authorization in PG.

Used-grant closure reads the original terminal records by lane and funding epoch.
The cancellation-event index covers those two columns. Settlement events use the
leading columns of their existing unique constraint on lane, funding epoch and
prior spent quota. These indexes support scoped inventory reads and the closure
count/sum checks as retained grant history grows.

For every grant:

```
paid_available + held + spent + paid_returned = paid_budget
key_available  + held + spent + key_returned  = key_budget
held <= max_reserved_quota
open_requests <= max_pending
```

The actual entrance is a server-qualified native OpenAI Chat route under
`wallet_only`, with one fixed channel/origin/model/credential contract and no
automatic channel fallback. Runtime accepts only canonical quote version 2:
it preserves version-1 pricing and adds the server's input bound and provider
contract digest. The quote binds the exact final outbound-body digest. Native
terminal buffered/SSE usage is priced from that frozen quote. A provider input
or output bound violation, reserve overrun or quota-domain overflow persists
`lane_review_v1` and retains the original hold.

Each provider object has exactly `id`, `evidence_sha256`, `evidence_reference`,
`protocol`, `channel_id`, `origin`, `model`, `credential_sha256`, `organization`,
`billing_policy_version`, `max_billed_input_tokens` and
`max_billed_output_tokens`. The protocol is
`native-openai-text-bounded-v1`. There is no default provider qualification.
The operator supplies the evidence metadata; runtime validates its shape and
binds the whole profile into the quote digest. It does not fetch the referenced
document or independently establish the provider's billing limits. A real
provider's qualification must cover implicit input framing/context, all billed
output under the requested cap and the absence of additional fee classes.
The isolated acceptance fixture qualifies its own fixed synthetic mock.

Version 2 requires an explicit nonnegative `group_config_version`. A fresh
installation without a `GroupConfigVersion` option has baseline version zero,
matching ordinary admission. The runtime holds the shared group namespace
fence when reading that baseline and checking the frozen quote. The installed
trigger fences the first version insertion, later updates/deletion and key
renames against funding and active grants. Group version changes require all
grants drained; historical observation and settlement keep the original quote.
The sealed version-1 codec and fixture continue to require a positive version.

`Reserve` claims the common request ID and updates the original lane atomically.
`PrepareFencedDispatch` returns a one-use attempt only after a fresh outer
dispatch COMMIT ACK. Serving uses `SendUntilWritten`: its owned HTTP/1 transport
holds the lane control fence until the complete immutable request has actually
been written to the plaintext connection, then waits for the SQL COMMIT ACK.
The transport verifies the actual fixed Content-Length and body SHA-256 at that
boundary. HTTPS uses the same observer outside the normally verified TLS
connection. Redirects, HTTP/2 replay, GetBody replay and idempotency retry headers
are unavailable on this path; idle HTTP/1 connections remain reusable.

The request database connection is released before waiting for response headers
or the 120-second SSE body. The original request cancellation remains attached
to that network lifetime. A socket write that is still stopping retains the
database fence; failed writes and missing COMMIT acknowledgements retain the
original dispatched owner. No recovery lookup or copied receipt can create
another attempt. The compatibility `Send` method keeps its original header
boundary, but the serving adapter does not use it.

`httptrace.WroteRequest` and body EOF are deliberately insufficient evidence.
In the pinned Go transport the final buffered socket flush can occur after the
WroteRequest callback. `internal/fundedhttp` observes successful real connection
writes and joins their callbacks before reporting a failed attempt.

`Observe` durably records trusted terminal evidence. `Settle` atomically changes
held/spent amounts, the terminal owner, immutable settlement event, generic
analytical outbox, lane statistics queue and usage-log correction queue. Old policy, expired lease or revoked
credential cannot redirect that existing owner's settlement. Duplicate work
must match the complete original evidence. `CancelBeforeDispatch` is restricted
to a definitively held, never-dispatched owner and writes its own receipt.

## Revocation, recovery and closure

Database triggers fence User/Key security mutations through each affected lane
control and stop grants. Dispatch reads current roots without locking them only
after taking that control fence. Financial root changes require a restricted
transfer intent and deferred verification against the exact original allocation
or return receipt. Group authority changes require drained grants. Key identity
replacement/deletion and account-policy changes also wait for pending original
statistics, preserving the historical identity of counters.

`RecoveryOwners` returns bounded pages of original owners and frozen quotes.
`RecoverSettlement` runs on the maintenance pool and settles only persisted
observed evidence. Dispatched, unknown or review owners keep their holds.
Neither wall-clock expiry nor a missing worker proves that a request was never
sent, so neither releases money.

Stop the original grant before closing. `CloseGrant` returns unused funding when
there are no owners and performs full retained-inventory verification for a used
grant. All owners must have matching immutable cancellation/settlement evidence.
A fully spent grant still writes a zero-return closure receipt. Return credits
only the original wallet and finite Key, without re-enabling its status. Exact
return replay is independent of a later generation; no request/event is deleted.

The CLI exposes `snapshot`, `fund`, `renew`, `stop` and `close`. There is no
automatic renewal, refill or rotation worker. `renew` uses an exact
`previous_lease` compare-and-swap and only extends an open, still-valid grant;
it does not increase funding or clear retained owner history. Replaying a fund
transfer ID repeats its original operation and cannot add funds. For a new
funding cycle, resolve the original owners, stop/close the grant and use a new
transfer ID with the next funding epoch and holder generation. Dispatched,
unknown or review holds prevent closure until original evidence resolves them.

## Statistics and operational verification

Run `ProjectStatistics(ctx, limit)` from the recovery/maintenance worker with a
limit of 1–32. It claims the durable queue with SKIP LOCKED, writes one immutable
applied guard per original event, updates lane totals and aggregates legacy
User `used_quota`/`request_count`, Token `used_quota`, and Channel `used_quota` in
the same transaction. It writes each affected root once per batch. Allocation
and return never add consumption to these counters. Statistics-only updates
keep the authentication hashes intact: they change neither UserBase fields nor
Token identity, permissions or remaining quota. The token usage endpoint reads
current counters from PostgreSQL. Funding, return and actual balance/permission
mutations retain their original cache eviction and quota fence after the outer
COMMIT acknowledgement. PostgreSQL remains financial authority. The normal
queue is transactional, so no historical scan is needed. `RepairStatisticsQueue`
provides a bounded explicit recovery sweep.

The separate `billing_lane_log_pending_v1` queue reconciles an original pending
usage log after recovery settlement. It uses a bounded due index, preserved
attempt identity and retries; it cannot settle money or create a new owner.
Each batch contains at most eight jobs. One qualified PG transaction claims
the jobs and reads each original owner, quote, native usage, event and outbox;
display reads or corrections start only after that claim COMMIT is acknowledged.
A second qualified transaction ACKs successful displays by the complete original
`(request_id, attempts, next_retry_at)` tuples and records per-ID retries. Bad
evidence is isolated to its original job; cancelled, unstarted tails are retried.
An unknown claim COMMIT retains all original 30-second leases; an unknown display
COMMIT retains that ID for readback. Conflicting records remain parked for
explicit reconciliation. The worker retains its five-second round budget and
a separate, joined one-second ACK/retry budget. Runtime startup checks the queue
shape, primary key, owner foreign key and due index.

The generic `billing_projection_events` outbox uses `source=lane_paid_v1`; both
the PostgreSQL reporting worker and ClickHouse event validation accept that
source. Their independent delivery guards preserve original request identity.
The PG reporting CLI accepts `-poll-interval` as a positive Go duration, defaulting
to one second after a non-full batch. The delayed-header acceptance configuration
uses `100ms`; batch size remains 128 and full batches continue immediately.

Shutdown joins native HTTP/SSE callbacks and settlement workers before closing
their pools and flushing the final logs. `SHUTDOWN_TIMEOUT_SECONDS` defaults to
120 seconds. The full-length SSE acceptance explicitly uses 180 seconds so a
stream's two-second header delay, 120-second content and cleanup can all drain.

`04-verify.sql` reports role/epoch authorization, grant conservation, account cap
allocations and per-request evidence without exporting usable credentials.
`PoolStats` exposes request/maintenance `sql.DBStats`; the request lock observer
records actual explicit root financial lock acquisitions. The focused real-PG
regression is `TestFundedLaneRuntimePostgres`, using only an explicitly supplied
owned loopback PostgreSQL 18.6 cluster and randomly named databases/roles.

The QA generator accepts `--request-connections` from 2 through 64, defaulting
to 16, and records the value in the bootstrap receipt and runtime manifest.
The current validation sequence explicitly uses request/control/ordinary pools
of 16/4/16 per process. In the saved `bf5437fb` diagnosis, increasing only the
request limit to 32 moved substantial queueing into the ordinary pool and did
not meet the original latency or financial-completion gates. Pool capacity is
therefore an observed workload setting, not a substitute for reducing request
work or completing the fixed-rate acceptance sequence.
