# NewAPI PostgreSQL writer-role inventory (source only)

**Not a cutover gate and not a writer fence.** This recipe is an operator-reviewed
catalog observation in **one** connected PostgreSQL 18.6 session. It neither
changes database roles/grants nor proves that an old application cannot write
or dispatch. The sealed source remains sealed. No database, test, build or
production command was run to prepare these files.

## Scope, safety and acceptance of output

- The SQL hard-codes only the current database and schema `public`. It requires
  the exact version number, an explicit scope acknowledgement, a read-only
  repeatable-read transaction and the six core NewAPI relation names. This is a
  shape guard, not an instance identity check. Connection ownership, expected
  database and intent must be verified independently by the authorized
  operator before execution. Do not use an ambient/default service, pool or DSN.
- Only PostgreSQL catalogs, built-in privilege inquiry functions and bounded
  observations of database backends and prepared transactions are read. No
  application table is queried; no trigger/routine from `public` is executed.
  Session-local limits bound statement, lock and transaction time.
  Expansion ceilings are 512 roles, 2,048 membership edges, 512 relations and
  512 routines, 4,096 explicit column ACL records, 512 non-internal triggers, 512
  inheritance edges, 2,048 relevant default ACL records, 32 effective identities
  and 4,096 explicit ACL array items. Retirement observations additionally cap
  other backends and prepared transactions at 512 each. A standby, missing
  visibility or overflow emits unknown with null totals and role counts. A failed guard,
  timeout, disconnected session, unreadable catalog, unexpected document or
  exceeded limit means **unknown**. Never treat a shortened result as a pass.
- Use one connected underlying database session per intended identity, with a
  trusted psql executable, `-X`, no interactive password prompt and no startup
  hooks. Prefer an operator-approved isolated PostgreSQL 18.6 clone after the
  source/test hold lifts. For any later real inventory, use only authorized
  read-only access, never allowlist arbitrary schemas, never borrow a more
  privileged login when an original writer cannot be sampled, and never send
  credentials. Avoid loading ACL policy while topology or grants are changing:
  locks on application writer transactions are not taken here, and built-in
  privilege inquiry can reflect catalog cache visibility. Review again in an
  independently controlled change freeze; read-only snapshot alone is not a
  boundary against concurrent role/grant changes.
- Keep raw stderr and connection errors out of evidence: they could contain a
  login, host, or database name. Output contains only numbered, snapshot-local
  aliases and an explicit allowlist of built-in system role and core relation
  labels, with no raw role names, role OIDs, object definitions, user data,
  database name, host, URL, backend PID, statement, or prepared GID. Never
  append connection strings, a local alias
  crosswalk, credentials or stderr to the redacted report. The alias order is
  specific to inventory scope/catalog contents; do not infer identity from
  matching alias numbers across snapshots or databases.

Illustrative command, **not to run during the current implementation hold**.
An authorized operator must first use their established secret-free command
environment to select the exact approved connection, pin TLS/peer verification
as appropriate, and ensure output destination is private. Keep the command
plain, do not show or persist its connection configuration. The Linux example
requires GNU `timeout` and Python 3. It retains a local report only if the process
exits 0 and the bounded document envelope has every required section and valid
identity aliases. These checks do not validate every nested finding or prove
that the catalog observation is complete, current, or sufficient for exclusion:

