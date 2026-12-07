# Ordinary writer epoch: isolated CLOSED control installation

This is a real, bounded installation source for an **explicitly closed**
PostgreSQL 18.6 control fixture, not a qualifying writer handoff. Its CHECK
forces `phase='closed'` for every row. This SQL installer contains no phase promotion,
membership/policy edit, sender, call or production rollout. It cannot provide a
selected request proof or permission to run with mixed writers.

The embedded PL/pgSQL body matches the model's epoch guard byte for byte.
Body SHA-256: `8d196a19630c048a1b0c8dbf5bc46d89a2906e9ce2110d2f5f25b9427ed03e2f`.

The retired-login check binds the namespace join, `public` namespace and the
original relation kinds inside one `CASE` condition before calling PostgreSQL's
table and column privilege functions. The original JOIN and WHERE remain, and
the complete condition keeps those functions inside the selected scope without
materializing that relation set. Every transaction reads the current relations
and evaluates the same native privilege masks; no ACL result is cached.
The runtime integration raises the bounded public-relation count to 4,096
because the complete application schema has 1,021 relations (194 tables, 682
indexes, 145 sequences). Retired-role privilege checks inspect every public
relation after that bound check. The closed seal is unchanged. See
[the runtime integration](billing-account-admission-runtime-v1.md) for actual
request selection, supported origins, offline cutover and focused verification.

## Prepare the separately owned fixture

1. Follow the existing [empty account admission policy runbook](billing-account-admission-install-v1.md)
   on a **new disposable, no-egress Dot PostgreSQL 18.6** only; confirm its
   actual host process, namespace, data directory, literal loopback port, PIN
   system identifier and newly created fixture ID using the independent owner
   receipt. Do not connect to production, an existing/shared cluster, a
   customer's copy, a proxy/forwarded port, or use an inherited DSN. Require
   fixed release/image SHA, durable settings and no other sessions/DDL writers.
2. During the policy installer phase keep its exact single temporary edge
   (installer may SET the NOLOGIN policy role). After policy installation but
   *before final sealing*, the verified bootstrap operator revokes the policy
   role's temporary public CREATE and retains that SET-only edge solely to
   witness the empty policy table. Create a fourth independent
   `newapi_aa_epoch_<id>` role as NOLOGIN, NOINHERIT, NOSUPERUSER,
   NOCREATEROLE, NOCREATEDB, NOBYPASSRLS and NOREPLICATION. It is neither a
   public schema nor database owner and does not have DB CONNECT/CREATE/TEMP.
   Grant it EXECUTE only on the exact `pg_catalog.pg_control_system()` needed
   by the guarded definer, with no grant option or membership except the
   installer's one temporary SET TRUE, INHERIT FALSE, ADMIN FALSE edge.
   Keep the installer role's separate temporary EXECUTE permission for its
   preflight until this second installer completes. No granting either owner
   role to runtime. No PUBLIC write or EXECUTE grants.
3. Supply candidate artifact SHA-256 and a canonical sorted JSON array of the
   separately audited prior login OIDs, 1–16 distinct positive IDs, no spaces
   or leading zeros. This Closed-only rehearsal uses retired **synthetic**
   roles. A roster with a missing/borrowed/disconnected-but-still-authorized
   login is not acceptable, and no web/client/CLI flag can prove completeness
   or grant authority. No private name/key/password may appear in evidence.
   The bootstrap operator must independently exclude any writer identity
   outside the pinned fixture and preserve the reviewed receipt.
4. Before running anything, confirm both target SQL files and exact diff SHA
   are present in the candidate source, independently review the control
   body's source and ACL, then checkpoint/push the full exact development
   candidate as required. Do not run the installer if only this ops patch or
   only the model guard is present. For the byte-for-byte check, compare the
   raw-string bytes of the named Go constant with the bytes between the SQL
   installer's `$epochbody$` delimiters. Do not let an editor alter whitespace.
   Keep the leading and trailing linefeeds in both files. Both must have the
   body digest printed above. This is static source concordance, not testing.

## Install, seal, and observe definite refusal

Use restricted per-role fixture passfiles and an independently pinned psql
executable. No service or upstream processes are needed; these commands are a
future isolated acceptance procedure, **not an instruction to start now**.

