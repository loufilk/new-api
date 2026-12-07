# Plugin scheduled/refresh lifecycle repair (source only)

This patch is not a test result or a proof of all-process writer exclusion.
No tests, services, SQL, provider calls, or resource changes were run for it.

## Bound producers

Normal startup binds the scheduled-hook owner and a **separate** shared-refresh
owner before extension registration, plugin synchronization, or HTTP serving.
The four scheduler slots, key identity checks, disabled cooldown, and original
refresh singleflight key remain unchanged. Admission is counted before a
scheduled job waits for its slot. Refusal releases its slot/state; forced
queue cancellation restores the unhandled disable instead of consuming it.

Accepted scheduled jobs use the lifecycle work context with the existing
60-second hook limit, not the schedule/quiesce context. New work is refused
once the scheduled owner drains. A refresh singleflight leader obtains its
own admission before any refresh/SQL call, and remains counted until the
actual callback returns, even if all of its waiters have canceled. Existing
ordinary callers retain their still-valid-credential fallback behavior.

The refresh group continues to admit while already accepted HTTP/scheduled
producers drain, so a late first refresh by such a request is not rejected
solely because shutdown began. Only after the request gate and scheduler
workers join does shutdown close refresh admission and join that group.
Force cancellation reaches both groups; ordinary graceful quiescing does not
cancel accepted work. Panics produce sanitized failures supervised by the
main process, not successful empty credentials. Startup error paths also
cancel and join both groups before allowing explicit shared-pool closure.

## Bounded claim

Some legacy DB or notification calls ignore cancellation. Their owning
refresh/scheduler callback remains counted. If it does not join by the bound,
shutdown returns failure and does **not** explicitly close PG/Redis underneath
it. This is not evidence that the callback or its external side effect stopped.

This patch does not join unrelated legacy producers, notably asynchronous
`ProcessChannelError`/`DisableChannel`, credential-revoke tasks, or all plugin
exchange-key/cache flights. It does not establish cross-process writer fencing,
rolling-upgrade safety, durable task ownership, or the full gateway/admin/worker
split. It does not change billing, selection, credential policy, or schemas.

## Regression sources (not executed)

The new pure lifecycle fixtures cover immutable binding; accepted work through
quiesce; post-drain refusal; disabled slot wait force cancellation and state
restoration; scan refusal; nested first refresh during producer drain; a canceled
waiter with a still-active singleflight leader; sanitized panic supervision;
and startup cancellation versus an intentionally uncooperative callback.
Existing provider refresh/cooldown and PG18.6 integration suites remain required,
along with the full service/root race and startup/shutdown regression once the
owner authorizes execution. The new fixtures do not connect to any database.
