# The independent clean-stream preflight (verifier only)

This is a standalone read-only proof verifier for one synthetic clean native
Chat exchange in the original managed Dot. It does not launch processes,
create a namespace, open a socket, acquire a lock, run SQL/Redis/Go commands,
create credentials, call the adapter, offer a request, or stop anything.
Running the file directly refuses. Nothing returned by this module authorizes
a launch. It is not a general gateway supervisor or benchmark.

## External owner and frozen inputs

Start from a pushed, independently read-back reviewed revision and tree,
descended from 3c81639bb09d6ba2a3e1a5051cf58738539b2feb. The future
launcher, source, binaries, native loaders and these proof checks must be
reviewed together. Owner approvals and SHA-256 pins come from outside the
run before use; do not compute an expected pin from the bytes being checked.
ReviewedStage/Ready/Offer carry bytes from these checks. They are not security
capabilities and must not be fabricated or used to skip a check.

* Use canonical UTF-8 JSON (strict integer/string/bool types, no duplicates,
  no trailing newline); exact keys are in the checks. Retain raw proof bytes
  and separate external before/after pins. Small documents are capped at
  64 KiB; opaque inventory evidence at 2 MiB each. sealed_member() reads a
  single 0400 regular evidence file from an already reviewed private dir FD,
  refuses aliases and compares extents and its external hash. It does not
  create an immutable snapshot or trust a digest that the runner minted.
  Copied sealed bytes cannot prove a pathname lease, an open-file lifetime,
  a held flock or that the measured facts are true. Only the independently
  reviewed owner/collector can attest those facts in the live fixture.
* Future artifact staging, after approval: lock the actual Go module graph
  and committed go.mod/sum files in the root, relaykit and tokenkit, prove
  hashes and file contents, then build from one clean exact source SHA.
  Use separate api_only/core_upgrade_qa Go 1.27.5 linux/amd64 CGO=0 binaries.
  Use a unique physical /tmp/newapi-chat-build-<run>/checkout and sibling
  artifacts/ root. The validated Go path is the absolute toolchain/go/bin/go
  under that build root. Both exact build commands pin executable bytes,
  cwd, argv and output path, and retain both after-build clean-tree
  observations. No output can be in the immutable checkout, even when
  ignored by Git. check_build_paths() checks physical roots and executable
  copy hashes; it is not a lease preventing later replacements.
  Pin the complete Go runtime closure, both process artifacts, compiler
  command/environment receipt, embedded build info and BuildIDs. Require
  explicit -pgo=off in argv and no selected profile seen in metadata:
  absence of the metadata flag alone does not prove the invocation.
  Pin actual PG 18.6 / Redis 8.8.0 / Python 3.12.16 exes and independently
  enumerate and review the loaded libraries, Python/aiohttp closure,
  PG share directory and helper inputs; keep full source and runtime proofs
  separately. No existing data directory or test account can be inherited.
* A future owner only: bring lo UP inside the separate private net/user
  namespaces, prove no other interface/route/socket and unchanged boot
  and time namespace, enforce seccomp, permanently clear capabilities and
  set NoNewPrivs before any app or controller execution. Verify exact
  same-UID baseline flock actually holds for the entire run. Measure tmpfs
  mount and reject nested mount aliases, symlinks and historical files.
  Use check_empty_paths() before initialization: a fresh owned
  /tmp/newapi-chat-supervisor-<12 lowercase hex> with private 0700
  home/tmp/cache/work/pgdata/redis/logs/evidence and tmp/new-api-body-cache.
  Keep outer evidence and checkout separate. Set HOME, TMPDIR,
  XDG_CACHE_HOME and cwd explicitly. Prove DB cache path override empty;
  Go startup can clean the default cache path even if cache is disabled.
  Require 1.53 GB plus 200 MB fresh start room, an early 180 MB fixture
  limit and external running guard at +200 MB and 1.45 GB hard reserve.
  This library checks snapshots, not live disk growth; do not launch
  without an independent timed monitor and bounded logs.

## Versioned clock evidence

The historical clean-native-chat-admission-v1 format still requires its
original positive time namespace inode and matching boot at every existing
stage; its capsules and offline tests are unchanged. New supervisors use
clean-native-chat-admission-v2 for stage, ready, ACK, capture observation,
adapter-result envelope, stop, stdout extent and final close. The original
adapter plan, capture files and verdict are not changed. Their hashes are
bound by the v2 envelopes instead.

For v2, do not select a mode in configuration and do not fabricate an inode.
The outer custodian and the isolated inner observer must independently read
their running kernel's genuine procfs /proc/config.gz and boot ID; preserve
the exact decoded config bytes, release, boot ID and actual positive namespace
inodes or the ENOENT of both time namespace paths. Only explicit
CONFIG_TIME_NS=y or '# CONFIG_TIME_NS is not set' in **identical**, bounded
decoded snapshots is admitted. Missing, malformed, duplicate, contradictory
or differently booted/configured observations fail closed. On a supporting
kernel, a hidden/unreadable/missing inode is a refusal, not a fallback. On a
verified disabled kernel, both probes must report ENOENT and the derived
kernel-global-monotonic proof has no inode. Never use /boot config, max
namespace tunables, an offset guess, wall clock or PID birth as a substitute.