```sh
(
  set -eu
  umask 077
  private_dir=$(mktemp -d "${TMPDIR:-/tmp}/newapi-writer-inventory.XXXXXXXX")
  report="$private_dir/writer-inventory.private.json"
  keep=no
  cleanup() {
    if [ "$keep" != yes ]; then
      rm -f -- "$report"
      rmdir -- "$private_dir"
    fi
  }
  trap cleanup EXIT
  trap 'exit 2' HUP INT TERM
  (
    set -C
    PGCONNECT_TIMEOUT=3 timeout -k 2s 25s \
      psql -X -q -w -v writer_inventory_scope=newapi-public-pg186-catalog-only \
      -f ops/upgrade/newapi-writer-role-inventory.sql >"$report" 2>/dev/null
  )
  python3 - "$report" <<'PY'
import json
import pathlib
import re
import sys

def require(condition):
    if not condition:
        raise ValueError

def unique_object(pairs):
    result = {}
    for key, value in pairs:
        require(key not in result)
        result[key] = value
    return result

def reject_constant(value):
    raise ValueError

try:
    report = pathlib.Path(sys.argv[1])
    require(0 < report.stat().st_size <= 16 * 1024 * 1024)
    data = json.loads(report.read_text(encoding="utf-8"),
                      object_pairs_hook=unique_object,
                      parse_constant=reject_constant)
    require(type(data) is dict)
    sections = {
        "roles", "membership_edges", "database_and_schema_authority",
        "relations", "routines", "trigger_routines", "explicit_default_objects",
        "acl_grants_including_public", "relation_authority_findings",
        "routine_authority_findings",
    }
    require(set(data) == sections | {
        "format", "scope", "postgresql_version", "disposition", "connection",
        "inheritance_outside_scope", "scoped_direct_privilege_result",
        "overall_writer_exclusion", "writer_retirement_observation",
    })
    for section in sections:
        require(type(data[section]) is list)
        require(all(type(item) is dict for item in data[section]))
    require(data.get("format") == "newapi-public-writer-role-inventory-v2")
    require(data.get("disposition") == "catalog_only_not_a_fence")
    require(data.get("overall_writer_exclusion") ==
            "unknown_requires_external_and_indirect_path_review")
    require(data.get("scope") == "public" and data.get("postgresql_version") == "18.6")
    require(type(data["inheritance_outside_scope"]) is int and
            0 <= data["inheritance_outside_scope"] <= 512)
    require(data["scoped_direct_privilege_result"] in (
        "direct_authority_or_potential_elevation_observed",
        "no_scoped_direct_authority_observed_only",
    ))
    require(0 < len(data["roles"]) <= 512)
    known_roles = set()
    for role in data["roles"]:
        alias = role["role"]
        require(type(alias) is str and re.fullmatch(r"role_[1-9][0-9]*", alias)
                and alias not in known_roles)
        known_roles.add(alias)
    connection_keys = {"session_role", "current_role", "database_owner", "schema_owner"}
    require(type(data["connection"]) is dict and
            set(data["connection"]) == connection_keys)
    for key in connection_keys:
        alias = data["connection"][key]
        require(type(alias) is str and re.fullmatch(r"role_[1-9][0-9]*", alias)
                and alias in known_roles)

    retirement = data["writer_retirement_observation"]
    require(type(retirement) is dict and set(retirement) == {
        "status", "scope", "observed_at", "max_prepared_transactions",
        "totals", "role_counts",
    })
    require(retirement["scope"] ==
            "current_database_all_other_backends_and_prepared_transactions")
    require(type(retirement["observed_at"]) is str and
            1 <= len(retirement["observed_at"]) <= 80)
    require(type(retirement["max_prepared_transactions"]) is int and
            retirement["max_prepared_transactions"] >= 0)
    status = retirement["status"]
    totals, counts = retirement["totals"], retirement["role_counts"]
    if status in ("unknown_not_primary", "unknown_insufficient_statistics_visibility", "unknown_over_bound"):
        require(totals is None and counts is None)
    else:
        require(status in ("observed_not_writer_exclusion", "unknown_unattributed_identity"))
        keys = {"backends", "prepared", "unattributed_backends", "unattributed_prepared"}
        require(type(totals) is dict and set(totals) == keys)
        require(all(type(totals[k]) is int and 0 <= totals[k] <= 512 for k in keys))
        require(type(counts) is list and len(counts) <= len(known_roles))
        seen = set()
        backends = prepared = 0
        for item in counts:
            require(type(item) is dict and set(item) == {
                "role", "backends", "client_backends", "prepared",
            })
            role = item["role"]
            require(type(role) is str and role in known_roles and role not in seen)
            seen.add(role)
            require(all(type(item[k]) is int and 0 <= item[k] <= 512 for k in
                        ("backends", "client_backends", "prepared")))
            require(item["client_backends"] <= item["backends"])
            require(item["backends"] + item["prepared"] > 0)
            backends += item["backends"]
            prepared += item["prepared"]
        require(backends + totals["unattributed_backends"] == totals["backends"])
        require(prepared + totals["unattributed_prepared"] == totals["prepared"])
        unknown = totals["unattributed_backends"] + totals["unattributed_prepared"] > 0
        require(unknown == (status == "unknown_unattributed_identity"))
except (KeyError, OSError, TypeError, ValueError, RecursionError):
    raise SystemExit("Inventory refused: malformed or partial catalog evidence.") from None
PY
  keep=yes
  printf '%s\n' "$report"
)
```

