# Account admission runtime v1

The optional runtime connects the ordinary `NewBillingSession` wallet path to
the durable account reservation policy. Empty
`BILLING_ACCOUNT_ADMISSION_CONFIG_JSON` permits startup only when the database
has no installed writer-epoch schema and no enabled policy; unverifiable policy
visibility or shape refuses startup. Once the epoch is installed, all serving
roles (gateway, admin, worker and all-in-one) require its manifest, including
the preparation phase with all policies disabled. An enabled account reserves
input plus its explicit output limit and shares both limits across all its Keys:
`max_pending` counts nonterminal owners and `max_reserved_quota` sums their held
quota. Settled/refunded owners release capacity; unknown delivery and review
owners retain it. No slot expires independently of its financial owner.

## Supported request path

Enabled accounts use authenticated native OpenAI Chat (`POST
/v1/chat/completions`) with `wallet_only`, a bounded plain-text JSON body, an
explicit positive `max_tokens` or `max_completion_tokens`, direct model identity,
and no enabled request plugin. The original body and negative plugin plan are
fixed before distribution or estimation. Channel prompt/header/parameter
rewrites, proxy transport, unverified TLS, provider plugins and other protocols
are rejected. Streams must carry usage. Read-only model discovery and the
existing billing-introspection GET routes remain available.

The channel BaseURL must exactly match a startup origin. Ordinary HTTPS
OpenAI-compatible origins are supported. HTTP origins must be explicitly listed
literal loopback addresses; `http://localhost` and remote HTTP are rejected.
Origins have no path, trailing slash, query, fragment, credentials or wildcard.
The actual URL must remain the initial session's origin followed by
`/v1/chat/completions`. The owned HTTP/1 transport verifies TLS, has no proxy,
does not follow redirects, and does not retain body replay or idempotency
headers. Each fresh session authorizes one upstream attempt. Transport failure
keeps the existing unsent/unknown-delivery settlement distinction.

The final sender reads and freezes the actual `Body` before the budget check;
an unrelated `GetBody` cannot substitute a safe payload. Both the original
semantic body and the final positive hold are checked before dispatch.

The first hold already covers the larger of the original body and the native
canonical body, including stream usage options, as well as the token estimate.
Normal native serialization therefore needs no second wallet debit. Final
inspection still measures the actual body and executes the durable reservation
check when no increase is needed. Unexpected growth must obtain more quota;
stale policy or writer generation refuses the send even with sufficient funds.
Budget prediction leaves the original request and fallback token usage intact.

Under the original user's financial lock, the selected reader checks the whole
bounded `max_pending + 1` owner set in one PostgreSQL aggregate. Every row keeps
the source/state, byte-length, exact Go whitespace and amount checks; duplicate
IDs and the current owner's complete identity are checked before count/quota
limits. NULL and differently cased terminal states remain visible and fail
closed. A malformed row anywhere in the bounded set takes precedence over a
limit refusal; missing exact current-owner evidence, including beyond that
bounded set, also yields unavailable. The selected zero-growth/replay path
performs one fresh qualified policy observation at its final check; it invokes no funding callback between
locking the original user and that observation. Positive changes retain both
the pre-callback enrollment check and post-callback qualification.

After the checked native sender receives an HTTP response, the private billing
session records a diagnostic witness. Consume logs expose its value copy under
`other.admin_info.account_admission`: `version`, `policy_revision`,
`writer_generation`, `upstream_origin`, and `response_received: true`. The
generation comes from the final epoch check and the origin from the frozen
session. A prehold, output-reservation marker, copied request metadata or
request-supplied header cannot produce this record. It is audit evidence and
never grants admission, replay or settlement authority; an HTTP response alone
does not establish successful usage or a committed charge.

## Startup manifest and database ownership

Configure the manifest after the database and options have initialized, before
opening ingress. All fields below are required, and the manifest can be
successfully installed only once per process:

```json
{
  "version": "ordinary-wallet-v1",
  "system_identifier": "INDEPENDENTLY_OBSERVED_PG_SYSTEM_IDENTIFIER",
  "database_oid": 10001,
  "login_oid": 10002,
  "owner_oid": 10003,
  "generation": 1,
  "candidate_sha256": "SHA256_OF_REVIEWED_EXECUTABLE",
  "retired_login_oids": [10004],
  "allowed_upstream_origins": ["https://api.openai.com"]
}
```

The example placeholders must be replaced by observed values. The candidate
digest is exactly 64 lowercase hexadecimal digits and must match the running
executable itself. Startup hashes `/proc/self/exe` on Linux, which identifies
the process's executable even after its filesystem pathname is replaced. A
container manifest digest is not an executable digest. The retired roster contains
1–16 distinct increasing role OIDs. At most 16 canonical origins are accepted.
No HTTP field or admin option adds an origin or modifies the epoch.

The runtime validates the existing five-column policy table and exact epoch
guard source/catalog. It requires PostgreSQL **18.6** with durable settings and
no prepared transactions. The runtime login has ordinary financial-table DML
and sequence permissions, policy SELECT, control-schema USAGE and guard
EXECUTE. It is not a database/table/control owner, has no superuser or role
membership, public CREATE or database TEMP privilege. The independent NOLOGIN
control owner owns the epoch table and function; the runtime cannot read or
write the epoch table. The policy owner is separate and NOLOGIN.

The bounded catalog guard permits at most 4,096 public relations, including
indexes and sequences. The complete application upgrade fixture contains 1,023
objects before admission is installed; the previous 512 limit rejected that
schema. Retired-role privilege checks inspect the entire catalog after this
bound check, with no truncated privilege scan.

