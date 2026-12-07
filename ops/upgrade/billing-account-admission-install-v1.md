# Ordinary account admission policy installer v1 (isolated PostgreSQL 18.6 only)

**This installs an empty policy schema, not an admission rollout.** It is not a
release command, a production migration, or part of AutoMigrate/main startup.
In particular it does not install a selected-route issuer, change any existing
account, arm the sealed native Chat fixture, or qualify all writers. No approval
for live traffic can be inferred from a schema witness. The files were authored
against the exact private source at `67a3913cf83e8f85095158fbf0cd937e699af29e`.
The SQL was not executed when authored.

## 1. Prepare and independently attest a fresh fixture

- Run only on the owned Dot cloud, on a new no-egress PG18.6 cluster created for
  this exact rehearsal. Verify process, namespace and data-directory custody.
  No production, copies of live customer data, reuse/adoption, proxy, DNS,
  inherited connection settings or sealed Chat subprocess. Pin the PG binary
  and save its independently observed system identifier and literal loopback
  port from the postmaster the operator started. A local port can be forwarded:
  SQL scope checks do not replace the independent host receipt.
- Draw a fresh lowercase 32-hex-digit ID. Use database `newapi_aa_<id>` and an
  exact PostgreSQL database comment `newapi-admission-isolated-v1:<id>`. Use three
  distinct cluster roles, each NOINHERIT, NOSUPERUSER, NOCREATEDB, NOCREATEROLE,
  NOBYPASSRLS and NOREPLICATION:
  1. `newapi_aa_install_<id>`: temporary LOGIN and DB/base-table owner; grant
     EXECUTE on `pg_catalog.pg_control_system()` only for the installation PIN.
  2. `newapi_aa_policy_<id>`: always NOLOGIN, no DB CONNECT/CREATE/TEMP and never
     the owner of the database or public schema. For the explicit handoff only,
     grant public USAGE and temporary public CREATE, and grant exactly one
     membership to the installer with SET TRUE, INHERIT FALSE, ADMIN FALSE.
     Bootstrap must verify PG recorded exactly those effective options.
  3. `newapi_aa_runtime_<id>`: the nonowner LOGIN with DB CONNECT and public
     USAGE, no public CREATE, no DB CREATE/TEMP and no membership in either
     direction. Give only separately reviewed base gateway permissions and
     never administrative, policy mutation or control-system privileges.
- Deny PUBLIC grants on the fixture DB and public schema; do not blanket-change
  another DB or role. In this exact fresh fixture database, independently read
  back the function ACL and revoke PUBLIC EXECUTE on
  `pg_catalog.pg_control_system()` before the temporary installer grant. A
  PUBLIC grant would otherwise leave both logins with effective EXECUTE after
  the installer's direct grant is revoked. Seal by revoking that direct
  grant, then verify that neither login has effective EXECUTE. This bootstrap
  step is scoped to the pinned owned fixture database and is not a cluster-wide
  or production permission change. The policy owner's DB CONNECT/CREATE/TEMP
  and runtime's
  limits are bootstrapping prerequisites, not changes this installer performs.
  Do not grant extra privileges to satisfy a failed guard. Test identities and
  credentials stay within the isolated owned environment.
- Prepare **empty**, ordinary permanent `public.users`, `tokens`,
  `billing_finalizations`, `balance_ledger_operations` and `balance_ledger`
  from the pinned application's reviewed PostgreSQL schema using the dedicated
  base-fixture provisioning procedure. Ordinary moneyport callbacks additionally
  need the matching bonus/source tables; installation of the empty policy
  does not provision other NEWAPI base tables or replace that procedure. No
  application, recovery worker or other DDL client may be started yet. Save the
  empty base and table OIDs. The installer refuses existing admission objects,
  RLS, inheritance and nonempty financial relations. Do not cleanse data or
  drop unknown objects to make a run pass.

## 2. Install, seal, then verify as the actual runtime

Use a separately reviewed CLI invocation with exact toolchain and explicit
fixture credentials. The example variables are supplied by the independent
receipt rather than guessed or learned from the target session. Store
passwords in restricted fixture passfiles, omit them from command output and
evidence, and close each login before the next phase. Run from the candidate
checkout only after the required source checkpoint and approved test start.

```sh
env -i PATH=/usr/bin:/bin PGPASSFILE="$INSTALLER_PASSFILE" PGCONNECT_TIMEOUT=3 PGSSLMODE=disable \
  "$PINNED_PSQL" -X -w -h 127.0.0.1 -p "$FIXTURE_PORT" -d "newapi_aa_$FIXTURE_ID" \
  -U "newapi_aa_install_$FIXTURE_ID" \
  -v admission_fixture_id="$FIXTURE_ID" -v admission_fixture_port="$FIXTURE_PORT" \
  -v admission_system_identifier="$SYSTEM_IDENTIFIER" \
  -f ops/upgrade/billing-account-admission-install-v1.sql
```

The fresh offline PG instance and loopback boundary are the reason for
`sslmode=disable` in this example. This is not a remote or production TLS
recommendation. The installer checks identity, durable settings, ACL scope and
emptiness before DDL. It creates one empty five-column table and one exact
partial `user_id` index on the original receipt table in a single bounded
transaction. It does not create or alter a role, delete or seed a row, change
existing financial grants, alter the historical receipt table's columns, or
install any database function or trigger. Its new table ends owned by the
distinct NOLOGIN policy role, not the installer.

