# Synthetic PostgreSQL scoped Chat dispatch claim

**Source-only and not executed.** This three-file fixture creates no current
NewAPI runtime hooks, no changes to existing fixture files, no application
SQL or migrations, no worker, no provider or live charge, and no mechanism
to use its output to dispatch, settle, refund or switch production. Never
apply the SQL template manually. It is exclusively for the future, separately
authorized rehearsal described below.

## Exact preflight future rehearsal must meet

Use one **fresh, empty, exclusive and disposable** Linux PostgreSQL 18.6
cluster and a separate literal-loopback port under independent no-egress
containment. Prevent port forwarding, unrelated processes/client backends,
logging/capture of fixture role credentials and unapproved external access.
Require `fsync=on`, `full_page_writes=on`, `synchronous_commit=on`, and
disable prepared transactions. Verify the three durability settings on the
pinned bootstrap transaction before DDL and on the actual authenticated
connections/transactions that will report fresh outer commit acknowledgement.
The test refuses weaker settings, it does not change them. Do not reuse
the other writer-generation fixture's already-populated instance, an
operational connection setting, or a database merely because it has a
localhost name. No application or customer data belongs in this fixture.
Obtain the new cluster's system identifier independently at provisioning,
before the harness is used. An opt-in string is intent, not an attestation.

The test needs both `writer_fence_qa` and `scoped_chat_claim_pg_qa`, with the
original writer-fence explicit bootstrap requirements **plus**:
- `NEWAPI_SCOPED_CHAT_CLAIM_QA=1`
- `NEWAPI_SCOPED_CHAT_CLAIM_EXCLUSIVE_ACK=disposable-chat-claim-cluster-no-egress`
- `NEWAPI_SCOPED_CHAT_CLAIM_SYSTEM_ID`, the separately recorded exact system ID
  of this specific fixture cluster; it must also match the existing guard's
  independently supplied ID.

The reused guard rejects inherited PG settings, any mismatched version,
cluster, server port, database, login/effective identity, unexpected role,
membership, object, extension or active client, recovery mode and any 2PC
configuration. Call `preDDL` on the same pinned serializable bootstrap session
and transaction before creating roles/schema or changing grants. It proves an
instantaneous start condition, not ongoing isolation; external controls must
hold for the whole run. The test first denies an incorrect password for the
bootstrap and later independently denies incorrect passwords for both
synthetic identities. It must not proceed on trust authentication. Existing
fixture security/logging checks are mandatory. Keep all driver config and
per-role passwords out of source logs and reports; replacement passwords are
random in memory for this disposable instance only.

After explicit permission to run, select **only** this test in the already
authorized isolated environment:

```sh
go test -tags 'writer_fence_qa scoped_chat_claim_pg_qa' ./ops/qa/isolated-writer-fence -run '^TestIsolatedScopedChatClaimSingleMark$' -count=1 -timeout=65s
```

Do not run it now or together with the first writer-generation fixture. Stop
on uncertain installation or transaction state. Synthetic
readback uses a bootstrap-authenticated connection separate from the claimant
(and a dedicated bootstrap observer for the cancellation proof), **not** a
separate least-privilege read-only role. No destructive
cleanup or restart occurs in the source; discard the dedicated fixture only
under separate lifecycle authorization.

## Actual behavior intended for the fixture

A dedicated NOLOGIN owner controls fresh private synthetic tenants, Wallet/Key
held values and claim rows. Authenticated old/new LOGIN roles have no
membership or table privileges. They get only explicit EXECUTE on their
respective routines. Each SECURITY DEFINER routine verifies its independent
original principal using `session_user` OID over a pinned `pg_catalog` search
path. SET ROLE cannot change that principal. Direct table reads/writes and
adopting owner/session identity are refused. The bootstrap is privileged
only within this disposable installation. It, or a superuser/owner modifying
the fixture, is outside the enforced threat boundary.

A freshly inserted synthetic held row returns one private nonce and full xid
to its original caller. The harness keeps both only after positively
acknowledged outer prehold commit and never retrieves them as authority from
diagnostics or readback. Generating an already-held row returns no witness.
The future synthetic claim locks that existing unmarked owner and compares
the original nonce/xid/LOGIN/backend and locked finite-Key revision, fixed
synthetic wire/ingress/tariff digest sentinels, and fixed synthetic
cap and model/group/egress parameters. It inserts a request-ID primary-key
claim with unique nonce and marks `delivery_unknown_v2` in the **same
transaction**. The positive sequence uses a single original PG connection,
not an identity
claim based solely on reusable process IDs. Fixed 32-byte digest sentinels
check equality (including a different correctly sized digest and a bad
length); they are not derived from a real body/quote and do not prove either
binding. The narrow source does not establish
stable permission across backend/PID reuse, reconnection after process death,
or an actual application sender's one-use authority. No socket or provider
dispatch exists. The claim routines return an observation, never a permit.

Old routines simulate **only** the generic Held-state admission predicate from
the inspected source, not old workers/binaries or actual ledger updates. Cases:
- Old wins before mark: either refund-ready or settlement-review is recorded,
  and scoped cannot overwrite it or create a claim.
- Scoped locks first: a bounded old lock wait loses without moving money. After
  acknowledged mark both old admissions refuse; replay does not reissue.
- Historical/missing held, different principal, other backend, uncommitted
  original hold, stale Key revision and changed final-wire data fail closed.
- Known rollback leaves original Held and no claim. The cancellation case
  uses an explicit claimant transaction with no COMMIT. A dedicated bootstrap
  observer identifies both backends and the actual transaction-ID lock
  blocking the claimant on the original owner operation before deliberate
  cancellation in the passing case. The claimant worker exclusively owns the query,
  bounded rollback, and bounded connection close. If that worker does not
  report back within the bound, no test cleanup touches its connection.
  Even after a result, the test requires independent catalog evidence that the
  claimant backend and all its locks are gone while the exact blocker and
  transaction lock still exist. Only then does the bracketed verification
  path roll the blocker back and perform quiescent owner+claim readback.
  If required observation cannot be proved, the test fails closed and the
  isolated blocker has a server-side idle-transaction bound; no client
  timeout or pgx Close is used as proof and no claim is retried.
- A successful test COMMIT with deliberately discarded result models loss of
  application observation. Exact later readback can show the marked original
  owner and claim but cannot issue a second attempt. This is **not** a
  network-level lost-COMMIT-ACK experiment.
- Original synthetic held wallet/Key amounts remain unchanged; this fixture
  neither measures usage nor issues settlement/refund from marked Unknown.

Readback assists reconciliation only. Absence of a claim after known rollback
does not manufacture authority or prove a caller may retry; the first fixture
does not retry. Only actual same-origin authenticated prehold/claim receipt,
production writer/fence shutdown and per-ID old/new candidate validation can
establish future compatibility. In particular, validate real old generic
refund/settlement paths, redis/cache and worker in-flight fencing, measured
terminal and proven-unsent authority, and independent no-egress plus mock TLS
before considering any source activation. Timings, correctness at business
load and production rollback are not covered by this source-only tranche.
