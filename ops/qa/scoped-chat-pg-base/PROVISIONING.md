# Trusted one-time provisioning specification

This is a fixed, operator-reviewed specification, **not a completed executable
installer**. It deliberately leaves privilege creation outside the runtime and
does not ask the application to discover or trust an arbitrary local database.
There are no real credentials in this source.

## One prerequisite and trust boundary

Before any DDL, an independent provisioner must own one **newly initialized**
no-egress cloud PostgreSQL 18.6 process, its fresh data directory and process
lifetime. It must hold an independently recorded cluster system identifier from
that initialization, the chosen unprivileged port, and a fresh random 32-byte
incarnation nonce. A string such as `owned=true` is not ownership proof. Loopback
may itself be forwarded, so verify process/namespace/data-directory custody;
SQL cannot establish the host no-egress boundary.

Fixed database: `newapi_scoped_original_qa`. Fixed runtime LOGIN:
`newapi_scoped_original_runtime`. Fix installer/DB-owner identity as
`newapi_scoped_original_installer`, and separate private NOLOGIN control owner
as `newapi_scoped_original_control`. No target overrides, restored data,
production snapshot, foreign schemas, proxy, DNS or alternate hosts. The only
wire target is literal `127.0.0.1:<recorded-port>` with port >=1024. There must be
no other client, scheduled app, background writer or prepared transaction.

Do not provision from an inherited DSN/PGSERVICE/PGPASSFILE/PGOPTIONS or other
`PG*` variable. A future provisioner must construct its own exact connection
parameters using the owned cluster receipt, launch with a stripped environment
and never echo credentials/nonce. Host isolation permits explicit local
`sslmode=disable`, matching the original fixture contract; this is not a remote
network or production configuration recommendation.

## Roles: temporary bootstrap is not runtime privilege

The one-time isolated bootstrap alone creates the fixed roles/database and
control objects. The trusted bootstrap connection is closed before the fixture
runs; its login credential must not be copied to runtime or inherited by its
process. Disable its LOGIN/connection path afterward and freeze DDL for the
fixture lifetime. No application/installer role retains SUPERUSER, CREATEDB,
CREATEROLE, REPLICATION or BYPASSRLS. Revoke all PUBLIC privileges on the
dedicated database, public schema and every created relation/function; do not
alter privileges in any other database.

| Identity | May own / receive | Must not receive |
| --- | --- | --- |
| `newapi_scoped_original_installer` | dedicated DB and its original public tables; fixed installer connection only until sealed | superuser, create DB/role, replication, bypass RLS, membership in runtime/control, runtime credentials |
| `newapi_scoped_original_control` | NOLOGIN private schema/table/function; explicit EXECUTE on `pg_catalog.pg_control_system()` only | DB ownership, LOGIN, superuser, any membership/member, original money table ownership/grants |
| `newapi_scoped_original_runtime` | LOGIN; dedicated DB CONNECT; public schema USAGE; exact row/sequence permissions below; private schema USAGE and guard EXECUTE | database/schema/object ownership, CREATE/TEMP, membership/member, grant options, guard/manifest writes, guard table or column SELECT |

The control owner and runtime must have **zero membership edges in either
direction**, including role membership inherited by someone else. ACLs may not
contain unexpected PUBLIC or third-party grants, even if runtime would not use
them. The control table and columns may name only control owner. Private
schema/function ACLs may name only control owner/runtime, with no runtime grant
option. Explicitly deny `MAINTAIN`, not just DELETE/TRUNCATE. Inspect role/database
settings and default privileges too; never inherit a permissive `ALTER DEFAULT
PRIVILEGES` setup.

It takes bootstrap authority to create/own the control schema under a distinct
NOLOGIN role and grant `pg_control_system()`. A restricted installer cannot
legitimately do this with no membership. Therefore do not make the installer
superuser or add permanent SET ROLE membership merely to simplify a test.

## Pre-DDL qualification

The provisioner must compare live observations against the independent process
receipt **before opening its first schema mutation transaction**:

1. `pg_control_system().system_identifier` matches the newly initialized process;
   version number exactly `180006`; not recovery; `max_prepared_transactions=0`;
   `fsync=on`, `full_page_writes=on`, effective `synchronous_commit=on` or
   `remote_apply`. Capture actual DB/installer/runtime/control OIDs, never infer
   from role names or copy from another database. No other DB/client session.
2. Literal connected server address/port match the owned process. No FDW, foreign
   server/user mapping, unreviewed extension, event trigger, application function,
   or remote tablespace/storage path. The trusted cluster creation must already
   have excluded these, not discover-and-delete them.
3. Public schema is empty of application relations; fixed table/sequence/index
   names do not exist. No private control schema exists before provisioning.
   Existing unexpected objects are an irrevocable refusal, not a reason for DROP.
4. Freeze concurrent DDL/writer access externally. Re-check roles and activity
   inside the installation transaction; do not rely on an unlocked earlier
   observation. Use bounded statement/lock timeouts, qualified catalog names,
   and `search_path=pg_catalog,public`. No new PG target/role on failure.

If roles/database were prepared in a prior explicit phase, accept only the exact
signed/owned provisioning receipt and repeat their checks. This is not a mode
for adopting an arbitrary existing cluster.

## Exact source-derived base operations

Render the pinned JSON using README instructions, verify the source and artifact
hashes, and review its output. Within the qualified dedicated DB as the intended
table owner, use **only** its ten `.base[]` relation DDL lists, in their listed
order, then the separately labeled `.options_row_lock_ddl` and exact
`.dispatch_ddl_source`. Names are public-qualified. The captured GORM index DDL
has only the pinned driver's literal conditional prefix removed; names,
targets and columns remain byte-for-byte, and previously existing indexes now
cause a hard failure, not a silent skip. No
GORM AutoMigrate, dynamic model discovery, migrations registry, data seed hooks,
legacy upgrade repair, partial retry or schema substitution.

The ten original relations are:

```
users                         tokens
channels                      options
billing_finalizations         balance_ledger_operations
balance_ledger                bonus_source_lots
bonus_source_states           bonus_source_accounts
```

Add **one** independently owned public marker with this exact shape:

```sql
CREATE TABLE public.scoped_chat_original_qa_manifest (
  fixture text PRIMARY KEY,
  scope text NOT NULL,
  CHECK (fixture = 'newapi_scoped_original_owner_v1'),
  CHECK (scope = 'empty_fixture')
);
INSERT INTO public.scoped_chat_original_qa_manifest(fixture,scope)
VALUES ('newapi_scoped_original_owner_v1','empty_fixture');
```

The marker is not an alternative to actual process/role verification. It yields
12 base public tables including `scoped_chat_dispatches_v1`; all except this
singleton marker must be empty. Plain permanent WAL-logged relations only, no
views/partitions/inheritance/RLS or user rewrite rules/triggers. Check relation
kinds and row-visibility metadata **before** testing emptiness. Preserve FK
constraints/indexes from the exact dispatch SQL; do not mistake FK internal
triggers for unreviewed user triggers.

For an external-gateway case, create `user_call_interceptions` using either the
separately reviewed extension SQL or the separately rendered extension DDL, never
both. It must be permanent/plain/empty and runtime SELECT-only. The runtime
Prepare, not installer, inserts `GroupConfigVersion=1` and the fixed mock group
mapping. No price/options/account/Key/provider records belong in base install.

## Control schema contract, no copied implementation

Create `newapi_scoped_chat_control_v1` owned by the fixed NOLOGIN control owner,
and its plain permanent table:

```sql
CREATE TABLE newapi_scoped_chat_control_v1.guard (
  singleton boolean PRIMARY KEY CHECK (singleton),
  login_oid oid NOT NULL,
  generation bigint NOT NULL CHECK (generation > 0),
  nonce text NOT NULL CHECK (nonce ~ '^[0-9a-f]{64}$')
);
```

