# Scoped Chat provisioning capsule launcher

**Source only. Never executed, tested or qualified in this change.** There is
currently no registered approved image, approved complete staging contract or
implemented/qualified inside PostgreSQL lifecycle. The inside provisioner
checkpoint deliberately refuses before database work. This is not a claim that
an isolated cluster exists, that schema installation passed, or that any
accounting/upgrade/performance acceptance passed.

`launch.py` owns only the host boundary. It does not run any command from an
input manifest, accept a database address, create SQL, select credentials,
install Docker, pull/build images or fall back to host execution. It requires
the existing trusted `/usr/bin/docker` and the fixed local
`unix:///var/run/docker.sock` daemon. Neither is available by default. Access to
that daemon is a separately reviewed prerequisite; this source neither grants
it nor adds anyone to a privileged group.

## Fixed interface, deferred until the integrated run is authorized

The Linux host runs `launch.py` with the trusted interpreter's `-I -B` flags.
The host CLI has exactly three positional arguments: canonical staged snapshot
directory, separate mode-0700 evidence parent owned by the invoking **nonroot**
UID, and separately approved complete contract SHA-256. Authorization requires
`QA_SCOPED_PROVISION_AUTHORIZED=yes`. No shipped contract/digest is trusted.

The `contract.json` object has exactly these keys:

| Key | Contract |
| --- | --- |
| `format` | `newapi-scoped-chat-pg-provision-v1` |
| `image` | Preloaded, operator-reviewed `repository@sha256:<64 lowercase hex>` |
| `source_sha`, `source_tree` | Exact reviewed source commit and tree, 40 lowercase hex each |
| `cpus` | Integer 1–32, fixed for the approved run |
| `memory_mib` | Integer 1024–65536, fixed for the approved run |
| `files` | Complete relative filename → `{sha256, mode}` map |

`files` includes every file except `contract.json`, including the launcher,
inside `provision.py`, `artifacts/base-source.json` and
`source/ops/qa/scoped-chat-pg-base/source-manifest.json`. Allowed roots are only
`source/`, `runtime/`, `artifacts/`; the inside validator further narrows which
artifacts it consumes. Staging is a credential-free exported snapshot, **not a
Git working copy**. Git metadata, known credential files, symlinks, hard-linked
files, special files, write bits for any user, foreign devices and nested
mounts are refused. The only entry modes are `0400`, `0444`, `0500`, and `0555`.
`contract.json` and staging directories must have no write bits too. The
approved manifest ties exported bytes to the source commit/tree; those strings
are not an independent Git tree recomputation.
No scanner can prove that arbitrary allowed source files contain no secrets:
the operator must review the exported snapshot and the exact manifest first.

The host stage must already be the **whole** root of a dedicated read-only
`squashfs` or `erofs` mount, with both mountpoint and filesystem read-only. An
ordinary writable filesystem, `chmod` alone, or a read-only bind of writable
storage fails. The launcher does not mount, chmod, copy or mutate the snapshot.
The trusted operator must keep that immutable backing image and path unchanged
and inaccessible for replacement by other actors from before container
creation through removal. The launcher compares the mount identity during
staging verification, before create/start, while the capsule runs, and before
declaring success. The guest must see the intended underlying filesystem,
device and root inode. A privileged or compromised host that can replace or
remount the backing medium or falsify evidence is outside this guarantee.

The current contract pins files by digest, not by a cryptographic signer.
Supplying a self-created hash is not independent approval. There is no image
or contract allowlist update, implicit approval, variable entrypoint, shell
command, daemon destination, provider endpoint or SQL target switch here.

## Effective boundary and evidence

The host creates a fresh private output child and an empty Docker client config.
It sanitizes the client environment, inspects the **already local** image and
rejects declared volumes or exposed ports. Creation uses `--pull never`,
`--network none`, same numeric nonroot UID/GID, all capabilities dropped,
no-new-privileges, read-only root, private IPC, no healthcheck, no daemon logs,
256 PIDs, fixed CPU/RAM and no additional swap. Only two host mounts exist:

* staged input → `/fixture`, read-only, nonrecursive, private propagation;
* fresh evidence → `/output`, writable, nonrecursive, private propagation.

`/tmp` is private noexec/nosuid/nodev tmpfs, not a host bind. There are no host
ports, sockets, devices, supplemental groups, host namespaces or external
network. The effective created-container settings and exact entrypoint are
inspected **before start**. Unexpected fields fail closed rather than be fixed
in place. The guest verifies effective UID/GID, zero capabilities, active
seccomp, no-new-privileges, only loopback, no non-loopback routes, exactly the
private expected mounts. Its trusted bootstrap first hashes bounded launcher
bytes against the host-passed pin, compiles only those bytes, then uses that
verified code to recheck the complete immutable snapshot and approved
manifest. It does not import unverified staged source or bytecode.

The guest separately hashes and compiles the exact fixed provisioner bytes and
invokes that compiled program as `__main__` in the same isolated interpreter
with bytecode disabled. The fixed CLI semantics are:

```text
/usr/bin/python3 -I -B /fixture/source/ops/qa/scoped-chat-pg-provision/provision.py /fixture/contract.json /output
```

