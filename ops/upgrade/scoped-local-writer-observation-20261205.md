# Isolated local writer observation (source only)

Normal startup and the earlier immediate-refund constructor do not select this
constructor. No environment flag, routing gate, model lane, credential, migration
or production process is enabled here. The constructor is for a fresh explicitly
isolated process only, before HTTP, extension registration or any writer starts.
It cannot adopt old gopool jobs. The isolated constructor prepares the durable
refund, legacy refund and authentication-cache hydration owners and wires their
callbacks before publishing those three registrations in one atomic operation.
An occupied slot rejects the entire installation without changing any existing
owner. The individual installers and the refund-pair installer still work for
their original scopes; an installed owner cannot be replaced or uninstalled.
A failed scoped attempt still requires discarding that process, not falling
back, retrying or serving. Generation is immutable and nonzero but is a local
label, never a PostgreSQL identity or writer fence.

Startup uses the same model lifecycle registrations and SQL as ordinary code,
with only periodic batch observations attached. Serial, once-only startup is
required. `InitBatchUpdater` and any direct batch caller are outside this scoped
manifest and must not be used. No callbacks are retried or inlined. Ordinary
nil-owner code still takes its original path. The shared registry does not
merge the owners' responsibilities: durable refunds retain their receipt and
recovery path, legacy refunds retain their existing callback and cache-child
behavior, and hydration owns only the derived authentication-cache callbacks.

After original HTTP admission, registered workers and WebSocket joins, the
same independent 30-second cleanup bound is used for the additional-producer
stop/join callback, legacy refund roots and their Redis children, immediate
durable refund callbacks, user cache hydration, metrics, and one final observed
batch/data flush, then profiler cleanup. The additional-producer callback is a
caller obligation, not proof of completeness: identify all extension tasks,
custom entrypoints and detached producers and actually stop/join them first.
Previous batch uncertainty persists across empty batches. Late work or unknown
outcomes reported by an owner during its individual drain phase, explicit
invalidation, panic, repeated shutdown, worker errors or timeout invalidate the
local observation. This is a sequence of phase observations, not an ongoing
watch: legacy-refund or hydration work arriving after its drain has returned
need not propagate to the root observation. Immediate-refund work rejected
following its seal keeps its durable recovery record; a completed local phase
neither counts that record as settled nor proves that no such records remain.
A caller's incomplete producer inventory is not made complete by these checks.
Uncooperative I/O may outlive the waiter; shared resources stay owned and no
final fallback flush or retry occurs.

Failed startup invalidates the scoped observation and keeps the existing
ten-second budget to stop and join registered startup workers and plugin
refreshes. It refuses explicit shared-pool closure and does not run normal
finalization or seal the three owners piecemeal. The isolated caller
must discard the process. This refusal does not account for all writers or
prove that all pending callbacks or durable refunds finished. A live startup
must wait for a fully qualified failed-start path and producer inventory.

Even a clean local observation does not prove later callback silence and makes
scoped `Shutdown` return false deliberately,
so a generic caller does not close shared pools. This code does not certify
remote acknowledgements, per-request refunds or settlement, global queue
integrity, old queue saturation, historical lost increments, another process,
outbox delivery, or an external writer/SQL role fence. Pending keys are checked
without exposing IDs, only after claimed producer join. A failed source batch
is not repaired. No generation transition or funds are released.

Authored regressions cover all-or-nothing three-owner registration, conflicts
with each existing owner, repeated attempts, callback order, failed phases,
cancellation, explicit invalidation, propagated panic and no pool-close
approval. They have not been run for this source change. After integration,
record and verify the candidate commit on the development branch before
authorized tests. Combine isolated `api_only` checks with genuine
PG18.6/Redis8.8.0 producer closure, failed-start/shutdown faults and per-request
accounting evidence. Local callback tests do not qualify ordinary startup,
separate gateway/admin/worker roles or a production rollout.