Insert exactly one row with singleton=true, the **live runtime OID**, generation=1
and the newly generated nonce. The provisioner must parameterize those values,
not concatenate input into SQL. Create exactly:

```
newapi_scoped_chat_control_v1.require_writer(p_generation bigint, p_nonce text)
RETURNS TABLE(system_identifier text, database_oid oid, login_oid oid, generation bigint)
LANGUAGE plpgsql VOLATILE PARALLEL UNSAFE SECURITY DEFINER
SET search_path = pg_catalog, pg_temp
```

Pass the renderer's **exact `.guard_prosrc` string** as the function body. Compare
`pg_proc.prosrc` and its SHA-256 with `.guard_prosrc_sha256` afterward, including
newlines. Runtime gets only EXECUTE; no table/column read or row-lock privilege
on `guard`. Function/table/schema ownership and all ACL predicates must satisfy
the original `scopedChatWriterCatalogCheck`, not a weakened reimplementation.

## Minimum runtime ACL for this paid-only fixture

This is an allowlist for deriving explicit GRANTs, not GRANT ALL. Verify effective
table **and column** privileges and absence of grant options/PUBLIC/default grants.

| Public relation | Runtime privileges | Reason |
| --- | --- | --- |
| users | SELECT, INSERT; UPDATE(quota, quota_paid, quota_bonus, quota_reward, used_quota, request_count) | seed fixed empty fixture; original wallet mutation/usage |
| tokens | SELECT, INSERT; UPDATE(remain_quota, used_quota, accessed_time) | fixed valid nonexpired synthetic finite Key; original reservation/settlement |
| channels | SELECT, INSERT; UPDATE(used_quota) | fixed mock channel and original usage counter |
| options | SELECT, INSERT(key, value), UPDATE(qa_row_lock) only | runtime fixed group seed and original `FOR SHARE`; no policy UPDATE |
| billing_finalizations | SELECT, INSERT, explicit UPDATE of all original non-key model fields listed below | original hold uses GORM Save, not only state UPDATE |
| balance_ledger_operations | SELECT, INSERT, UPDATE(id) for row locks only | exact unique operation replay; original code does not mutate operation contents |
| balance_ledger | SELECT, INSERT, UPDATE(id) for row locks only | append-only per-account entries; locked original receipt validation |
| scoped_chat_dispatches_v1 | SELECT, INSERT; explicit UPDATE of all original non-key fields listed below | Observe uses Select("*").Updates, not only measured fields |
| bonus_source_accounts | SELECT, INSERT | original paid-only source cutover marker |
| bonus_source_lots, bonus_source_states | SELECT | paid-only wallet consistency and expiry scan; must stay empty |
| scoped_chat_original_qa_manifest | SELECT | independently owned marker |
| user_call_interceptions (external only) | SELECT | genuine TokenAuth's disabled-interception lookup |

Grant `USAGE` only on the exact newly generated serial sequences used by runtime
INSERTs (User, Token, Channel, BalanceLedgerOperation, BalanceLedger). Derive the
actual sequence object names/ownership from the rendered default and
`pg_get_serial_sequence`/catalog dependency, not `ALL SEQUENCES`. Do not grant
sequence UPDATE/setval. BonusSourceLot's generated sequence exists but has **no**
runtime privilege because no bonus lot may be inserted in this case.

`lockBillingLaneV1GroupAuthorityTx` in `model/lane_key_guard_v1.go` uses original
`SELECT value ... FOR SHARE` before Claim. PostgreSQL requires UPDATE on at
least one column even for a lock-only query. Do not remove the real lock, turn
the entire table writable, or let runtime change policy fields. The separately
labeled, **fixture-only** `options_row_lock_ddl` adds the nullable boolean
`qa_row_lock` with a validated `CHECK (qa_row_lock IS NULL)` on the fresh empty
options table. The original `Option` model remains exactly the two business
columns; the supplementary column cannot hold non-NULL data. Use:

```sql
GRANT SELECT, INSERT (key, value), UPDATE (qa_row_lock)
ON public.options TO newapi_scoped_original_runtime;
```