Retain the printed path and report locally only; do not publish either. If the command is
killed before its cleanup runs, treat any leftover file as partial and remove
it under the operator's own authority, not as usable evidence. Do not reuse its
directory. The 16 MiB limit is a collection guard, not an acceptance threshold.
Store only a sanitized failure category and separately investigate through
authorized local channels. The script does not change or suppress server,
pooler, or infrastructure audit logging; review those separately.
The ordinary unprivileged login role and any already-selected role should
both be captured; do not use a superuser pretending to be the writer because
the initial login can regain broader rights. For old/new/control/recovery and
migration identities, use separate independently verified sessions if approved.
A role path that cannot be sampled or classified is unknown, not automatically
disallowed.

## What the report tells you

| Evidence | Meaning |
| --- | --- |
| Session/current aliases, memberships and edge options | Separates the original login, effective role, immediate INHERIT, allowed SET ROLE and ADMIN grants. PostgreSQL's `pg_has_role` determines reachability; the edge list also shows catalog inputs. Built-in relationships such as database ownership need not have an explicit membership row. |
| Database, schema and object owner aliases | Ownership and inherited owner authority are shown separately from granted verbs. DB/schema CREATE, role creation, superuser, replication, BYPASSRLS and allowlisted elevated roles are potential paths, not necessarily proof of one particular write. |
| Relation, column, sequence and routine grants | ACLs include PUBLIC, owner default privileges when the stored ACL is null and explicit grants with grant option. The ordinary effective privilege checks cover the current role, original login and each identity reachable via SET ROLE, separately from namespace USAGE. A relation ACL not currently routable through the namespace is still shown as a finding. Sequence USAGE can advance it. Views, materialized/foreign tables and partitions are included as catalog objects, not assumed writable. |
| SECURITY DEFINER, triggers and out-of-scope inheritance | An executable definer or an owner path deserves manual review, never call it to test. A flagged search_path setting says only that there is one, not that its entries are safe. Trigger functions outside scope and cross-schema inheritance are explicit unresolved paths. |
| Default ACL objects | Includes explicit global and public-schema defaults for relevant object classes; a default object with no grants is distinct from a missing row. These affect future objects by their actual creator, not current ACLs. A global entry replaces hardwired defaults; schema entries can add. Absence of a default entry does not mean no future grants (notably routine EXECUTE can default to PUBLIC). |
| Backend/2PC observation | With effective `pg_read_all_stats` visibility the report counts all other DB-bound backends and prepared transactions in this database, with the same aliases as this report. Missing attribution is unknown; a visibility or size failure yields no partial counts. These live views are not an atomic MVCC proof, and the 2PC configuration is context only. PID absence does not imply reconnect or mutation denial. |
| Scoped direct privilege result | `direct_authority_or_potential_elevation_observed` or `no_scoped_direct_authority_observed_only`. This negative means only the checked direct/role conditions did not fire. The overall result remains `unknown_requires_external_and_indirect_path_review`, regardless. |

Not included: SQL bodies, dynamic SQL, views' actual write behavior, extension
semantics, contents of RLS/policies/setting values, escape paths through other
schemas/routines/foreign systems, replication/configuration orchestration, PG
HBA, role/credential reuse, application identity, pool/proxy auth mapping,
already-authorized upstream I/O, transactions with force or external C code.
Catalog privilege to run a command does not guarantee application-level or RLS
permission to affect any particular row. Separately review these paths and all
database/credential owners; never infer absence of writable paths from the
allowlist or from `has_table_privilege` returning false.

## Application writer scope for the isolated rehearsal

This is the minimum source inventory inspected on the `4d643b5` lineage through
`078090c`, not an allowlist of the final installed database. Confirm actual
objects and permissions against the final image plus deployed extensions.
Listed model families may map to multiple concrete relations; include sequences,
partition children, indirect routines, replication and separate databases.
Do not drop an unclassified writer or assume a named role is a dedicated login.

