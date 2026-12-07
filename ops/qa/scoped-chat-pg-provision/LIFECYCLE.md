# Single-capsule lifecycle contract (source only, not runnable acceptance)

This contract closes the intended handoff between the single reviewed outer
`launch.py` and inside `provision.py`. It does not create an alternative launcher,
a SQL driver, a PostgreSQL distribution, or permission to run tests. Current
provisioning remains refused. No SQL, process, test, build, or network operation
was run while preparing this source.

The complete approved outer contract must pin `lifecycle_contract.py` and
`artifacts/lifecycle-runtime.json` as ordinary single-link files. Python `-I`
does not put the entrypoint's sibling directory on `sys.path`: provision must
verify the fixed absolute file against that contract and explicitly load that
path. Do not add cwd, PYTHONPATH, user site, PATH-search, or a caller module name.

The runtime inventory must independently bind an immutable approved OCI image,
reviewed dependency closure, PostgreSQL 18.6 tools and complete lib/share trees,
and an exact prebuilt test artifact from the candidate source commit/tree.
The only package is `./e2e/billingrecovery`, build tag
`scoped_chat_original_pg_qa`, selector `^TestScopedChatOriginalPGFreshHold$`.
The identically named model-package test is not a substitute. No compiler or
package manager is run by the capsule; a binary digest and build provenance
must be approved before admission. This source provides no real artifact hashes.

The one capsule must survive the whole sequence: inventory verification,
fresh initdb, owned postmaster, fixed reviewed schema/guard/ACL installation,
sealed live identity, installer disconnected, restricted exact test once,
drain, owned postmaster termination/reap, fixed redacted receipt. Any error
enters drain; no retry of initdb, installation or test, and no replacement
cluster or second capsule. The parent must not declare success on provisioner
exit or delete the capsule before test/drain completes.

A state record is sequencing evidence only, never independent proof of OCI,
permissions, server identity, process ownership or accounting. The future
runtime adapter must inspect these independently and hold the original process
handle; a numeric PID or a copied receipt is not sufficient authority to signal
or connect. No process signaling, SQL calls or runtime adapter are implemented
here. Missing integration/artifact/capability means refused, not test passed.

## Exact runtime file admission

The inventory format is `newapi-scoped-chat-lifecycle-v1`. It carries only
`image`, `source_sha`, `source_tree`, integer `postgres_version_num=180006`,
`runtime_files`, `dependency_review_sha256`, and `test_build`, alongside `format`.
The outer manifest pins this JSON's exact bytes; it also pins the dependency
review as `artifacts/lifecycle-dependency-review.json`. No approval digest is
shipped here. The outer launcher's approval is prerequisite; this validator
must not authorize an arbitrary outer dictionary supplied by a caller.

Required staged paths:

```
runtime/pg18.6/bin/initdb
runtime/pg18.6/bin/postgres
runtime/pg18.6/bin/pg_ctl
runtime/pg18.6/bin/psql
runtime/pg18.6/bin/pg_isready
runtime/pg18.6/bin/pg_controldata
runtime/pg18.6/lib/<reviewed complete closure>
runtime/pg18.6/share/<reviewed complete closure>
runtime/tests/scoped-chat-original-pg.test
```

Executables must be mode `0555`; libraries/data `0444` or `0555`. Entries are
nonempty single-link regular files, no symlink or executable search. Every
runtime file is included exactly once, all bytes and modes pinned by the outer
contract. Current safety bounds are 256 MiB per file and 2 GiB total runtime
bytes. Validation rejects larger artifacts instead of silently omitting them.
The image's immutable digest covers `/usr/bin/python3`, its standard library,
OS and dynamic loader. Dependency review must bind the actual image and all ELF
interpreter/NEEDED/RPATH dependencies, architecture, libc and PostgreSQL share,
locale and extension resources. Hashing one arbitrary lib file does **not** prove
that closure; no closure/build provenance or approved runtime image currently
exists in this contribution. Extensions are not enabled just because their
bytes appear in the package.

`test_build` pins package `./e2e/billingrecovery`, tag
`scoped_chat_original_pg_qa`, compiler `go1.27.4`, exact candidate source commit
and tree, fixed binary path and SHA, and exactly this argument array:

