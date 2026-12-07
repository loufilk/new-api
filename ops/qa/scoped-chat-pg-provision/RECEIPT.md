# Scoped PG18.6 one-run receipt receiver

Source only. A guest summary, exit zero, a saved artifact, or a source-only
contract receipt cannot prove one actual successful test and a clean close.

This module implements strict bounded evidence decoding and exact Go wrapper
marker observation, without subprocess, SQL, service or launcher action.
It will not establish no egress, provisioning, runtime accounting, or
independent custody by itself. No project runtime imports are added.

## Contract for launcher and runner owners

Do not call this verifier on the old presence-only evidence. There is no
fallback for legacy receipts, fixture skips, fake static JSON, child truncation,
partial phases, or a prior receipt for the same candidate. Existing launcher
has not been modified in this slice and its execution must remain held.

1. Before creating a container, the reviewed launcher generates 32 random
   bytes as a **nonsecret fresh public run binding** encoded in lowercase hex.
   Record this exact run_id independently in live launcher state, fixed
   admitted guest invocation, capsule-host.json and capsule-guest.json.
   It is not a provisioning credential or authorization. The host must prove
   exclusive ownership of freshly reserved evidence paths; replace neither
   old files nor another run's stage. Do not obtain the expected run ID from
   the success receipt. Provisioning nonce/password remain separate and
   must never leave the private runtime environment.
2. The runner's provision-receipt.json is the strict
   newapi-scoped-chat-provision-receipt-v1 packet in _runner_binding.
   Require matching run ID and exact SHA-256 of all guest receipt bytes;
   approved contract/candidate/tree/image and reviewed schema, runtime
   inventory, PostgreSQL and Go test binary hashes; ordered
   roles→read_runtime_oid→schema→seal→runtime_readback and one verified
   outer marker. Emit only after bootstrap child closure, wrapper exit zero
   and no timeout/cancel/truncation, test descendants gone, and definitive
   owned PG reap without forced stop. Any separate failure packet makes
   success impossible. No environment, SQL, psql output, DSN or nonce goes
   into the receipt. A complete report does not attest why a postmaster
   exited: the parser explicitly returns pg_stop_causation_proven=False.
3. Guest marker capture must be bounded before retention. Scan complete
   lines with observe_test_marker: exactly
   scoped_chat_external_e2e_wrapper_verified_v1, not the child's inner
   marker, pretty-printed prefix, Go PASS alone, a duplicate or truncated
   prefix. Combine with genuine exit status and owned descendant observation.
   Discard the private raw output instead of logging it or attaching it to a
   receipt. The module cannot independently run or observe a test.
4. Host passes fresh **independently measured** host_observation, not a JSON
   packet read back from the guest. Exact fields: identity from the owned
   immutable-ID Docker inspection and checked mount (run_id, container_id,
   image_content_id, staging_identity); started_monotonic_ns,
   observed_exit_monotonic_ns, deadline_monotonic_ns; and live
   state=exited, pid=0, exit_code=0, oom_killed=false,
   timed_out=false, cancelled=false, forced_stop=false,
   identity_revalidated=true, staging_unchanged=true, absence of any
   runner-failure.json and cleanup_mode=remove-exited. Require that
   observation, including the final inspection returning exited, occurs
   strictly before the live deadline. The receiver has a 300-second maximum
   representable budget; it does not expand the launcher's actual approved
   configured budget. If timeout/cancellation/forced cleanup occurs, no
   acceptance. Normal removal must actually succeed against the already
   stopped, verified container, not just be planned.
5. Host bounds each read and verifies evidence file ownership/type/mode and
   exact private directory custody using no-follow single-open reads and
   no further writers. Pin and load this module from the exact immutable
   stage bytes, not an uncontrolled import. Loader passes approved raw
   contract bytes + independently approved digest, raw pinned lifecycle
   inventory and all three exact receipt byte strings to
   validate_completed_run(...). That function cross-checks identities,
   digest bindings, exact field types and role/task result shape. It is
   not a replacement for the existing stage/app verification or the actual
   Docker, PG, wall time and pipe observations.

pgdata_storage=private-tmpfs and persistent_crash_acceptance=false are
non-negotiable in this fixture. No result here can claim crash durability,
production readiness, 3000 RPM, acceptance of other tests or authenticated
remote execution. The receipt receiver has no execution authority or side
effects. Ten authored source-only test cases use fictional hashes/identities;
**none were run**. No script, renderer, SQL, build, network, listener, production
or push was used to create this source checkpoint.