| Writer family | Source anchor | Minimum protected state |
| --- | --- | --- |
| Relay, streaming, WebSocket and diagnostic ingress | `service/billing_reservation.go`, `model/billing_finalization.go`, `model/balance_ledger.go` | `users`, `tokens`, `billing_finalizations`, `balance_ledger_operations`, `balance_ledger`; durable and legacy refund paths, quota and permission caches |
| Control, credential, group and plugin mutations | `model/permission_cache.go`, `model/group_namespace.go`, `model/group_rename.go`, `model/model_pricing_config.go`, `model/channel_plugin_credential.go`, `controller/runtime_workers.go` | `users`, `tokens`, `options`, `channels`, `abilities`, `task_plugins`, model metadata, group entitlement/pricing/audit, roles and auth versions; include scheduled credential refresh |
| Wallet, payment callbacks and shared accounting workers | `model/runtime_workers.go`, `model/topup.go`, `model/payment_receipt.go`, `model/bonus_source.go`, `model/referral_reward_outbox.go`, `model/customer_invoice_fee_wallet.go`, `modules/chuanapi/agents/runtime.go` | Common balances and ledgers; topup/redemption, `agent_payment_receipts`, bonus sources and removals, ordinary referral inbox/outbox, commission and agent payouts, invoice fees and pending refunds |
| Master scheduling and asynchronous owner transition | `main.go`, `service/runtime_workers.go`, `model/task_billing_commit.go`, `model/task_settlement.go`, `model/midjourney.go`, `model/subscription.go` | `tasks`, Midjourney, system tasks and locks, subscription plan/order/user/pre-consume, plus common request owner, wallet, ledger and Key |
| Recovery, projection and final flush | `service/billing_refund_drain.go`, `service/legacy_refund_drain.go`, `model/billing_settlement_recovery.go`, `model/billing_projection_delivery.go`, `model/runtime_workers.go` | Original terminal/unknown ownership, refund queues, projection events/delivery/application, logs and quota data; check independent log DB and ClickHouse when configured |
| Lane lifecycle, schema owners and migrations | `ops/upgrade/lane-v1/`, `model/main.go:mainAutoMigrateModels`, extension migrations | Existing grant/control/transfer/return, lane usage and terminal events, common owner, projection, schema/role authority; never lend migrator or owner credentials to ordinary runtime |

`NEWAPI_PROCESS_ROLE` currently classifies the combined process; a slave can
still run durable referral, bonus and agent workers. An application scheduler
label is not an authenticated PG identity. If old/new, worker, pooler or
migration paths share a runtime login, catalogs cannot distinguish their
writers. Record the actual primary and optional independent log database
destinations without copying DSNs or credentials.

### Retirement evidence contract - all parts required

- Pin the image, source, schema, cluster/database identity, authenticated LOGIN
  OIDs, topology and writer relation manifest. Snapshot aliases are not stable
  identifiers across runs. Record any authorized alias/identity correspondence
  separately in the restricted operator environment, never in reports.
- First establish independent, durable data-plane exclusion. Bind the monotone
  database write generation to the authenticated login and verify full
  relation/routine coverage, including ACL inheritance, SET ROLE, definer
  writes, sequence/partition privileges, ownership and migration powers. A
  client-supplied GUC, process label, DNS change or stale readback is not the
  fence. Do not rely on an obsolete shared pool identity.
- With the installed boundary and routing frozen, drain ingress, already
  admitted upstream work, workers and pools. Read the fresh retirement
  observation on the intended primary using a separately approved observer
  with existing effective statistics visibility. No permissions are granted by
  this script. Account for every live writer, non-client writer category and
  per-database prepared transaction; any uninterpretable record or incomplete
  sample remains a refusal. A prepared transaction can exist without a PID and
  must be reconciled from original operation evidence, not automatically
  committed/rolled back by an observation tool.