```
-test.run=^TestScopedChatOriginalPGFreshHold$
-test.count=1
-test.parallel=1
-test.timeout=60s
```

The approved artifact must be independently built from that package/tag/source
and have build provenance reviewed. Labeling arbitrary bytes with those strings
is not proof. The already existing test intentionally spawns its own restricted
child from `os.Executable` with its fixed 45-second inner timeout; this is not a
second dispatch or a permission to change the entrypoint. The fixture's real
mock count and per-request accounting assertions remain the authority.

## Adapter boundary and lifetime

`validate_inventory(raw, approved_outer)` validates relationships between pinned
inputs. `verify_runtime_files(root, approved_outer, raw)` repeats the byte/mode
checks from actual files using no-follow open and inode metadata comparison.
Both require the launcher's privately owned **read-only** staging mount; they
cannot prevent mutation in a caller-writable tree or attest namespace custody.
No executable is run by either function.

`SealedIdentity` accepts only the independently observed new-cluster system ID,
DB/runtime/control OIDs, generation 1, private random 32-byte nonce and password,
and the owned literal-loopback port. It builds a new allowlisted environment,
never merges inherited variables. It does not contain installer credentials.
The non-secret type deliberately suppresses representation of all fields.
The values still need the existing original PG preflight; this data class alone
cannot prove provenance or synthesize permission to connect.

`CapsuleSequence` checks the exact intended order only. A future runtime adapter
must bind each transition to actual evidence:

| Transition | Required independent observation |
| --- | --- |
| inventory-verified | approved contract hash; image ID; private mount/UID/netns/FD/capability checks; all runtime bytes/modes and dependency review |
| fresh-owned-cluster | new exclusive data directory; fixed verified initdb then postmaster; original process handle, starttime, namespace and control-data identity; PG 18.6 and durability |
| schema-acl-installed | one strict fixed source-derived install transaction; no old data, no adopted service, no generic migration; exact owner/role/guard grants |
| live-identity-sealed | system/DB/login/control OIDs and fresh nonce independently read back; role memberships/privileges/catalog checked; source and guard hashes match |
| installer-disconnected | installer/bootstrap logins disabled; privileged sessions closed; no extra client; restricted runtime only |
| test-started-once | exact prebuilt test bytes rechecked; exact selector and fresh allowlisted environment; no caller argv/DSN; start once only |
| test-terminal | child exit and restricted fixed assertion result observed; timeout/cancel is failure, never retry |
| draining | wait boundedly for own test child and DB work to finish; no new test or new cluster; preserve first failure |
| owned-process-reaped | shutdown only the original process handle after ownership revalidation; wait/reap it; never kill a PID obtained solely from a file or port |
| closed | sanitize bounded results; no pending owned processes; preserve allowed evidence, never publish secrets/raw driver logs |

Any failed transition enters drain without retry. `contract_receipt()` always
says `source-contract-only`, `runtime_verified=false`, `acceptance=not-run`, even
when a source-level state machine traverses all stages. It cannot manufacture
PASS. Actual execution, if later implemented and qualified, needs a separately
reviewed runtime receipt instead of changing this contract fixture into proof.
`require_runtime_adapter()` unconditionally refuses. The current provisioner
must continue to refuse until that fixed adapter and its prerequisites exist.

## Static regression source and unverified gaps

`test_lifecycle_static.py` contains **unrun** cases for missing/extra inventory,
wrong image/version/source/build/package/selector, writable modes, duplicate
JSON keys, unpinned bytes, linked files, illegal state transitions, test reentry,
first-failure preservation and secret-free receipts/env. Its synthetic files
are dummy text, not executable PostgreSQL or Go artifacts. None prove runtime,
SQL, network isolation, buildability, successful accounting or complete upgrades.

Required later work remains: independently approved actual image/artifacts and
closure/build provenance; fixed native process/SQL adapter; same-capsule
integration source review; save/push/readback per owner before authorized tests;
then actual PG18.6 same-request accounting and failure/drain tests. Missing
OCI/permissions/resource duration is a blocker, not grounds to use host-local
PG, Windows, production or a different endpoint.
