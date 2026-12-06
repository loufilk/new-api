# Isolated Chat database-actor guard

This patch is **source only and not a production activation**. No database,
build, listener or test was run. The constructor is private to `model`, has no
startup caller, and does not authorize any upstream transmission. It is for a
separately reviewed bootstrap of a disposable PostgreSQL 18.6 instance. The
earlier `iwf_*` fixture, an environment flag, a passed unit test, and an ordinary
database connection are not bootstrap authority.

## Concrete boundary implemented

`newScopedChatClaimStoreForIsolatedWriter` accepts a lifecycle context, the
explicit non-transactional GORM handle and exact independently pinned cluster
system identifier, database OID, runtime LOGIN OID, private NOLOGIN owner OID,
generation and 32-byte incarnation nonce. It returns no store on a failed
initial transaction or uncertain commit. The constructor checks an actual
PostgreSQL session, not a client-supplied `application_name` or GUC.

Every Claim/Observe transaction must call the returned `checkTx` as its first
operation, before application row locks. It requires an actual `*sql.Tx`, checks
current role equals original `session_user`, restricted role properties, no
role memberships in either direction for runtime or owner, the exact
private function body/configuration, its EXECUTE ACL and owner, and the control
relation's owner and effective table/column privileges.
The fixed function then locks the generation row `FOR SHARE`, validates its
actual authenticated actor and expected generation/nonce, and returns the
actual server system identifier and database OID. The lock lasts until that
same outer ledger transaction finishes. A control transition must lock the
same row `FOR UPDATE`; a stale repeatable-read snapshot must fail instead of
accepting the changed row. Missing or inaccessible metadata fails closed.

The narrow SECURITY DEFINER function is needed because PostgreSQL row locking
requires UPDATE permission. Giving the runtime UPDATE on the fence table would
let it move its own fence. Instead the restricted owner owns the table and
function; runtime receives only schema USAGE and function EXECUTE. Runtime must
not own the database, schema, table, or function, inherit another role or obtain
any table permission through PUBLIC or a column grant. Table and column SELECT
are rejected, not merely writes: the nonce is not a runtime-readable table value.
MAINTAIN is also denied. Schema USAGE is required, CREATE is denied, and explicit
schema/function ACLs may name only owner/runtime with no runtime grant option.
Unexpected PUBLIC or third-party ACLs, missing values, or NULL privilege results
fail closed. The control table and all column ACLs may grant privileges only to
the control owner; a direct grant to a third role is rejected even if runtime
itself does not inherit it. Neither runtime nor control owner may be the database
owner, inherit another role or have another member role. This prevents a member
of runtime from inheriting private-schema access and using a separate table grant.

The definer's exact search path is `pg_catalog, pg_temp`, not only `pg_catalog`.
PostgreSQL otherwise implicitly searches the temporary schema first for data
types. The body qualifies `pg_catalog.oid` and `pg_catalog.text` explicitly.
The outer catalog check also qualifies every type, comparison operator and
function, including the argument types inside `to_regprocedure`, and the actual
guard call casts both arguments to catalog types. It does not trust or modify
the caller's session search path and does not add configuration round trips.

Initial observation and each guard query have a two-second client bound. The
function is executed in the caller's transaction and never commits it. The store
also retains a private `writerAlive` closure bound only to that issuer's lifetime.
Ledger validation, transaction completion and one-shot consumption must check
that closure; consuming a cancelled claim burns it before returning refusal.
Cancellation stops new checks and cancels a pending check. It cannot roll back a
committed claim, recall bytes already sent, revoke a database generation, or
prove old-node network exclusion. A failed check must abort its outer transaction.
GORM SQL logging is disabled for these private identity queries; server/pool
audit configuration is a separate operator concern.

## Required independently provisioned contract

This document is a schema contract, not an executable migration or an instruction
to change live roles. The owned bootstrap must create:

- Private schema `newapi_scoped_chat_control_v1`, owned by the restricted
  NOLOGIN role, no PUBLIC access and no runtime CREATE.
- Permanent, WAL-logged plain table `guard`, owned by that same role, with only a singleton record:
  `singleton boolean PRIMARY KEY CHECK (singleton)`, `login_oid oid NOT NULL`,
  `generation bigint NOT NULL CHECK (generation > 0)`, and
  `nonce text NOT NULL CHECK (nonce ~ '^[0-9a-f]{64}$')`. No RLS, application
  triggers, rewrite rules or table inheritance.
- Function `require_writer(bigint,text)` returning
  `TABLE(system_identifier text, database_oid oid, login_oid oid, generation bigint)`.
  Parameter names must be `p_generation` and `p_nonce`. It must be PL/pgSQL,
  VOLATILE, PARALLEL UNSAFE, SECURITY DEFINER, `SET search_path = pg_catalog, pg_temp`, with
  **exactly** `scopedChatWriterGuardBody` as `prosrc`. Bootstrap passes that source
  directly rather than independently maintaining a second copy. No PUBLIC or
  third-party EXECUTE grant, and no grant option for runtime.
- The owner must have permission to execute `pg_catalog.pg_control_system()`.
  It needs no SUPERUSER, LOGIN, CREATEROLE, CREATEDB, replication or BYPASSRLS.
  The runtime is a separate restricted LOGIN. Neither runtime nor owner may own
  this database, inherit another role or have member roles. Control table and
  column grants must name only the owner; schema/function grants may name only
  owner/runtime, without a runtime grant option. A trusted bootstrap DBA
  still has the inherent power to change policy; no app-side check can remove
  that power. Independent deployment/DDL freeze is an external prerequisite.
