# Fixed scoped Chat PG18.6 sealing source

This is preparatory **source only**. No installer, subprocess, SQL execution,
listener, renderer, tests or network were run. No primary runtime entrypoint
imports this code. The independently reviewed owned-cluster runtime and the
launcher remain hard-disabled pending a complete handoff/decision.

Fixed roles are initially all NOLOGIN and have no elevated privileges. The only
preexisting login is the newly created private bootstrap account. Role creation
is transactional; creation of the dedicated database is a separate autocommit
statement. No adoption/repair/retry of a partial cluster. The bound guard insert
carries the live runtime OID and fresh nonce, never caller-supplied SQL literals.

Never feed these fragments to psql against a standalone/equivalent host. The
complete source must tie the phases to the same owned process and independently
observed system identity, attest actual PG18.6 catalog/ACLs, and close bootstrap
before passing any restricted credentials to the fixed in-capsule test.

## Fixed phase API for the future owned-child adapter

`seal.py` provides actual target-specific PostgreSQL 18.6 statement plans,
true-bind serialization and strict readback parsing. It intentionally has
**no subprocess or SQL driver**. Nothing runs on import and no activation path
calls these functions. The current provision CLI still refuses.

| Phase | Fixed session and order | Expected output |
| --- | --- | --- |
| `provision_roles(system_id)` | Fresh owned TCP PostgreSQL, maintenance DB `postgres`, private bootstrap role. Match literal endpoint/system identifier/role, PG18.6, durability, no other client/unexpected schema/cross-DB objects before DDL. Create 3 partial-purpose NOLOGIN roles in transaction, then dedicated DB via separate autocommit DDL. | none |
| `read_runtime_oid(system_id)` | Same postmaster, dedicated DB, bootstrap, separately requalified RO connection. Query real role OID, don't infer it. | one decimal OID |
| `schema_transaction(...)` | Same dedicated DB/bootstrap; verify next to first mutation and compare live runtime OID. Owner via `SET LOCAL ROLE` rather than membership; exact reviewed immutable DDL, guarded options and marker, one interception extension. Fixed grants and effective ACL/catalog/emptiness checks; only then complete installation. | none |
| `seal_transaction(...)` | Recheck durable schema+ACL+empty state in dedicated DB. Set installer and bootstrap NOLOGIN, clear passwords and all elevated flags. Verify observed role flags and membership, commit, fully close bootstrap child. | none |
| `runtime_readback(...)` | A different, sole active restricted runtime connection to that same postmaster and dedicated DB. Check roles again, original guard catalog/hash/denials and invoke exact generation 1 guard with nonce bound. Roll back. | exactly one redacted JSON row |

The runtime guard acquires the original `FOR SHARE` row lock and therefore
cannot run in an explicit READ ONLY transaction. Its verification transaction
has only fixed read queries/assertions and always rolls back. It grants no
writing to the runtime and is not a replacement for the original test.

The only future consumer is a reviewed controller that invokes those phases
in exactly that sequence **within one freshly created and externally proven
none-network capsule**, with `127.0.0.1:56565`, no socket or host fallback.
Verify actual /proc postmaster identity, PID lifetime, listener inode,
data-directory inode and current net namespace before and after *every*
phase; compare the control-file system identifier inside *each* relevant
session. The owned bootstrap HBA must allow only 3 fixed TCP combinations:
maintenance/bootstrap, dedicated/bootstrap, dedicated/runtime; no wildcard
databases, roles, IPv6 or Unix fallback. Bootstrap authentication is further
permanently cut off by the final role update. If PG18.6 refuses bootstrap
self-demotion, abort: NOLOGIN-only fallback would not meet this reviewed
postcondition. This still requires real confirmation after the save-before-test
gate; no SQL assertion here implies runtime success.

### Trusted input handoff contract

- Verify the complete immutable source/PG/runtime inventory and approved
  capsule contract *before* the first process action. Verify exact approved
  artifact SHA-256 and separately anchored `provision.validate_artifact` body
  and all24 source pins. The future authority controller must do this before
  passing the resulting plain artifact to `schema_transaction`; the latter's
  guard hash and SQL checks are not themselves an admission path for arbitrary
  caller JSON. Do not accept a user-supplied DSN, role, port, PG command, fixture
  source, JSON receipt or callback. Avoid any generic `exec_sql` interface.
- `psql_invocation(phase, owned_passfile_fd)` renders only pinned psql18.6
  argv and **complete replacement** env with literal target and
  `PGSSLMODE=disable`, no .psqlrc, service, inherited password, fallback or
  connection string. Use its exact encoding. FD refers only to a newly owned,
  single-entry mode-0600 private regular passfile, rewound then unlinked. Pass
  only that explicit FD. A later integration must actually validate FD type,
  ownership, inode and permissions, cap stdin/stdout, apply process timeouts,
  preserve stderr redaction, and close/reap child/FD on every exit.
- `_bounded_psql` renders private plan bytes to a short-lived pipe, never an
  evidence file or command-line argument. Never log or include it in a
  diagnostic: the `\\bind` lines contain secrets. Pinned psql 18's extended
  protocol binds values, not interpolated SQL; the original guard bytes are
  stored as transaction-local hex-bound text and PostgreSQL's fixed DO block
  quotes them as a single literal. The guard OID and nonce are directly
  bound. The SET output is intercepted by `\\gset` then unset. A nonzero
  exit, timeout, incomplete output or uncertain COMMIT is irreversible refusal
  for this cluster, not continued progression, role repair, retry or adoption.
- Actual closure requires successful prior phases **and** independently closed
  bootstrap/install sessions and owned process still alive. Accept the only
  readback via `parse_runtime_receipt`, compare to the independently read OID,
  system identifier and process/launcher evidence. Provide only the runtime
  DSN/identity/nonce to the lifecycle's exact fixed `SealedIdentity` and use
  its restricted test environment. Preserve provenance and sanitized receipt,
  never plaintext credentials, nonce, full SQL/DSN or stderr. The private
  bootstrap secret/FD must not be inherited by the test.
- The current helpers produce no runtime receipt on disk, claim no successful
  authorization and have no access to an existing DB. Live SQL qualification
  still must check psql `\\bind`/FD behavior, PostgreSQL catalog ACL semantics,
  permission refusal (especially NULL-only options, ledger lock privileges,
  no runtime guard read and role demotion), source-derived exact DDL and
  owner/closure evidence. Then invoke the pinned true Go fixture once while
  the owned process lives, wait for drain/reap and prove exact result.

`test_seal_static.py` contains 13 authored pure regressions. **None were run.**
A passing parser/plan cannot replace the real catalog, rollback or one-time
dispatch/settlement fixture. No new masking, approval, database operation,
production path or push was added.