**Sealing is a separate bootstrap operation on the same pinned fixture.** Close
and verify absence of the installer connection. Remove its one membership in
the policy role, revoke the policy role's temporary CREATE on public, revoke
the installer's temporary control-system EXECUTE, change the installer to
NOLOGIN, and close bootstrap. Verify before proceeding; do not leave bootstrap
or installer credentials in the runtime environment. Existing role changes
are made only by the separately authorized fixture owner after checking live
OIDs and exact membership/privilege tuples; the installer does not do them.
Do not run the verifier via SET ROLE or use a superuser in place of the
runtime login. Open its actual nonprivileged session on the same fixture:

```sh
env -i PATH=/usr/bin:/bin PGPASSFILE="$RUNTIME_PASSFILE" PGCONNECT_TIMEOUT=3 PGSSLMODE=disable \
  "$PINNED_PSQL" -X -w -h 127.0.0.1 -p "$FIXTURE_PORT" -d "newapi_aa_$FIXTURE_ID" \
  -U "newapi_aa_runtime_$FIXTURE_ID" \
  -v admission_fixture_id="$FIXTURE_ID" -v admission_fixture_port="$FIXTURE_PORT" \
  -f ops/upgrade/billing-account-admission-verify-v1.sql
```

The real runtime session must naturally resolve exactly `pg_catalog, public`.
The verifier deliberately does not set search_path, adopt a role, or require
the runtime to see `pg_control_system()`. Bind its connection to the same
process receipt outside SQL. Record the install and verifier exit statuses and
only nonsensitive definitions and catalog/OID evidence. The short verifier
read-only READ COMMITTED transaction proves visible empty policy and exact
runtime identity/ACL, not that the model acquired a write transaction or applied
a hold. Review the index's actual predicate against
`state COLLATE pg_catalog."C" IS DISTINCT FROM 'settled' AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'refunded'` and all four CHECK expressions
against the installer; do not accept a same-named or invalid index or a
same-named malformed CHECK. Unexpected canonical predicate output is a hard
refusal to investigate, not a reason to weaken qualification.

The fixed historical index name now identifies exactly one `user_id` key and
one total attribute, with no INCLUDE columns. The verifier rejects the older
two-key covering shape. This permits B-tree deduplication for the account key;
the application still reads each original owner and sorts by `request_id`
before applying `max_pending + 1`. Keep this ordering, bound and the complete
owner validation in the query. Installing the narrow index does not replace
the sustained write-and-settlement acceptance run.

The index build intentionally uses regular CREATE INDEX under bounded,
short-lived locks on an empty fixture. Capture the actual indexed query plan,
heap fetches, cold and warm p95/p99, added write cost and lock waits **after**
seeding a fresh synthetic, realistic-size clone from qualified inputs. This
DDL must not be copied to a large live table. A future online build requires a
separate, inspected CREATE INDEX CONCURRENTLY migration and a non-destructive
procedure for any invalid index artifact. Rerunning the installer against an
existing schema always refuses. No automatic drop, repair, reset, import or
history deletion. For unsuccessful isolated setup, archive evidence and
retire it only via the owner process's already-approved lifecycle.

## 3. Policy updates and rollout: HOLD

Do not insert any row in this baseline installer or the verifier. Do not use
absence/unavailable as an implicit default policy for selected accounts. The
no-policy legacy path deliberately remains unchanged. An enabled row written
without exact request selection and all-writer coverage can give false safety.

Future synthetic revision updates are a separate reviewed writer, not an admin
API or bootstrap grant to the gateway. It must bind the exact immutable
fixture identity, serialize with the original `public.users` row lock, and use
a compare-and-swap for the user ID and expected revision. First revision is
1, exactly increment by 1 on change, reject stale or overflow, and require
exactly one affected row. Int32 maximum quota is 2,147,483,647; open-request cap
is 1–4096. Disable by a new revision, never DELETE/reinsert to reset the epoch.
Do not tie policy removal to user deletion or automatically clear unknown
delivery, held money or historical owners. All writer/selection generations
must be pinned and monotonic. Switching back to old writers requires a drain
and witnessed absence of incompatible owners; do not convert or refund an
unresolved original owner to make migration succeed.

Before any enablement even on an isolated real gateway, prove selected scope and
durable identity on permitted routes and deny unsupported routes/funding
(including custom wallet-shaped providers) before upstream. Every enabled
cap-increasing writer must participate in the exact same lock and revision;
the presence of this schema cannot fence old gateways, independent task
charging and opportunistic legacy direct-debit paths. Existing settlements,
refunds and unknown recovery retain their original owner. Production switch,
policy writes, resource/credentials changes or real upstream remain separate
authorized tasks.

## Test evidence required after source integration

- Real PG18.6: guard refuses wrong version/system ID/nonce/role, missing grant,
  write-granted runtime, missing or invalid index, pre-existing/filled schema,
  shadow/temporary relation, and any unsealed login; refusal preserves data
  and schema. Actual ordinary transaction has default naming, native main
  opener, public relation identity and READ COMMITTED on the real writer.
- Isolated synthetic PG/Redis and local mock, two gateway sessions/two Keys
  sharing one synthetic user: prove lock-owner overlap independently, one
  counted eligible commit and typed predispatch refusal for the other, no
  refused-charge residue and no anonymous retry. Cover colliding IDs, Key
  revoke/replace, stale revision, cancellation, post-ACK ambiguity and drain.
  No broadening of Redis or fee authority. Separate foreground and recovery
  metrics, and reconcile each original request exactly once.
- Retain candidate SHA, PG state, psql transcripts, SQL plan and failures.
  Passing an empty-schema witness is not passing any runtime/acceptance gate.