- `fsync=on`, `full_page_writes=on`, and effective `synchronous_commit=on` or
  `remote_apply`. This does not prove replica failover durability or backups.

The bootstrap must derive server/role OIDs from that actual isolated instance,
not copy them from production or trust expected strings as evidence. If its
catalog permissions are insufficient, reject rather than switch to a privileged
runtime role. Do not install or modify the contract automatically in NewAPI.
Server identifiers and OIDs can survive a physical clone, so the isolated
bootstrap must generate a fresh cryptographic 32-byte nonce for each incarnation
rather than copy an old or restored value. Source validation of a nonzero nonce
is not proof of that provisioning.

## Not proved by this guard

1. Full writer exclusion: ordinary legacy writes do not call this new gate.
   This does not revoke their ACLs, stop existing sessions/prepared transactions,
   prevent other SECURITY DEFINER bridges, or prevent a privileged owner from
   altering policy. Independent role/privilege review and a deployment change
   freeze remain required. Do not infer complete fencing from catalog checks.
2. No-egress isolation: the actual network boundary must exclude real providers,
   production PG/Redis and credentials for the lifetime of the isolated process.
   Neither a loopback listener nor this database actor check proves it.
3. Permission to send: only the separate original-owner claim's acknowledged
   commit can contribute to a one-use attempt; replay, ambiguous commit,
   caller-created digest or successful guard read must never grant one.
4. Legacy refund/Redis safety: original invalidations and writer drain must not
   be moved across transaction commit or suppressed to pass this gate. This
   patch does not change their ordering, background worker ownership or the
   migration/`NODE_TYPE`/master rules.
5. Cross-process terminal takeover: the current `Observe` accepts only its own
   in-memory committed claim; another process cannot manufacture that claim
   from a journal row. A cancelled issuer or rotated generation therefore leaves
   an unknown result for a separately qualified recovery writer. Read-only
   diagnostics are not recovery authority. There is no permissive generation
   fallback, fresh dispatch, automatic refund or new takeover endpoint here.
6. Send-time epoch fencing: the database shared lock ends when the claim's
   transaction commits. A generation change after that commit is not detected
   by `writerAlive` alone; that closure observes only local cancellation. A
   separate, reviewed issuer-drain/egress contract is still required. Successful
   local claim consumption must not be described as proof of current database
   generation or exclusion of already-running network work.

## Existing startup and cache paths checked

These are source observations, not an assertion that any old role was withdrawn:

- `main.go` still initializes SQL/authz/options and combined worker ownership.
  Master initialization bumps the authorization sync revision after `authz.Init`.
  `model/main.go` retains the existing migration/master and managed-serve gates.
  This new guard does not move migrations or make slave mean read-only.
- `process_role_policy.go` still rejects separate `gateway`, `admin`, and `worker`
  roles. Local lifecycle and shared durable workers remain attached to combined
  instances; legacy master duties remain described separately. Capability bits
  are not deployment-exclusion proof.
- `model/token_cache.go` and `applyLockedTokenQuotaDeltaTx` in `model/token.go`
  deliberately fence and invalidate a token cache **before** its SQL mutation.
  A rollback leaves a cold cache. Current unexpired Redis errors retain the
  existing log-and-proceed policy, while a consumed transaction deadline aborts.
  This patch neither weakens that policy nor represents it as fail-closed Redis.
- `model/billing_finalization_cache.go` invalidates derived user quota **after**
  the transaction returns, including an uncertain COMMIT, using its independent
  bounded context. It is best-effort, not a durable retry queue. Those failures
  cannot reopen finalization. The new guard does not use Redis as commit proof.
- `model/billing_lane_funding_v1.go` remains a SQL-only lab primitive that refuses
  a Redis-enabled process and expressly requires a future durable post-commit
  cache/version adapter. It must not bypass that refusal merely because this
  ordinary-Chat actor guard succeeded.

## Deferred real regression

After full candidate source integration and the owner's save-before-test gate,
the dedicated real PG18.6/Redis8.8.0 harness must cover wrong cluster/database,
swapped LOGIN and SET ROLE, missing/mutable/PUBLIC policy, runtime and PUBLIC
table SELECT or single-column SELECT grants, unexpected schema ACL/grant-option,
owner/runtime memberships in either direction, third-role table/column grants,
database ownership, nonpermanent policy tables, function-body changes,
exact definer search path and type resolution with preexisting temporary types,
outer-check independence from session search path,
bad durability, changed generation and nonce, a cutover waiting on a claim's
shared lock, stale repeatable-read, cancellation, unknown commit and zero or
revoked constructor. Include cancellation between the guard and COMMIT, after
COMMIT but before Consume, and after send; none permits replay, refund or
reinterpretation of unknown results. It must separately prove the actual old
writer and upstream drain; a successful guard alone cannot satisfy that acceptance.

Source regressions in this patch cover fail-closed argument handling, identity
redaction and assertions over the fixed SQL contract. They were not run and do
not replace the above database regressions. This side patch depends on the
separately reviewed `ScopedChatClaimStore` ledger definitions; it is not a
standalone build or a production-facing factory/startup activation.

Primary references:
[PostgreSQL session and privilege functions](https://www.postgresql.org/docs/18/functions-info.html),
[row locks](https://www.postgresql.org/docs/18/explicit-locking.html),
[search path and temporary types](https://www.postgresql.org/docs/18/runtime-config-client.html#GUC-SEARCH-PATH),
[safe SECURITY DEFINER functions](https://www.postgresql.org/docs/18/sql-createfunction.html#SQL-CREATEFUNCTION-SECURITY),
[operator name resolution](https://www.postgresql.org/docs/18/typeconv-oper.html).