```sh
env -i PATH=/usr/bin:/bin PGPASSFILE="$INSTALLER_PASSFILE" PGCONNECT_TIMEOUT=3 PGSSLMODE=disable \
  "$PINNED_PSQL" -X -w -h 127.0.0.1 -p "$FIXTURE_PORT" -d "newapi_aa_$FIXTURE_ID" \
  -U "newapi_aa_install_$FIXTURE_ID" \
  -v admission_fixture_id="$FIXTURE_ID" -v admission_fixture_port="$FIXTURE_PORT" \
  -v admission_system_identifier="$SYSTEM_IDENTIFIER" \
  -v admission_candidate_sha256="$CANDIDATE_SHA256" -v admission_retired_login_ids="$RETIRED_LOGIN_IDS" \
  -f ops/upgrade/billing-account-admission-writer-epoch-install-v1.sql
```

All physical identity and role/empty-base checks must pass **before persistent
DDL**. The only writes are the new closed control namespace/table/function,
their own ACLs and one immutable-in-state generation=1 row. Table and function
owner is the distinct NOLOGIN role. Runtime receives schema USAGE and function
EXECUTE only, not the table, role assumption, migration or policy permissions.
SQL makes no role/financial ACL modifications. Existing quiet original money
tables and the independent policy table are locked for the empty witness; no
history is touched or removed. Pre-existing controls refuse, not adopt/reset.

Afterward, disconnect installer. The independently authorized bootstrap
operator must confirm exact live role OIDs and both temporary SET-only edges,
revoke both edges and the installer’s temporary control-system EXECUTE,
alter only the isolated installer role to NOLOGIN, verify termination and
revocation of temporary privileges, then close bootstrap. Runtime cannot
pretend to be another identity. The epoch control role must retain only its
approved contained object ownership and narrow control-system EXECUTE.

```sh
env -i PATH=/usr/bin:/bin PGPASSFILE="$RUNTIME_PASSFILE" PGCONNECT_TIMEOUT=3 PGSSLMODE=disable \
  "$PINNED_PSQL" -X -w -h 127.0.0.1 -p "$FIXTURE_PORT" -d "newapi_aa_$FIXTURE_ID" \
  -U "newapi_aa_runtime_$FIXTURE_ID" \
  -v admission_fixture_id="$FIXTURE_ID" -v admission_fixture_port="$FIXTURE_PORT" \
  -v admission_candidate_sha256="$CANDIDATE_SHA256" -v admission_retired_login_ids="$RETIRED_LOGIN_IDS" \
  -f ops/upgrade/billing-account-admission-writer-epoch-verify-v1.sql
```

Use literal loopback and actual process ownership; `sslmode=disable` in this
isolated example is not a remote TLS recommendation. The runtime verifier
does not change search_path or roles. It verifies independent sealing, ACLs,
the pinned body and closed CHECK before attempting the real definer. Its
savepoint encloses a READ WRITE transaction to exercise the real narrow
row-lock path. It accepts exactly SQLSTATE 42501 and
`ordinary_admission_epoch_denied`, not an undefined function, broken body,
wrong permission or read-only exception. It rolls back with empty policy.
A refused role check is still not proof of retired-path coverage; the closed
branch intentionally denies before the positive active writer predicates.
The installer independently observes the closed singleton contents under
the control owner before commit; runtime must not be granted read access to
that row simply to report it.

## Remaining gate is separate and must not be bypassed

- Preserve the closed constraint. Do not drop it, edit the body, reuse an old
  writer's credentials or add an ambient feature switch. A future qualifying
  migration needs an independently reviewed, real all-writer inventory and
  process/role/egress retirement authority. Prove all async and hidden workers
  stopped, no old live or prepared transactions, actual credential reconnect
  and spend attempts rejected, old pools physically disjoint, no same-role
  older binary, and future age/approval tied to the exact epoch.
- Any intentionally scoped real request issuer must bind verified user/Key and
  the exact logical request, use closed changes to immutable roster/nonmember
  declarations, and require the epoch lock in the original before-claim
  transaction. Old queues, WebSockets and separate provider calls can outlive
  a PostgreSQL lock. Close and drain them before promotion or demotion; keep
  authorized settlement/recovery with original durable owner. No absence,
  table/install witness or old reused epoch is a default fallthrough.
- Before real acceptance run the negative tests: occupied/mis-identified
  fixture, wrong installer/temporary membership, pre-existing/injected
  object, unsafe default ACL, unsealed installer, body mismatch and SQLSTATE
  other than the expected deliberate refusal. Verify original tables untouched,
  no eligible policy and no dispatch. A completely separate authorized
  experiment must prove actual positive epoch/guard lock, role retirement,
  safe rollback and full request-ID reconciliation against a mock upstream.
  These files deliberately cannot perform that experiment themselves.
