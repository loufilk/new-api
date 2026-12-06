# Inside-capsule PostgreSQL provisioner: preparatory source checkpoint

This checkpoint is deliberately **not runnable provisioning**. `provision.py`
contains fixed identity, original-source artifact validation and exact runtime
ACL sets from `../scoped-chat-pg-base/PROVISIONING.md` at 94dbb725. Its executable
entry always exits 2 before any database, subprocess, socket or listener action.
No script, renderer, test, build, SQL or network was run to produce this source.

The sibling launcher owns `launch.*`. Agreed future fixed command is
`/usr/bin/python3 -I /fixture/source/ops/qa/scoped-chat-pg-provision/provision.py /fixture/contract.json /output`.
Input artifact: `/fixture/artifacts/base-source.json`; all24 source files and
source manifest are immutable staged inputs. A separately approved artifact
SHA is mandatory. Hash equality is not proof of a safe cluster or permission to
run an arbitrary artifact. No generated artifact exists in this checkpoint.

Preserved semantics:
- Ten exact GORM models, one exact dispatch source and original full guard body.
- Options original `FOR SHARE` remains; fixture-only nullable boolean constrained
  to NULL supplies `UPDATE(qa_row_lock)` without policy-field update permission.
- Original full GORM non-key updates for finalization and dispatch, ledger
  `UPDATE(id)` row-lock privilege, SELECT-only interception and bonus rows.
- Only five actual serial-sequence dependencies may receive USAGE, never setval;
  names must later be verified from catalog, not guessed from table strings.

Before replacing the unconditional refusal, independently implement/review:
1. Authoritative external OCI digest approval, immutable complete inventory and
   no-egress namespace proof. No root/host service/socket/network fallback.
2. Fresh owned initdb/process/data-directory identity, PG18.6 binary hashes,
   cluster system identifier, literal loopback port >=1024, persistent durability.
3. Qualified pre-DDL observation and fixed transaction; exact generated DDL only.
4. Full source-defined ACL/catalog/emptiness/ownership negative checks, parameterized
   nonce and runtime OID, exact guard prosrc digest, defaults/role edges/settings.
5. Bootstrap closure, installer NOLOGIN and no elevated flags, control NOLOGIN,
   runtime-only synthetic secrets, sealed private receipt with custody evidence.
6. Child-owned shutdown/reap on failure, no port/name process killing; evidence
   retained, no retry/reset/adoption of failed or previously used clusters.

All6 are blockers, not optional warnings. No runtime pass, provisioning success,
production readiness, or completed installer is claimed by this checkpoint.

## Exact remaining integration interfaces

The launcher and this source agree on contract keys `format,image,source_sha,
source_tree,cpus,memory_mib,files`; source SHA/tree refer to the whole future
candidate, while the manifest separately pins the original24 Go model sources.
`validate_contract` is a parser, **not** a grant of OCI/cluster authority. The
main entry does not call it or proceed after it. `runtime_grant_source` returns
review strings only and cannot connect or execute. The permissive CREATE TABLE
lexical check is only defense in depth after independently approved exact
artifact hash and24 source hashes, not a general SQL sanitizer.

Three concrete interface decisions remain, beyond the missing implementation:

1. **Executable inventory.** The agreed contract currently pins no PG18.6
   `initdb/postgres/pg_controldata` executables, loader/shared libraries or SQL
   driver. No binary path/version/payload may be guessed, downloaded or inherited
   from the container PATH. A next reviewed contract must name and hash those
   exact local dependencies, then check `180006` after owned startup.
2. **Bootstrap and binding.** A reviewed parameterized connection implementation
   must create fixed roles without exposing bootstrap credentials to runtime;
   it must bind the guard nonce and actual runtime OID rather than interpolate
   values into a psql text template. This source imports no SQL driver.
3. **Custody lifetime.** The launcher's capsule ends when this command exits.
   A valid handoff therefore needs the inside owner to keep the newly created
   postmaster alive, invoke a fixed pinned runtime in the same capsule, seal
   secrets/receipt before the invocation, wait for complete drain, and finally
   reap only its own child. A successful receipt followed by immediate container
   removal is not a usable fixture. No arbitrary command hook is acceptable.

The last item is a design/integration dependency, not an external-resource-only
blocker. The next source task must complete those interfaces and the six
provisioning prerequisites above before removing the unconditional refusal.

`test_provision_static.py` contains18 authored pure regressions for parser,
identities, ACLs and the always-refusing entrypoint. They were **not executed**.
They are not a PostgreSQL privilege test, source-derived schema render, or an
end-to-end acceptance claim. A positive whole-artifact test requires the real
future pinned renderer output; no fake DDL artifact is passed off as that output.
