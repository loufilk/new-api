# Owned PostgreSQL process adapter

**Source only; composed but not invoked, qualified or enabled.** The adapter
implements bounded ownership of one new PostgreSQL 18.6 process and the fixed
five psql phases for schema/ACL installation and restricted live readback.
`provision.py` intentionally still refuses execution. No actual trusted image,
generated schema artifact, or platform-reviewed PostgreSQL dependency closure
is supplied. The hard-coded disabled gate is not an environment flag and must
not be removed merely to run a smoke test.

## Fixed ownership, not database discovery

The eventual independently approved capsule supplies three things: the verified
outer stage contract, the exact checked-byte lifecycle module, and the launcher's
guest evidence. The adapter checks the matching receipt, no external network,
nonroot/no capabilities/seccomp, exact private writable output and immutable
read-only fixture mount, and volatile private `/tmp`. It rechecks its own staged
source pin and delegates runtime inventory and byte/mode checks to the reviewed
lifecycle module. A caller can supply neither an executable, command, port,
server, database name, credential, DSN nor SQL. There is no standalone CLI.

The only runtime paths are `/fixture/runtime/pg18.6/bin/{initdb,postgres,pg_controldata,psql}`
and the explicitly reviewed loader path `/fixture/runtime/pg18.6/lib`. Each
utility is checked for the exact 18.6 version and approved content. An inherited
loader, service, PG, proxy or provider environment is not used. The future
approved dependency closure must include the binaries' dynamic dependencies
and PostgreSQL share files under the immutable image/runtime inventory.

With those gates satisfied, the adapter exclusively creates mode-0700
`/tmp/scoped-chat-pg-owned`. It does not adopt or erase an existing directory or
database, inspect any service on a busy port, or find an alternative one. Port
56565 is fixed **inside the private capsule**, never a host port. `initdb` uses
a newly generated random password in a mode-0600 temporary file, unlinked
after initialization. Before starting PostgreSQL, the adapter replaces the
default HBA and checks the bytes read back. Exactly three SCRAM rules admit:

| Role | Database | Source |
| --- | --- | --- |
| `newapi_scoped_original_bootstrap` | `postgres` | `127.0.0.1/32` |
| `newapi_scoped_original_bootstrap` | `newapi_scoped_original_qa` | `127.0.0.1/32` |
| `newapi_scoped_original_runtime` | `newapi_scoped_original_qa` | `127.0.0.1/32` |

This supports true connected `inet_server_addr()` and `inet_server_port()`
verification in every installer phase. There is no Unix listener, other
address or alternate authentication method. These rows permit SCRAM checks,
not authentication without the independently generated exact secrets. The
runtime role does not exist at startup; future SQL must create it disabled,
enable it only after grants are applied, and disable the temporary bootstrap
login (including clearing its credentials) and disconnect it before the fixed
runtime test. The fixed reviewed plans are owned by [SEAL.md](SEAL.md) and
must still be qualified on the real approved pinned PostgreSQL 18.6 image.
There is no CLI/password output; no secrets or child logs are written to evidence.

Before starting the postmaster, the adapter records its fresh cluster system
identifier from `pg_controldata`; an independent connected SQL observation is
required before DDL via the fixed sealer plans. The directly spawned
postmaster has fsync/full_page_writes/synchronous_commit on, zero prepared
transactions, bounded connections, no alternate listener and no SSL inside
the already no-egress namespace. The adapter checks PID/data/port and the blank
Unix-socket field in the complete ready record, actual executable inode and
network namespace, and data inode/ownership. It intersects **all** observed
IPv4 and IPv6 TCP `LISTEN` inodes with the spawned postmaster's own descriptors:
exactly one fixed IPv4 loopback listener, no other owned TCP listener, and no
owned Unix-domain listener. These are observations of the trusted pinned
postmaster at readiness, not a reservation of future namespace behavior or
proof about endpoints in another process. No connection is made merely to see
what occupies an address.

## Shutdown and remaining implementation

The only future entrypoint for the [same-capsule runner](RUNNER.md) is
`OwnedPostgres.scoped_install_context(...)`, with shared absolute work/drain
deadlines. `install_sealed_runtime(...)` first rechecks the exact staged
provision/seal module file pins, 24 source files, renderer manifest and base
artifact bytes and repeats the fixed artifact validator. It never takes a
standalone caller-provided SQL program or treats a plain artifact dictionary
as authority. The future outer loader must still execute only the verified
module bytes rather than mutate an in-memory module after hashing its file.

The owner builds exactly `roles → read_runtime_oid → schema → seal →
runtime_readback`, using the existing reviewed plans and comparing the actual
fixed invocation and complete environment. A single direct psql child per
phase has the approved executable FD and one newly unlinked mode-0600
read-only passfile FD, with a single generated credential entry. SQL and
parameters stay in a bounded private stdin pipe. Nonblocking stdout permits
only the exact phase bound (0, 11 or 4096 bytes). Stderr is discarded with a
fixed cap. Complete stdin, zero exit, reaped child, no expiry and exact
postmaster/data/listener/HBA custody before and after are required. The live
SQL plans independently check the connected identity. There is no retry after
any ambiguity or partial installation. Failure can signal only an acquired
SQL child pidfd and retains the outer capsule cleanup boundary.

The fourth phase success and privileged client's reap precede the final
restricted phase; the owner drops its bootstrap password reference. The
fifth phase must parse exactly one sanitized live row matching the fresh
system identifier, independently read runtime OID and expected role state.
Only then does the context return a restricted `SealedIdentity`, nonsecret
readback and phase tuple, never a bootstrap password, raw passfile or SQL
executor. This still needs real confirmation of the psql direct executable
FD and passfile semantics, query binds, catalog ACLs and self-demotion.

The owning context drains its live direct child with PostgreSQL fast shutdown
(`SIGINT` using an exact Linux pidfd) and requires an exit-zero within the drain
deadline. A process observed already exited refuses even if its return code
was zero. The receipt records successful SIGINT request followed by reaping
with zero exit, not proof the signal caused that exit; process exit can race
the observation and signal request.
The timeout fallback may signal only that same process using its owned pidfd;
forced stop, late exit or unconfirmed reap always refuses. If startup or the
context body already failed, that exception remains primary and a fixed,
non-secret note records any additional cleanup refusal. If process custody
cannot be proved or the guest itself
disappears, outer Docker custody/cleanup is required, not stale PID, port, or
volume discovery. The adapter records only sanitized `bootstrap-ready.json`
and, after bounded reaping following a SIGINT request, `bootstrap-drain.json` under private
`/output`; it never exports PGDATA, passwords, DSNs, queries or child logs.
Those receipts label storage as private tmpfs and explicitly do not certify
database or persistent crash acceptance. The data vanishes with the capsule.
Enabling `fsync` on tmpfs cannot prove storage durability across host or
capsule loss; later persistence or failure-forensics validation needs a
separately reviewed isolated durable storage design, not a host bind added
here. The adapter does not recursively delete anything. PG temporary storage
is charged to the approved capsule budget.

The checked-byte loader, immutable contract/guest evidence, runner and host
receipt verifier are composed at source level. The four public owner APIs
exist; none have been invoked in the current chain. Real isolated qualification
still needs an approved runtime and must verify the role/ACL/default-privilege
and durability settings, bootstrap retirement, the one exact prebuilt test
and owned drain/reap on the same live cluster. Source, stage flags and process
metadata alone establish none of those runtime outcomes. Nothing here
authorizes testing or use on production.
