# Isolated same-request external gateway accounting rehearsal (source only)

This is an **unrun** test-only path. It complements, but does not replace,
the [model fixture](../../model/scoped_chat_original_pg_fixture_status.md)
and the [auth-only fixture](SCOPED-AUTH.md). It uses an in-process Gin
handler on the exact synthetic Chat route (no ingress listener), the real
`RequestId`, `TokenAuth` and enabled memory `ModelRequestRateLimit`, and
the tagged original-PG model bridge for a private one-time model fixture.
It does not call `Distribute`, model-limit selection, production gateways,
ordinary relay/billing-session issuance, Redis or the generic channel
transport. Only the bridge's fixed loopback TLS mock accepts an outbound call;
it cannot use a real model provider. The inner mock is one explicit mock
`HTTP` request with authenticated fixture-local TLS, not a real provider
usage certificate. Browser/workload/production behavior is not covered.

## Isolated installer prerequisite

Only after the saved-before-test checkpoint is approved, use a fresh,
exclusive, no-egress PG **18.6** instance bound to literal 127.0.0.1 at a
dedicated nonprivileged port. No production, restored tables, customer data,
real bearer, Redis, generic migrations, or privileged runtime credentials.
The existing trusted original base installer is a prerequisite; **the base
is described by a schema contract, not a complete executable bootstrap in
this tree**. In particular, the source for the exact guard is
[`scopedChatWriterGuardBody`](../../model/scoped_chat_claim_isolation.go)
and the independently reviewed
[private NOLOGIN owner/guard role and ACL contract](../../ops/upgrade/scoped-chat-writer-guard-20261206.md).
It must create the original permanent tables below, constraints and
sequences from this exact reviewed source, and independently pin actual
server system ID, database/Login/control-owner OIDs and generation to a
fresh nonce. No automatic GORM or product startup in the rehearsal.

| Trusted original base objects | Authoritative source / exact role |
| --- | --- |
| `public.users`, `tokens`, `channels`, `options` | [User](../../model/user.go), [Token](../../model/token.go), [Channel](../../model/channel.go), [Option](../../model/option.go); original full PostgreSQL definitions, including Key revision, user auth/cache revisions, quotas, soft deletion and serial sequences. Runtime SELECT the four tables, INSERT the fixed empty-fixture rows, UPDATE users/tokens/channels for original wallet and usage writers. |
| `public.billing_finalizations`, `balance_ledger`, `balance_ledger_operations`, `scoped_chat_dispatches_v1` | [BillingFinalization](../../model/billing_finalization.go), [Ledger models](../../model/balance_ledger.go), [exact scoped DDL](../../model/scoped_chat_dispatch_schema.sql). Original unique request/operation/attempt keys. Runtime SELECT/INSERT those tables, UPDATE only where needed by row locking and original owner/observation writes; no DELETE, TRUNCATE, roles, DDL or unguarded external writers. Row locks on otherwise append-only tables use PostgreSQL UPDATE privilege; independently minimize it to only a column when the source never updates rows. |
| `public.bonus_source_accounts`, `bonus_source_lots`, `bonus_source_states` | [Bonus source contracts](../../model/bonus_source.go). Even paid-only DebitQuota needs empty source data and inserts its cutover account record. Runtime SELECT these tables, INSERT the synthetic account and satisfy any exact row-lock privileges. No fabricated quota/account view. Other bonus-only mutations are not part of this test. |
| `public.scoped_chat_original_qa_manifest` | [Original PG fixture contract](../../model/scoped_chat_original_pg_fixture_status.md). One exact `newapi_scoped_original_owner_v1`/`empty_fixture` row, trusted independent owner, runtime read-only. |
| `newapi_scoped_chat_control_v1.guard` and `require_writer(bigint,text)` | Exact writer guard source above, owner NOLOGIN and independent of the database owner and runtime; runtime schema USAGE and function EXECUTE only, no table or column privileges. Run the original preflight, do not emulate the guard in the external harness. |

After independent original base installation, review and apply only
[`scoped_external_gateway_install_extension.sql`](scoped_external_gateway_install_extension.sql)
as the separate restricted installer/DB owner, with no other DB sessions
and the original grant separation. It provides the one additional **empty**
`public.user_call_interceptions` table sourced from
[`model.UserCallInterception`](../../model/user_call_interception.go)
with runtime SELECT only. It neither installs the base nor inserts options.
The model's guarded `Prepare` expects all `options` empty and inserts known
`GroupConfigVersion=1` and `GroupRatio={"default":1,"newapi-loopback-isolated":1}`;
the test loads them via `InitOptionMapStrict` rather than forging Gin values.

