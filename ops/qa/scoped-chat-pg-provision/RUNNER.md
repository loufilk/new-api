# Same-capsule scoped Chat fixture runner

**Source only, hard-disabled, unqualified and unexecuted.** The guarded
launcher, guest entrypoint, fixed owned PostgreSQL/psql adapter, runner and
receipt verifier are composed in this source tree. The provision CLI has a
fixed checked-byte call path but refuses before using it. The four runtime
gates stay off. Do not remove a gate merely to run a smoke test.

## Required owned installer interface, not arbitrary SQL

The guarded exact checked-byte launcher/provisioner supplies verified modules,
approved outer manifest, validated schema artifact, an independent 64-hex
run ID in the guest receipt, and a shared absolute monotonic deadline.
`OwnedPostgres.scoped_install_context(outer, lifecycle, work_end=...,
pg_drain_end=...)` owns one new PG18.6 child and all bootstrap secrets, and
independently checks the capsule evidence. It does not expose a generic
SQL runner, passfile, bootstrap credential, PG target, executable, caller
command or arbitrary callback to the coordinator.

`install_sealed_runtime(validated_artifact, provision, seal, work_end=...)`
is implemented as guarded source. Within one owned live postmaster it executes
exactly the five reviewed phase plans in order: `roles`, `read_runtime_oid`,
`schema`, `seal`, `runtime_readback`. Each phase uses only the exact pinned
psql invocation and sanitized output in [SEAL.md](SEAL.md). Actual bounded
private passfile-FD transport, exact SQL stdin pipes, deadline-aware drain,
live `/proc` ownership checks before and after each phase, irreversible
refusal on ambiguous outcomes, and psql child cleanup belong to that sole
owner. It returns the verified restricted `SealedIdentity`, exact runtime
readback and the closed phase tuple **after** sealing and disconnecting
bootstrap. This runner never reads `_secret`, constructs a generic DSN or
passes raw SQL. The API exists; its PostgreSQL behavior is not yet qualified.

`verify_runtime_custody()` returns the same observed owned `(pid, system_id)`
before and after the test. After exiting the context, `sealed_drain_observation()`
must independently prove the same owned postmaster was reaped after the
requested SIGINT, with zero exit and no forced stop. A context exit alone or
PID lookup does not prove drain, and clean reaping does not prove causation.

## Fixed fixture and cleanup

- Use the exact `runtime/tests/scoped-chat-original-pg.test` approved digest,
  opened as a readonly single-link regular executable and rehashed by FD.
  Execute only that FD with the exact test selector/args and restricted
  runtime environment. No shell, commands, test arguments or alternate path.
- Read separate stdout/stderr with nonblocking capture bounded to 64 KiB
  each. Never persist raw bytes; stderr is discarded. After zero exit, use the
  same manifest-pinned `receipt.observe_test_marker` parser as the receipt
  contract. It requires one exact complete
  `scoped_chat_external_e2e_wrapper_verified_v1` line and refuses standalone
  `FAIL`, CR, NUL, missing/duplicate markers and incomplete framing. Overflow,
  timeout, errors and cancellation also refuse before acceptance.
- Keep the directly spawned test PID un-reaped for ownership verification.
  Retain its exact pidfd and require a fresh process group and session with
  the same reserved ID. The trusted prebuilt test's nested child inherits this
  session. Before acceptance require an observed empty session aside from the
  reaping leader and no adopted children beyond the original owned PG child,
  checking under a single-threaded Linux child subreaper. Recheck children
  again after reaping. Failure cleanup can signal only the exact unreaped
  child's process group and never uses enumerated PIDs as targets. Uncertain
  remnants are not certified gone; the isolated capsule's owner must remove
  the capsule. Seccomp/pidfd/subreaper/`/proc` compatibility is unqualified.
- All stages share a monotonic cap of at most 165 seconds, additionally
  bounded by the independently handed-off outer deadline. Reserve five
  seconds for fixture reap, 17 for PG drain/reap, and three for final evidence.
  Do not start a 60-second test if that budget cannot be reserved. The owner
  uses the same absolute work/drain caps for each utility and SQL
  call; these are not independent additive timeouts or permission to retry.

## Redacted evidence boundary

`provision-receipt.json` is intended only after the observed same-cluster
install/seal, exact fixed test and child/session checks, and owned PG drain.
It binds source commit/tree, image, run ID, approved manifest and guest
receipt SHA, runtime inventory/schema/PG/test file SHA, the five phases and
the fixed outer proof. The separate `runner-failure.json` has no success
or cleanup certification and no raw output/DSN/password/nonce. Guest and host
source now bind the same run ID, deadline and receipt bytes. Host acceptance
also requires an independently observed successful exit, no unknown/failure/
timeout/cancel/OOM state and removal of the proved owned capsule. That host
path has not run; mere file existence or an exit code is insufficient.

PGDATA remains private tmpfs. These process/source/financial-fixture checks
do not establish persistent-crash or production qualification. No execution,
tests, build, listener, SQL, renderer, network or push occurred in this slice.
