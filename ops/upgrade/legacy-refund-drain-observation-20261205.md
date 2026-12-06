# Optional observation of legacy refund callbacks

This isolated source seam only observes the existing asynchronous fallback in
`BillingSession.Refund` after its reservation, partial delivery, finalization,
task, durable owner, and replay guards. The durable refund operation and its
executor are unchanged. Default startup has no owner and still submits both
the refund and any Redis quota callback through the original `gopool`.

The fallback still attempts the funding refund, the applicable subscription
supplement adjustment, and the applicable Key refund in that order. The Key
refund still submits its guarded Redis update before adding its ordinary batch
entry or attempting its direct SQL update. This seam does not change existing
error handling, logging, retries, zero/negative-quota behavior, SQL predicates,
cache miss behavior, or the model result returned to the caller. It does not
add a retry, order completion of the asynchronous update against SQL, or wait
for Redis before returning the model result. Settlement is not observed through
this seam.

## Observation boundary

A future isolated caller would install the owner before starting any
producers. Installation is one-way and cannot adopt queued work. Stop and join
all producers before sealing their root submissions, then bound the wait for
both refund roots and their existing Redis cache children. Registration is
before the original scheduling call. A root accepted before seal can still
enqueue its child while it runs. A genuinely late root, or a child submitted
outside its root, is still sent through the original executor and makes the
observation permanently unclean. No legacy callback is dropped, replaced by
synchronous work, canceled, or replayed by the observer.

The owner counts active scheduling calls and callbacks separately. This
includes a callback that finishes before its scheduler returns, or is queued
without yet running. A scheduler panic cannot prove the callback was never
queued; the callback remains outstanding and the wait remains bounded. Failed
funding, subscription or Key operations, failed cache results, and abnormal
unwinding mark the observation uncertain without newly recording identifiers,
amounts, or error payloads. A waiter timeout or cancellation neither releases
ownership nor changes what the callback does. An observation can only describe
activity up to that instant, never the absence of future producers.

## Not a credential cutover

A local join cannot prove persistence of a queued legacy SQL update; the
ordinary batch source seam is independent and has no production owner. It
cannot prove a remote Redis command was acknowledged, a legacy funding plugin
did not start work of its own, the final charge or refund matches the ledger,
or old sessions and inherited PostgreSQL privileges are fenced. No release or
role switch can depend on this observation alone. No startup, shutdown, or
deployment wiring is included.

The source fixtures cover independent scheduler/callback ownership, a child
queued after its admitted root is sealed, late work execution, sticky errors,
and an ambiguous scheduling panic. They have not been run. When authorized,
add an isolated PostgreSQL 18.6 / Redis 8.8.0 check for unchanged fallback
ordering, original funding and Key ownership, zero replay, pending batch
entries, and lost replies. Role handoff additionally needs producer closure,
durable per-request reconciliation, and a same-candidate credential-fence
exercise before it can qualify.