When the independent installer is unavailable, the rehearsal remains
blocked; do not bypass preflight, substitute a generic schema or reuse the
model fixture's mutated database. This source adds neither an installer
credential nor a new DB- or provider-target override.

## Intended future execution

Provision `TEST_SCOPED_CHAT_RUNTIME_DSN` only from that disposable instance,
using the exact dedicated restricted role, target names and local DSN syntax
of the original fixture. Inject unpublished
`TEST_SCOPED_CHAT_PG_SYSTEM_ID`, `TEST_SCOPED_CHAT_PG_DATABASE_OID`,
`TEST_SCOPED_CHAT_PG_LOGIN_OID`, `TEST_SCOPED_CHAT_PG_CONTROL_OWNER_OID`,
`TEST_SCOPED_CHAT_PG_GENERATION`, `TEST_SCOPED_CHAT_PG_FENCE_NONCE` from its
independent installer. The wrapper forwards only these, the DSN and the
two explicit test opt-ins to its child. Existing billing account admission
and shadow-projection experiment opt-ins do not propagate. It does not start
an app, discover server credentials or accept an alternative target.

```sh
TEST_SCOPED_CHAT_ORIGINAL_PG=owned-disposable-original-owner-no-egress \
TEST_SCOPED_CHAT_EXTERNAL_E2E=same-request-original-wallet-isolated-pg18.6 \
go test -tags scoped_chat_original_pg_qa ./e2e/billingrecovery \
  -run '^TestScopedChatOriginalPGFreshHold$' -count=1 -parallel=1 -timeout=60s
```

Specify that exact package and selector; the separate model fixture uses the
same exact test name and a separate clean database. The external test uses
the fixed fixture only once and leaves the disposable DB evidence. Recreate
the isolated DB rather than bypass its strict empty-state gate.
The wrapper bounds and redacts child output, reporting only a fixed failing
stage name on failure. It never echoes the DSN, generated synthetic credential,
post body, certificate, outbound body or driver diagnostics. When the child
exits zero and its complete bounded capture contains exactly one full,
newline-terminated `scoped_chat_external_e2e_verified` line, the wrapper emits
one distinct newline-terminated `scoped_chat_external_e2e_wrapper_verified_v1`
line. A skip, nonzero exit, duplicate/missing child marker, unterminated output,
or capture overflow does not produce this outer proof. Consumers must require
the enclosing test binary's zero exit and exactly one complete outer marker
line. An exit code, generic Go `PASS`, or presence of an inner marker is not
enough. Capture the prebuilt test binary's output directly; plain `go test`
normally suppresses successful test output.

## Assertions, not achieved results

- Missing bearer → 401, wrong source IP → 403, no model handler admission or
  accounting; the exact preseeded finite Key enters once. A fresh request
  with the same bearer is rate-limited → 429. The normal request ID is checked
  across HTTP headers, Gin, bridge context, original owner, journal and
  ledger; rejected IDs differ and create no records. No routing state is
  auto-injected into production middleware.
- Fixed paid wallet and finite Key each start at 1000, then reserve 100. The
  original lifecycle and one owned mock response produce 47 input + 12
  output tokens and a 36-quota original pending settlement. The worker call
  waits for the naturally persisted `next_retry_at`; no fake clock or test
  SQL moves it or writes a terminal receipt.
- The actual registered host + ChuanAPI wallet funding factories and
  `service.RecoverBillingSettlements` must select one owner and settle it. A
  separate pinned physical connection of the **same restricted runtime role**
  verifies identity, DB, active clients and READ ONLY REPEATABLE READ, then
  correlates exact journal/quote wire hash, original hold and the matching
  paid debit/refund operation headers and ledger entries for the request.
  It is not a separately ACL-qualified reader role and never calls the
  locking writer guard inside its read-only transaction.
- Expected after recovery: original wallet/Key available 964, finite Key
  used 36, user/channel usage 36, user request count 1, debit −100 and
  refund +64, two matching operations/details, net −36, one owner and one
  journal, no pending retry. A second service pass must process zero,
  preserve the snapshot exactly, and leave the mock call count at one.
  This is terminal idempotence, not process death or concurrent crash recovery.

No compilation, automated test, SQL, migration, listener or real provider
request was executed while preparing these files. The ingress return value
is a local QA assertion, not a new public Chat response or activation.
