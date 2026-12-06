# Offline fixture capsule (source only)

This optional Linux-only launcher is **not authorized to execute during the
implementation pause**. It does not wire scoped reservation into normal startup,
make a deployment, or qualify the current candidate. No capsule/container,
external probe or provider request was run to prepare this source.

The existing native `run.sh` binds synthetic services on host loopback, but
does not isolate the application's other network clients and workers. The
single-capsule launcher starts that unchanged harness with Docker's
[none driver](https://docs.docker.com/engine/network/drivers/none/). All test
processes (including PostgreSQL, Redis, mock, bootstrap, gateway, its workers
and load driver) use the same fresh private loopback. There are no host
port mappings, host sockets, shared networks, extra containers, or fallback to
the native launcher. The permitted fixture ports remain 56561–56564; they do not
collide with host services or another fixture's distinct private namespace.
Do not attach any network, host namespace, or additional process/container to
an active capsule.

## Inputs to provision and approve separately

- A verified local Linux Docker Engine/CLI with the none network driver,
  nonrecursive bind mounts and an enforced seccomp filter; use a nonroot invoking user
  with existing permission on the fixed local Docker Unix socket. The socket
  is used by the host launcher only and never mounted. No alternative remote
  engine, build or pull is attempted. Use a trusted, scrubbed host command
  environment; the launcher cannot defend against an operator-supplied shell
  startup hook or a daemon that lies about the effective configuration.
- A previously loaded, operator-reviewed Linux tooling image resolvable by its
  exact repository digest and containing Bash, both `python3` and `python`
  (3.11+; the latter must import pinned aiohttp), Git, curl, OpenSSL and
  required shell utilities. No image is supplied or presumed approved here.
  Do not substitute the app-only release image or install tooling at run time.
- A private immutable staging snapshot (not a live workspace or home
  directory) containing only the reviewed synthetic inputs: `source/` is the
  clean, complete, non-shallow exact Git checkout, including credential-free Git metadata;
  `runtime/` contains the previously verified toolchain layout expected by
  `run.sh` (Go, PostgreSQL 18.6 and Redis 8.8.0); `artifacts/gateway` and
  `artifacts/seed` are the exact pinned executables, with optional
  `artifacts/bootstrap` for the existing upgrade leg. No actual provider,
  customer, deployment, proxy or payment configuration, credentials, reused DB
  state, environment file, local socket, symlink, hard link or nested mount.
  Do not use worktree metadata that points outside staging. Stage regular-file
  equivalents of any toolchain links if supported; do not silently skip files.
  Pin and review the source and toolchain before supplying these inputs.
  The launcher verifies the exact invocation file (canonical
  `BASH_SOURCE[0]`) as well as the staged source copy.
- A separate, canonical, empty-child-capable evidence parent owned by the
  invoking nonroot application UID, mode 0700. The launcher reserves a new
  private run directory. The QA image must permit that numeric UID/GID to run
  the toolchain, including initdb, without privileged initializers. The
  launcher drops all capabilities and sets no-new-privileges. Runtime bind
  inputs are read-only and nonrecursive; the fresh evidence child is the only
  writable host bind.

The separately approved `contract.json` in staging binds the raw manifest
bytes; supply its lower-case SHA-256 from the reviewed out-of-band release
record, not from whatever file is currently at that path. It is a digest pin,
not a signature. If signed approvals are used, verify the signature and
trusted operator key separately before passing the digest. The JSON fields
are exact:

- `format`: `newapi-core-offline-fixture-v1`.
- `image`: fully resolved repository name followed by `@sha256:` and its
  64 lower-case hex digest; no mutable tag.
- `source_sha`, `tree` and `binary_sha`: full 40-hex source commit, tree
  and gateway source revision. `version`: exact gateway version including
  `+g` plus the first twelve characters of its revision.
- `cpus` (1–32) and `memory_mib` (1024–65536) are integer budgets that
  must remain the same between baseline and candidate. Swap is not added.
- `bootstrap`: null or an object with exact `sha` and `version` using the
  same revision/version form; its executable is part of `files`.
- `files`: one map entry for every regular staged file except
  `contract.json`. Keys are normalized relative paths under `source/`,
  `runtime/` or `artifacts/`; values are `{"sha256":"…","mode":"0755"}`
  with the exact bytes digest and octal mode of that file. Include the actual
  harness and launcher in the manifest. Entries must be ordinary files with
  one hard link; their modes and digests are checked, with no implicit files.
  The exact runtime tool executables must be included. Filesystem device
  checks do not identify a same-device bind. No host child mount or socket is
  allowed: verify the staging path out of band; the actual container binds
  are checked as nonrecursive and private, and guest mountinfo must show only
  the exact bind pair with no descendants under either. The staged tree must
  remain immutable on the trusted host throughout. Host/guest checks do not
  protect against a privileged host changing the staged inputs, reconnecting
  the capsule, replacing the daemon, or attaching a different process to it.

## Future approved invocation and evidence

Only after explicit owner approval, pass the three launcher arguments: absolute
staging directory, absolute private evidence parent, approved manifest SHA-256,
with both `QA_RUN_AUTHORIZED=yes` and `QA_OFFLINE_FIXTURE_AUTHORIZED=yes`.
The root filesystem is read-only; a private /tmp tmpfs is not a host bind.
The launcher verifies the effective noninteractive entry/arguments, no daemon
logging driver, exactly the two bind records, privileges and network before
starting the capsule. The capsule checks its own interfaces, routes, mount
records, UID/capabilities, and presence of a seccomp filter before invoking the
original harness. It does not identify the filter's actual policy. Missing or
mismatched local tooling, runtime compatibility or exact metadata stops the
run; no host fallback. This launcher passes only the fixed clean harness
environment: the default workload and reservation mode, plus the manifest's
optional bootstrap identity and resource limits. Host workload knobs,
reservation targets, caller secrets and other overrides are not forwarded.

Host and guest capsule receipts are sanitized locally. The pinned `none`
daemon log driver prevents a configured daemon log sink from forwarding raw
container output. Raw runner records, including generated synthetic Key
material and diagnostics captured via local attach, remain in private
evidence or logs; there is no upload or
external export command. Verify the paired receipts and exact profiles
separately: the existing formal comparator does **not** yet read them. A
container exit or capsule receipt does not prove accounting, performance,
release safety, or any currently unexecuted acceptance result.