- In disposable PG18.6 on the exact role graph, prove old preopened and renewed
  connections, stale snapshots, inherited or SET-role paths, definer paths and
  rollback images cannot commit to protected relations. Show the next
  compatible writer can recover the original owner's work exactly once. Test
  delayed/unknown commit and future 2PC cases on explicitly authorized
  synthetic fixtures; no production authorization follows from the rehearsal.
- A later return, cutover or rollback must reauthorize its own generation and
  funds with the durable fence held and same-transaction evidence. Repeat
  verification after any credential/role, topology, pool, image, schema,
  supervisor or restart change. No emitted status authorizes a write.

No SQL or database was run to author this source. Additional unrun cases:
unknown on a standby or insufficient statistics rights, explicit unknown on cap+1,
prepared-only transaction with no matching live backend, a login otherwise
absent from the catalog authority report (with only access via PUBLIC), a
non-client bound backend, inability to map a retired identity, and separate
reporting of an authorized observer versus old or unknown transaction owner.
Every known alias used by complete backend or prepared counts must also occur
in the top-level role dictionary; inclusion does not make that role one of the
observer's effective privilege actors. Report JSON
continues to force overall exclusion unknown.

## What real exclusion and rollback still require

1. Prove old/new/recovery/migrator connection identity end to end through the
   actual pools and pin the image/source/schema. Use restricted separate LOGIN
   identities and a non-login object owner; account for inherited/grantable,
   default/PUBLIC and definer rights. The stronger design needs an independently
   reviewed DB-enforced write capability/generation bound to the authenticated
   identity in every protected transaction, not to client-supplied GUC,
   `application_name`, app startup health or Redis alone. Keep migration
   privileges separate from runtime; do not make compatibility assumptions
   because a role can issue a read query.
2. Implement and audit actual write entry boundaries: old/new reserve and first
   dispatch, wallet funding/return, Key/group/price/revision mutation, old task
   writers, async refunds and recovery, workers and other SQL writers. Existing
   lane authorization expects a synchronous grant stop in every relevant writer
   before a policy change, and is intentionally sealed. Keep settlement and
   recovery for a previous owner allowed through a separately restricted path;
   an ambiguous original provider result must not authorize resend, release, or
   transfer of a held balance.
3. Exclusion also needs bounded application/ingress drain and stop of old
   gateways, background workers, supervisors and external SQL writers. Changing
   login or CONNECT privileges alone does not close existing sessions and
   cannot stop a live gateway from sending to a provider. Prove retirement
   against already-open sessions and transactions, reconnect, inherited/SET
   ROLE, stale workers, delayed commit/ACK, and prepared transactions. Separate
   operational approval is required for grants, credentials, configuration and
   terminating any connections.
4. After new writes, exercise a compatible same-database rollback with retained
   owner, reservation, idempotency, event and ledger rows. Stock im.22 is not a
   qualified rollback after lane activation. If any old/unknown owner remains,
   stop new lane dispatch, let the authorized original-owner recovery path
   finish, keep evidence and leave money fenced. A snapshot rollback is not a
   way to preserve new payments or settle uncertain usage.

### Static evidence cases for later independent verification

In an owned, isolated PostgreSQL 18.6 environment after authorization: (a) role
without scoped relation authority yields the negative bounded result, not
overall clean; (b) reachable SET-only owner and INHERIT-only column writer are
surfaced; a mixed SET-then-INHERIT case gates the authority matrix; (c) owner,
PUBLIC explicit/default function grant, schema default, sequence USAGE, RLS,
trigger routine outside scope and definer search-path flag remain distinct;
(d) master/recovery swapped session/current aliases still reflect original
login, without disclosing their names; (e) wrong scope/version, missing shape,
overlimit/timeout, unreadable catalog and aborted connection yield no accepted
JSON. Nothing here verifies effect on writable state. Later real exclusion
requires a separate adversarial old/new multi-session test using only owned
synthetic transactions and evidence. No tests in this section have been run.

Primary SQL references: [system privilege inquiry](https://www.postgresql.org/docs/18/functions-info.html),
[role membership options](https://www.postgresql.org/docs/18/catalog-pg-auth-members.html),
[default ACL semantics](https://www.postgresql.org/docs/18/catalog-pg-default-acl.html),
and [privilege and ownership semantics](https://www.postgresql.org/docs/18/ddl-priv.html).
