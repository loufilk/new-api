# Optional user auth-cache hydration ownership

This source seam covers only the existing `gopool` callbacks scheduled after a
successful database read by `GetUserGroup`, `GetUserSetting`, and
`GetUsernameById`. The default owner is nil. No main, runtime, environment or
hot-switch binding is provided. This is not a production cutover procedure.

An isolated integration must install the owner before **any** producer starts;
it cannot adopt work already queued, and must not be replaced or removed. At
shutdown, stop admission and join HTTP, WebSocket, recurring and any detached
producers of these three calls before invoking `Drain` with an independent
bounded context. Registration precedes the original `gopool` scheduling call.
The owner joins both scheduling and the asynchronous callback; it does not
change concurrency, rerun work, wait in the reader for database or cache I/O,
or preempt work when a waiter is canceled. Late admission skips only hydration
after a successful authoritative database read and makes the trial sticky
unclean. Never use an earlier clean observation as evidence against a producer
that can submit in the future. A panic remains visible to the original caller
or executor panic policy, and also invalidates the observation.

The three callbacks still execute unmodified publication bodies. Their chain
ends at `readUserPermissionAuthority`, the row-locked read and Redis authority
reconciliation; there is no nested application `gopool` submission. Sync
publishers for permission and credential mutation are unchanged. The cold read
passes a five-second context to the DB transaction and a child two-second
context to the Redis claim and apply steps. Normal Redis initialization enables
context deadlines. These client contexts are not guarantees of scheduling,
driver cleanup or remote command completion within those wall-clock times.
An expired drain wait does not release ownership; closure of shared pools
cannot be justified by that wait.

Successful join means only that accepted local callbacks returned. Their
existing logs, tolerated Redis publication failure and fail-closed revision
fences are unchanged. Successful cache publication, an acknowledged remote
write and inactivity of all other old-credential producers are distinct facts.
In particular the owner covers neither non-durable refund work nor its nested
quota updates. A clean result does not establish a safe credential rotation.