Startup does no DDL, creates no login, retires no writer and changes no policy.
The earlier closed installer remains closed. Use the owned integration fixture
helper for rehearsal; a live installation needs the separately reviewed
offline migration and role handoff for that database.

## Optional query-plan reuse for direct PostgreSQL

An operator-qualified direct PostgreSQL deployment may opt in at process
startup:

```sh
BILLING_ACCOUNT_ADMISSION_QUERY_MODE=pgx-cache-v1
```

Set this together with the existing admission manifest on the serving roles.
The empty default preserves simple protocol. Unknown values, a missing
manifest, a non-PostgreSQL primary database, or a disabled pgx statement cache
refuse activation. The main pool keeps its simple-protocol default and GORM
`PrepareStmt` remains off. A fixed connection hook checks the default mode and
positive statement-cache capacity on each future physical connection. Startup
also runs a protocol-prepared canary twice on one actual native connection and
checks that session's `pg_prepared_statements` before publishing the mode.
Successful initialization emits
`billing_account_admission_query_mode=pgx-cache-v1`.

Only six fixed native reads use pgx's per-query `CacheStatement` mode: the
combined policy/outstanding aggregate, qualified policy, native session,
empty-bonus proof, epoch catalog and epoch guard call. Every invocation binds
the original parameters and executes the complete SQL in its original native
transaction. The current policy, privileges, generation and financial rows are
still read each time. No query result becomes reusable authorization, and
settling already-measured work does not gain a new current-epoch requirement.
This uses protocol-prepared statements; the existing
`max_prepared_transactions=0` requirement for two-phase transactions is unchanged.

The opt-in assumes the operator has verified a direct PostgreSQL connection.
A successful canary cannot establish a proxy's behavior when it later changes
backends. Keep the default for unverified connection proxies. PostgreSQL may
choose custom or generic plans under its normal `auto` policy; the option does
not force a planner setting. See the [PostgreSQL PREPARE documentation](https://www.postgresql.org/docs/18/sql-prepare.html)
and [PgBouncer feature matrix](https://www.pgbouncer.org/features.html) for the
different session and protocol contracts.

The isolated acceptance harness selects this deployment mode with
`QA_ACCOUNT_ADMISSION_QUERY_MODE=pgx-cache-v1`. It records each actual process's
environment, executable and successful startup log segment, and requires the
same mode in the independent two-Key admission challenge and final qualifier.
Warm-connection freshness tests and sustained application load establish the
behavior and benefit of a particular candidate; the opt-in alone is not a
capacity result.

## Cutover and recovery

Close ingress, drain or terminate the old gateway processes, and revoke their
write/login/connect authority before qualifying a new epoch. Preserve all
nonterminal financial owners and reconcile them. The SQL guard rechecks the
complete operator-supplied retired roster; it does not discover unknown old
credentials or stop an external process.

Every reservation, including a zero-increase readback, locks and revalidates the
immutable epoch. Under the original financial-user row lock it also re-reads
enrollment and policy revision. A stale absent-policy observation cannot invoke
an unguarded ordinary durable reservation after enrollment. Policy changes use
the financial-user lock, exact prior revision, and a strictly increasing new
revision; never delete/reinsert a policy to reset its history.

Immediately before HTTP, the runtime checks the exact held receipt and policy,
then keeps an epoch `FOR SHARE` lock until `Do` returns response headers or
fails. It does not hold the hot financial-user row across network I/O. A
healthy competing epoch update waits for that attempt. Client cancellation
does not release the database lock ahead of the HTTP transport returning.
Terminal settlement/refund of already-owned work remains possible after an
epoch changes.

A database/backend failure can release a SQL lock independently of an external
network operation. Automatic failover across that boundary still requires an
external egress fence or witnessed process termination. The supported cutover
procedure therefore remains a controlled stop/drain and credential handoff.

## Focused verification

Run the opt-in PG/HTTP regression alone in a fresh owned PG18.6 namespace. Its
bootstrap connection is used only to create a randomly named disposable
database and independent roles. Financial requests use the restricted login.
The upstream is an ordinary configured literal loopback HTTP origin through
the same sender as the application, without a test transport override.

```sh
ACCOUNT_ADMISSION_FIXTURE_OWNED=1 \
TEST_ACCOUNT_ADMISSION_POSTGRES_DSN='postgres://BOOTSTRAP@127.0.0.1:PORT/postgres?sslmode=disable' \
go test ./relay/channel -run '^TestBillingAccountAdmissionRuntimePGHTTP$' \
  -count=1 -v -timeout=3m
```

The regression checks restricted-role startup refusal, real ordinary session
creation and one send, duplicate-owner refusal, two-Key contention without
refused-write residue, initial native budget refusal, stream serialization
without another debit, unexpected actual quota-cap growth refusal, actual-body/replay-reader
mismatch, immutable initial origin, unsupported ingress/funding, frozen plugin
planning, refunds releasing capacity, stale policy with zero growth, healthy
epoch-lock exclusion and stale-generation send refusal. It also rejects a
manifest/epoch pair naming a different executable and reads back the actual
PG consume log's dispatch trace after sending. The separate model
tests reject ambiguous manifests, malformed origins and unqualified roots.

The authentication-bound entry follows OWASP ASVS 5.0.0's trusted server-side
authorization principles and the Authentication and Session Management Cheat
Sheets: identities come from successful authentication, request-local evidence
is bound to that context, replay does not issue fresh dispatch authority, and
fixed errors do not expose credentials or raw configuration. References:
<https://asvs.owasp.org/>,
<https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html>,
<https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html>.
