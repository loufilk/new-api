# Passive process and listener evidence (offline only)

This QA module takes already-collected bytes and bounded typed projections.
It cannot read procfs, sample a clock, open a socket or pidfd, signal or
start a child, enter a namespace, drain a pipe, run a probe, mint an
attestation or write evidence. Its direct CLI refuses. It is not wired
into the adapter, supervisor or campaign.

## Input contract

Use match(scope, registry, before, after, first, last) only after an
independently trusted owner attests the source and lifetime of the inputs
below. Matching is conditional on that custody, not evidence of it.

* Scope contains the approved v2 clock domain from the separately
  verified clock gate, numeric net, user, PID and mount namespace inodes,
  and nonroot UID/GID. Its canonical clock reference is a hash of the
  checked domain, not a clock sample. All captures and table windows
  must already be timed in that same approved CLOCK_MONOTONIC domain.
  Accept true readlinks for net/user/pid/mnt. For an enabled time
  namespace, time and time_for_children must have the actual positive
  inode in the approved domain. Only the independently admitted
  disabled-kernel domain may use actual ENOENT (integer 2) for both time
  paths. Missing, EACCES or invented zero has no fallback.
* The registry is exactly supervisor, postgres, redis and gateway. For
  each, supply the original owned PID, starttime field 22 (birth ticks,
  not monotonic time) and distinct custody token for the original held
  pidfd. No arbitrary PID discovery here. Verify direct parentage of
  all three children, and actual birth/state of the recorded supervisor.
  The future holder must establish the original pidfd/child relationship,
  keep that same descriptor alive across all snapshots and observe actual
  not-readable/unexited poll results before and after each subject read.
  A reused PID, disappeared process or same token asserted in a JSON
  report cannot stand in for an actual held descriptor.
* Each subject snapshot brackets complete stat/status/readlink/FD
  observations with those pidfd poll timestamps. Stat uses the final
  closing parenthesis: do not split a process name on spaces or earlier
  parentheses. Require a single PID procfs view, consistent PID/PPID
  and PID namespace, ordinary running/sleeping state, all four UID/GID
  identities matching scope, zero caps/tracer, NoNewPrivs and seccomp
  mode 2. Mode 2 does not prove a filter policy. FD projections are
  (number, bytes) pairs: a successful readlink of socket:[inode], or
  an explicit <non-socket> classification from a successful readlink.
  A failed/missing readlink cannot be classified as non-socket. Do not
  include unrelated file paths or copy raw records into shared reports.
* First and last are complete numeric /proc TCP/TCP6 table views for
  the recorded supervisor and approved net namespace. A separate
  collector may read an approved owned subject's view; subject PID/birth
  is not the reader's PID. Collect separate actual measurements in
  a serial chain: all before-guard intervals, then first and last TCP
  table windows, then all after-guard intervals, all within 250 ms.
  Every interval must have positive width and cannot overlap or reuse
  another observation interval. An end timestamp can equal the next
  begin timestamp only between two distinct positive-width intervals.
  A subject's read timestamp falls inside its own guard interval.
  Identical raw stat or TCP bytes on two actual reads are allowed; two
  copies of one observed window are not. These inequalities cannot
  establish measurement truth or detect a falsely renamed copied read:
  the future custodian must verify the distinct acquisitions.
  At both snapshots require exactly the three 127.0.0.1 IPv4 listener rows for
  ports 56561/56562/56563, no IPv6/wildcard/extra listener, identical
  positive socket inodes and scope UID. Each must be observed on exactly
  one unchanged FD of only the intended owner role, never a second
  descriptor or role. This covers pre-offer or post-capture only; the
  adapter's temporary upstream listener 56564 is deliberately not
  admitted here. Non-listening rows are not counted as listeners.

## Limits and what remains unproved

The parser checks table headers and bounded row/field formats instead of
silently dropping malformed/lost rows. A LISTEN row must retain all 17
kernel fields for the reviewed Linux 6.18.64 x86_64 profile. The tail
validates a positive signed-int reference count, a fixed 16-character
lowercase hex pointer field (including the normal masked zeros), two
unsigned-long timing fields, two unsigned-int values for ACK and cwnd,
and a nonnegative signed-int Fast Open limit. A row ending at the inode
even with LF is incomplete. Non-listening states such as TIME_WAIT use
different layouts and are not held to the listener width. This check is
based on the original Dot's observed self-net format without recording
endpoints and the pinned kernel formatters:
[IPv4](https://github.com/gregkh/linux/blob/fd7cfd39c88596fec816639ad83cbf3e9d316372/net/ipv4/tcp_ipv4.c#L2760-L2796)
and [IPv6](https://github.com/gregkh/linux/blob/fd7cfd39c88596fec816639ad83cbf3e9d316372/net/ipv6/tcp_ipv6.c#L2084-L2133).
Caps: stat 8 KiB, status 16 KiB / 128 records, each TCP table
128 KiB / 512 rows, each FD list 1,024 entries.
A returned Owner tuple contains only sampled role/PID/birth/FD/inode/port.
No real syscall, physical namespace topology, process executable hash,
mount/route policy, listener continuity between snapshots, stdout pipe,
actor attestation, signatures, or DB facts are established. Extra
non-listening rows are not proof of a quiet or contained network.
Same-UID mutation, transient unobserved activity and an untrusted
collector cannot be ruled out by matching bytes.

The future owner must independently pin the actual raw snapshots and
clock windows from scoped procfs, prove no truncation or skipped FD reads,
retain original descriptors with PID birth and procfs/namespace identity,
and attest ordering and FD observation completeness outside the run.
The separate collector and startup/reap/probe/capture lifecycle still
need independent review. These fabricated tests may run offline only
after checkpoint authorization and dual readback; they do not qualify
any application or live fixture.