Its environment has fixed PATH/HOME/locale/timezone plus
`QA_SCOPED_PROVISION_AUTHORIZED=yes`, `QA_APPROVED_CONTRACT_SHA256`,
`QA_SOURCE_SHA` and `QA_SOURCE_TREE`. No inherited PG, Docker, proxy, provider,
cloud or payment environment reaches it. The inside program still must verify
the approved contract, own a fresh PG18.6 lifecycle, install least ACLs and seal
its independent receipt. The capsule does not substitute for those checks.

Host/guest/exit boundary receipts are distinct from `provision-receipt.json`.
An exit-zero and that file's presence **do not certify its contents or database
acceptance**. The final trusted receipt schema/semantic verifier is pending the
inside lifecycle implementation. The provisioning-only process budget is 180
seconds; this launcher is not the 30-minute load harness. Before create it
records an unguessable name and separate random custody label, exact image and
content ID, manifest and bind paths in private `create-intent.json`. If create
fails, times out, or is interrupted before returning an ID, the name is used
only for a read-only lookup. Automatic removal requires a complete 64-hex ID,
exact name/label/image, and the same effective isolation profile. That profile
is rechecked by immutable ID before deletion. A recovered object is never
started. The launcher never removes by name/port or deletes evidence or a host
database. If the daemon is unreachable, create is delayed past the lookup,
custody cannot be proven, or cleanup fails, keep the intent and any receipts
for independent review; an object may remain. SIGKILL, host loss, or a lying
or compromised Docker daemon cannot be made safe by this script alone.

## Not performed

No Python invocation/import/test, image inspection/start, renderer, build, SQL,
network request, production operation or remote push was performed for this
source slice. Only source inspection, `git diff --check`, Git commits and
private recovery packaging are permitted before the final approved checkpoint.
Independent exact-diff review plus future denial-path and guest-isolation tests
remain required before any capsule run.

## Same-run evidence acceptance (authored, dormant)

The launcher is checked in with OUTER_ACCEPTANCE_ENABLED=False. Runtime
qualification and approval remain mandatory; source import or structural
agreement does not authorize execution. No Docker command, guest invocation,
script, SQL, test, renderer, build, listener, network operation or push was
run for this source checkpoint.

The approved manifest now pins receipt.py and lifecycle-runtime.json in
addition to the original launcher, provisioner and schema. The host reads the
manifest, verifier source and inventory from the exact immutable stage;
original bytes and digests are retained, not reconstructed from mutable JSON.
The host compiles only the bounded, digest-matched verifier bytes and never
imports the verifier from a working-directory module or cache. None of this
relaxes the original nonroot, no-egress, mount, exact image or no-pull checks.

Before create, the host separately mints a nonsecret random run ID and seeds
the one fixed 180-second absolute monotonic deadline. The same approved argv
contains that run ID, deadline, host time namespace identifier and a run-bound
digest of the host boot ID, not the raw boot identifier. Guest requires the
same boot/time namespace, proves its immutable mount identity and must have
at least 90 seconds remaining before it enters provisioning. This rejects a
late start and provides room for the runner's own test/PG drain reserves;
it does not guarantee work will finish within the remaining time. A guest
timeout, changed namespace, missing identity or final inspection after the
deadline cannot be a success. Only this loader passes the fixed
__scoped_chat_capsule_launch__ mapping into the SHA-checked provision program.
QA_RECEIPT_RUN_ID and QA_OUTER_DEADLINE_MONOTONIC_NS merely corroborate that
handoff; they are not a second authority path.

The host and guest receipts each contain the fresh run ID. Guest computes
the digest of the exact bytes it put in its exclusive mode-0600 file. The
same run ID appears in the runner's sealed result which binds those bytes,
contract and reviewed artifacts. The host does not take the expected run ID
from a guest file. An exit-0 container plus presence of two receipts is no
longer a success path.

On completion the host re-inspects the same immutable container ID and full
configuration, records the observed clean exited/PID-zero state before the
deadline, and requires successful ordinary removal by that exact ID. The
verified host and guest raw receipts and redacted provision result are read
only once per acceptance through the fresh private evidence directory after
removal. Reads are bounded; linked, aliased, replaced, foreign-owned, insecure,
partial or contradictory files are refused. The host compares its exact
original receipt bytes, rechecks the immutable stage, and sends the resulting
three byte packets and independently observed terminal/cleanup facts to the
pinned receipt verifier. Only verifier success before the deadline creates
the host acceptance receipt. The failure cleanup path still re-attests the
owned ID and may forcibly remove that owned container to preserve isolation;
no such path can create a success observation.

A clean verified local exit does not claim to know why the child stopped; no
external-host or malicious-admin attestation is claimed. PGDATA remains private
tmpfs; durable crash/reboot acceptance and production readiness are not part
of this proof. The bootstrap, in-capsule runner, real PostgreSQL/catalog and
approved immutable OCI/runtime closure still need independent qualification.

The checked guest parser snapshots the fifteen inherited operands into locals
before any provisioner argv reset. Both digest pins, all four immutable mount
operands and the candidate triple are always checked from those locals. The
original argv is replaced only after the verified receipt/environment/main
handoff has been prepared. Source regression criterion: the final provisioner
argv assignment has exactly three fixed elements and is immediately followed by
exec of the checked program; no later positional access to launcher argv exists.
