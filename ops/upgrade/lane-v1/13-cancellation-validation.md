# Never-dispatched cancellation: source-only, UNRUN

This private closed capability has no route, constructor, recovery worker or
live control switch. SQL12 retains CHECK(false). No tests, SQL, builds or services
have been run. All new fixtures roll back their entire isolated schema/data.

`Store.CancelBeforeDispatch` owns one outer transaction and returns a separate
cancellation receipt, never a consumption accounting event. State `lane_held_v1`
is sufficient only with the enforced one-way dispatch protocol and exclusive
trusted writers: transport cannot send before its fresh durable dispatch ACK.
Client disconnect, a timeout, lease expiry, lost ACK or simply asking to cancel
is NOT a no-delivery proof. Do not hook this method up to a generic request
cancellation handler. Actual sent/unknown/review/observed/settled states refuse.

The original owner and grant are locked; frozen identity, quote and absence of
terminal usage/settlement are checked. A unique immutable cancellation event,
exact grant delta and original owner's `lane_refunded_v1` transition are atomic.
The SAME grant receives the original hold; root wallet, Key, used counters and
funding allocation are untouched. Replay rereads the original immutable receipt
without another grant update. Stopped held-only grants may release; draining or
returning the entire grant remains a separate operation and separate proof.

SQL12 validates exact before/after snapshots and same transaction xid, has a
per-request PK and `UNIQUE(prepared_xid)` since zero-cost returns do not advance
spent. The shared terminal transaction latch prevents different request IDs
from mixing settlement/cancellation while retaining locks. It is trusted code
ordering protection, not protection against a privileged arbitrary SQL writer.
There is no claim of correctness for already-held arbitrary caller locks.

Added source-only cases: exact original identity and unchanged spent; default
and nested transaction refusal; held-only release, read replay, no new send,
no root/counter debit or credit; mixed terminal second request refusal; sent,
unknown, observed and review refusal; failed owner UPDATE rolls back grant and
receipt; direct terminal transition without its immutable receipt refused.

Still unverified: all compilation/execution; real independent outer COMMIT/lost
ACK, after-COMMIT cancellation and process crash; two-process dispatch-vs-cancel
races; competing grant/current-Key writers and restart. These are required in a
fresh dedicated loopback PostgreSQL fixture after the user releases the hold,
not waived by the rollback fixtures or static review. No runtime activation.