Both observers must actually sample clock_gettime_ns(CLOCK_MONOTONIC) divided
by 1,000 with flooring. Only a separately approved outer custodian may issue a
fresh run-specific challenge and retain the independent pins for all six
original config, clock and IPC proofs. An approved inner observer attests the
own receipt/reply timestamps and a separate reply nonce; the custodian attests
send and receive. The same two nonces must appear in both original transcripts,
with outer send <= inner receive <= inner reply <= outer receive, positive
outer round trip <=250 ms, and initial observations no more than 2 s old at
completion. The passive parser does not create, read, or authorize any IPC.
For runtime the owner must prove the actual same-boot, isolated pipe and
CLOCK_MONOTONIC sources; a self-sealed transcript is not independent evidence.

At ready a separately trusted scoped collector must pin the live clock
observation for the four observed PID/birth identities: supervisor,
PostgreSQL, Redis and gateway. It re-observes each of the two procfs namespace
paths for each subject, without claiming to have executed a clock call inside
an application process. Both layers require the same derived clock domain,
and readiness cannot precede the completed handshake. The custodian approves
the original live observation digest separately, not just the ready manifest
that names it. The offer ACK freezes that matching ready clock pin plus the
domain. Capture-observation and stdout collectors and the lifecycle owner
stamp their original evidence in that same verified domain; the adapter
check envelope and final seal explicitly bind it and the ready clock pin.
A mode, claimed scope, transcript or pin mismatch refuses the run. Future
live samplers and externally authenticated custody remain prerequisites,
not delivered by this verifier.

## Checked phases, not a runnable recipe

1. stage() checks the out-of-band stage pin, exact readback identity,
   namespace/bootstrap and hold-lock evidence, the Go no-PGO build receipts
   and runtime binaries/inventory anchors. The future owner must obtain
   these observations independently, not emit expected constants.
2. adapter_receipt() checks independently captured and pinned ready proofs
   before constructing the existing adapter's exact admission JSON. The
   future sampler must observe real listener inodes / pinned direct child
   identities (PID, parent, birth time, UID, netns, exe) on fixed 127.0.0.1
   ports 56561, 56562 and 56563, no other listeners; optional IPv6 ::1 on lo
   is allowed but no IPv6 listener. Pin the gateway PID, birth, executable
   and actual fd 1 inode of a fresh dedicated stdout pipe from spawn. The existing adapter
   alone may own 56564. Foreground PG and Redis, tagged app explicit migrate
   once then seed, then tagged gateway explicit serve/master in speed_first;
   pin loader dependencies and all env/exec/open FD provenance. Read the
   actual database, options, queue and synthetic identities, never use
   dashboard seed, campaign or arbitrary inputs. A missing Redis group is
   not zero; a readiness ping does not prove worker delivery. Fixture proof
   contains its SHA and typed synthetic IDs, never key or fixture bytes.
3. check_one_offer() requires a separately owned ACK pin. The ACK binds
   stage, independently measured ready, exact plan, boot ID/time namespace
   and its own monotonic acknowledgment timestamps. Require ready <= ACK
   <= current < planned offer, with <=120 s lead since ready, and only
   clean. The launcher must use the existing unmodified adapter as the
   sole issuer and source, without retries, another request or load.
4. verify_close() requires ACK <= adapter started < offer. Read all three
   pinned original adapter parts, reconstruct the known source frames and
   independently check complete downstream SSE events, cumulative UTF-8
   marker and nonce, wire IDs, stop, usage, [DONE], write and EOF times.
   Compare the entire recalculated verdict and offer-relative milestones
   to the separately pinned check() result; do not accept a success flag
   on its own. No-conversion means exact native ID. The client wire-body
   hash remains an original observation; the adapter stores framed events,
   not the raw HTTP entity, so this does not recompute transport bytes.
5. Bind a separately witnessed post-capture monotonic observation to the
   successful adapter close pin and require it after both client EOF and
   successful source write_eof. No stop request can precede that observation.
   Match each normal stop/exit to the exact owned PID and birth in gateway,
   Redis, PostgreSQL order; external observer verifies no TCP listeners.
6. Read the complete separately pinned gateway stdout bytes (at most 1 MiB).
   Its separate extent receipt ties the same PID/birth/executable and fd 1
   pipe inode to an independent no-gaps offset-zero-to-EOF capture, opened
   before ready and EOF observed after the gateway stop request, never
   merged with stderr. Collect separately, fail on truncation and retain
   privately, not in a user-facing log. Parse only the pinned normal Gin
   layout. Count every candidate POST to the route before checking ID/status
   and require one exact path, gateway header ID, 200 and numeric local peer.
   Final external close pin covers all receipts and monotonic observations.
   These byte checks do not attest the collector's pipe custody or read real
   gateway logs themselves, run check(), isolate services, or imply a wallet
   debit, worker dispatch, release compatibility or capacity gain.

Still missing: independently reviewed executable namespace bootstrap,
pinned raw inventory/Go build and live sampling, spec-compliant restricted
launcher/monitor/lifecycle implementation, external acknowledgement and
final custody handoff. No commands in this guide can launch a fixture. The
included offline test source uses only fabricated proof inputs. It should
be run only after independent review and an authorized exact checkpoint
readback; no real account, service, dependency download or build is a
prerequisite for that offline suite.
