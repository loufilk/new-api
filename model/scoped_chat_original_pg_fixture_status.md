# Isolated original wallet / Key acknowledgment fixture (source only)

Not executed. This is a test-only seam for a separately authorized dedicated
PostgreSQL 18.6 rehearsal. It does not change production code, migrate a
schema, install a runtime role, or start Redis. When explicitly run later,
it will open its own ephemeral loopback TLS mock and send exactly one fixed
synthetic request. It cannot contact a real provider. It exercises existing
wallet/Key/terminal primitives, not a real user's authenticated request.

## Independent prerequisites

Provision a fresh exclusive disposable cluster on a literal `127.0.0.1` port,
with independently enforced no egress, no external forwarding, no other app
sessions, no real credentials or customer data, and durability enabled. A
trusted isolated installer, outside this harness, owns the schema and installs
the actual model tables (including plain RLS-disabled options with no existing
GroupConfigVersion row) along with the scope guard described in
`ops/upgrade/scoped-chat-writer-guard-20261206.md`. Install its exact source
body and role ACL, not the synthetic `iwf_*` table APIs. The runtime role must
be distinct from the database owner and guard's restricted NOLOGIN owner.

Fixture target names are fixed: `newapi_scoped_original_qa` and
`newapi_scoped_original_runtime`. The installer preprovisions the empty
`public.users`, `tokens`, `balance_ledger`, `balance_ledger_operations`,
`billing_finalizations`, `scoped_chat_dispatches_v1`, `channels` and any ordinary wallet
auxiliary tables required by this exact build. It owns the permanent
`public.scoped_chat_original_qa_manifest` marker, with `fixture` equal to
`newapi_scoped_original_owner_v1` and `scope` equal to `empty_fixture`. Runtime
can read that marker but cannot write to it, create schemas, or use TEMP. Give
only the minimum fixture-table and sequence permissions for the original
wallet/Key mutation. The test harness receives no installer/admin credential.
Keep the restricted runtime closed to all other applications.

Explicit opt-in `TEST_SCOPED_CHAT_ORIGINAL_PG=owned-disposable-original-owner-no-egress`
requires the build tag `scoped_chat_original_pg_qa` and exactly one selected
`TestScopedChatOriginalPGFreshHold` run (`-run '^TestScopedChatOriginalPGFreshHold$' -count=1`).
Tagged invocations without opt-in and alternate test selectors refuse without
opening a connection or entering generic TestMain. The runtime DSN is supplied only via
`TEST_SCOPED_CHAT_RUNTIME_DSN`. It must use the dedicated names, single literal
endpoint and explicit `sslmode=disable` within the separately isolated local
fixture; inherited PG and ordinary test/production DB settings are rejected. Enabled shadow
projection is also rejected; this case does not provision or qualify outbox tables.
Do not paste credentials into logs or source. Provisioning separately records
`TEST_SCOPED_CHAT_PG_SYSTEM_ID`, `_DATABASE_OID`, `_LOGIN_OID`,
`_CONTROL_OWNER_OID`, `_GENERATION`, and `_FENCE_NONCE` (the latter names all
share the `TEST_SCOPED_CHAT_PG` prefix). Those values must not be discovered
from a failed runtime check, copied from production, or guessed.

Before the test body or any mutation, TestMain will check the exact native
guard, active role, database and port, lack of other clients, schema resolution,
privileges, inactive RLS on exact plain fixture relations before empty-table
reads, and guard durability. It uses no AutoMigrate (even
in TestMain), no fallback dialect, and no bootstrap SQL. Failed or uncertain
qualification is terminal, never a reason to switch endpoints or users.

## Intended evidence when run

The test uses the actual scoped reserve writer with its original production
`DebitQuotaTx`, `WalletRequestReceiptTx`, and `ReserveBillingTokenTx` functions
for a paid-only synthetic wallet. The valid fresh ACK must come from actual
outer COMMIT. A held-row replay must not execute either callback or create
another ACK. An injected application rollback after both original writings
must leave no extra idempotency header or ledger/owner rows and no extra
charge; the applied operation retains exactly one matching header and detail. Readback uses a
second native connection to the same isolated runtime pool, in a read-only
transaction; it is not an independently least-privilege reader role.

This fixture also exercises the actual guarded `Claim` transaction after its
own original native hold ACK. The exact canonical ASCII mock contract, original
paid-share digest, and unique owned loopback+certificate target are all fixed
before claim and checked again against the committed hold. The mock QA plan
reserves a socket without serving before the durable claim. A tagged
transport then consumes that exact claim once, serves and sends its one fixed
canonical body over TLS, rejects redirects/proxies/retries, and receives the
exact finite native response. It does not reuse the generic channel transport
or accept caller-supplied usage, bodies, endpoint, client, or credentials.

The independent reader checks exactly one durable journal and the same
`delivery_unknown_v2` owner after claim; replayed ACK, duplicate claim and a
separate canceled ingress fail. Ordinary refund and zero settlement must
refuse the unknown owner. The independently read wallet and Key totals still
account for both original holds before sending. After the one real owned
mock receive, an opaque test-only bridge binds that response to the same
claim's private actor. It invokes the existing observation transaction,
then the existing `RecoverBillingFinalization`, `CreditWalletRefundTx`,
`ApplyBillingTokenDeltaTx`, and `ApplyTaskUsageDeltaTx` accounting primitives.
No pricing or refund-allocation algorithm is reimplemented. The service
funding factory and `RecoverBillingSettlements` scheduler are NOT exercised.

The authored assertions require one HTTP request, one observation, one
settlement callback despite replay, a 36-unit actual amount, matching wallet
and finite-Key changes, one increment of user/channel usage, and exactly two
primary-request ledger entries and operation headers with net delta -36.
The separate canceled request retains its 100-unit hold. Unknown delivery,
failed network receive, and lost acknowledgment do not authorize resending
or refunding. The current finite happy-path fixture does not inject network
failure, a lost-ACK driver, process death or worker failover; those remain
separate pending cases.

The mock scope does not certify TokenAuth, any issuer, real provider authority,
a production network response or application-level recovery scheduling. It
authors, but has not run, a real local mock HTTP plus original PG accounting
chain. No DNS, port test, listener, SQL, benchmark or build was executed while
preparing this source.

## Remaining application integration

A future independent external integration harness must call the real
TokenAuth/limit and service funding registry on this same emitted request,
use the actual original session-to-claim issuance seam, and exercise
`RecoverBillingSettlements` rather than treating these lower model calls as
its equivalent. Production channel-owned terminal evidence still has no
exported scalar adapter. This change introduces no public product factory,
request route, opt-in deployment switch or production activation.
