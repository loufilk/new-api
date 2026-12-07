# Billing settlement recovery: local worker lifecycle slice

Source base: `cf3d08cf2d68de9154b3d30cc87b301ad4afb9f4`.
Only the existing master settlement scheduler is replaced by a shared local
runner. The slave return and all other runtime registrations stay unchanged.
This is a first worker-separation slice, **not** independent-role deployment or
cross-process settlement ownership.

## Unchanged normal behaviour

- The existing master registers the same named worker in the application's
  `lifecycle.Group`. It starts after two seconds, with no immediate pass, and
  waits two seconds after each complete pass. A single per-process registration
  prevents accidental duplicate local starts. Parent group rejection is not a
  readiness or join success.
- Each accepted pass calls the existing `RecoverBillingSettlements` with
  32 rows and the same eight-second work-context deadline. Its at-most-four
  concurrent operations, per-operation five seconds, joins, cache refresh,
  projections, post-cancellation failure metadata and safe logging are not
  changed. The pass still uses the original stored terminal wallet/Key owner;
  this change does not add refund/replay, task, lane or unknown-usage handling.
- The safe pass error message and cancellation distinction remain unchanged:
  a pass error while the parent work context is live is reported; forced
  parent-work cancellation does not add that generic log. A pass error does not
  stop later ticks. Panics still reach the same parent-group supervision.

## What the local seam can and cannot prove

`stopScheduling` rejects later pass admission for this registration. It does
not cancel the current pass or stop other workers. Parent quiesce reaches the
local schedule, and only the parent's existing `ForceCancel` controls the
parent work context. An admitted pass is synchronous; the local `wait(ctx)`
reports joined only after it and the periodic loop return, including any tail
that outlives cancellation. The observer must supply a non-nil context with a
finite deadline; a nil or deadline-free observer is rejected even if already
joined. A waiter timeout does not certify completion or change custody. For a
valid bounded observer, an actual completed result wins over a concurrent
expiry. A terminal local failure remains observable after joining. The
last pass's reportable failure bit is distinct from terminal worker failure.

This is a private process-local lifecycle seam; normal application shutdown
still uses the enclosing Group and the existing HTTP, provider-refresh and
refund drain ordering. No separate process, second real worker, route, new
role, environment variable, permission, health endpoint, lease or database
schema is introduced. A local join is not authority to close shared pools,
start another writer, or claim the old node is stopped. A future split needs a
separately reviewed fenced ownership and old-process coordination protocol.
No callback from unrelated workers was moved.

## Verification boundary

Added pure injected-callback source regressions for exact timing/limit,
duplicate/late admission, local stop, parent graceful and forced drain, wait
expiry versus actually joined tail, recoverable pass failure and parent panic
supervision. They do not execute the real billing pass; a future service package
run still needs its existing isolated test setup. No test, application start,
build, SQL, benchmark, deployment or push was run for this source unit. This
patch does not qualify a production upgrade or claim a performance gain.