Verify column-level UPDATE is allowed only on `qa_row_lock`, never `key` or
`value`; table-level UPDATE, delete, truncate and grant option remain absent.
The grant does allow an actual no-op NULL UPDATE and a corresponding row
version change. It prevents changes to the configuration value; it is not
proof of exclusively read-only runtime. INSERT(key,value) is still required
by the fixed synthetic seed. Use an exclusive fixture, not a shared policy
store. Independently verify the exact column type/default/nullable/CHECK and
denied privileges before handing off to runtime; no other extra columns.

The following source-traced column lists cover the existing GORM full-struct
updates, without conferring UPDATE on future columns added after this manifest:

```sql
GRANT UPDATE (
  user_id, source, token_id, token_fingerprint, source_held, token_held,
  pre_consumed, paid, bonus, reward, subscription_id, subscription_period,
  state, actual_quota, settlement_recovery, settlement_log_retry_at, task_id,
  task_public_id, attempts, first_error_code, first_error_class, last_error_code,
  last_error_class, first_failed_at, last_attempt_at, next_retry_at, escalated_at,
  created_at, updated_at
) ON public.billing_finalizations TO newapi_scoped_original_runtime;

GRANT UPDATE (
  attempt_id, owner_digest, token_revision, user_revision, user_auth_version,
  quote_json, quote_digest, outbound_digest, target_digest, recovery_json,
  state, response_digest, prompt_tokens, completion_tokens, total_tokens,
  actual_quota, rounded_quota, review_reason
) ON public.scoped_chat_dispatches_v1 TO newapi_scoped_original_runtime;
```

These fragments are **not independently safe installers**. Apply only inside the
qualified owned provisioning sequence, never against an arbitrary existing DB.
`loadLedgerOperation(lockForUpdate(tx), ...)` propagates FOR UPDATE to **both**
operation and detail queries. Thus `balance_ledger` also needs UPDATE(id) even
though its contents are logically append-only. No broad table UPDATE is needed
for that row-lock privilege. The original guard table is different: its shared
row lock runs under the narrow control-owner function, so runtime gets no column
privilege there.

The restricted UPDATE sets still need exact SQL validation during the first
qualified rehearsal. If a real writer is denied (including an ORM version
emitting a primary-key assignment), stop, preserve that failing SQL shape
without data, compare the pinned source, and review the one specific column.
Never grant table UPDATE/ALL as a fallback. A successful dry-run renderer cannot
certify runtime privilege sufficiency. Expired/revoked/exhausted Key mutation
tests require their own reviewed fixture scope; this one seeds a valid Key and
does not grant unrelated Key status-edit privileges.

## Installer receipt / sealing / fresh rerun

Before making runtime credentials available, verify full catalog definitions,
generated index validity/readiness, defaults, constraints, sequence ownership,
empty rows, guard source/config/ACL and denied privilege matrix. Save a private
receipt with candidate and renderer SHA, full schema JSON SHA, actual system ID,
DB/runtime/control OIDs, generation, nonce, port, PostgreSQL binary version,
durability, no-egress/process identity and ACL/catalog observations. Never publish
credentials/nonce or include them in test logs. Runtime receives only its generated
synthetic login password and the independently recorded expected identities.

Seal installer access before starting the runtime; no live application uses the
same roles/DB. Independently maintain host no-egress and DDL freeze. No bootstrap
credential, role membership, superuser capability or general SQL runner is passed
to the fixture. Replaying a failed/used DB is forbidden. Recreate a new owned
cluster through a new provisioning receipt, retaining the old evidence, rather
than reset rows, replace objects, set sequences, or turn off safeguards.

**Current blocker:** no reviewed executable that both owns cluster creation and
performs this complete pre-DDL/ACL/identity/receipt sequence is included yet.
The offline renderer removes manual schema guessing but does not remove that
prerequisite. The original and external fixtures must remain unrun until it is
provided and the overall save-before-test gate is met.
