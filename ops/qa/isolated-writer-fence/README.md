# Isolated writer-generation fence source

**Not executed. Not a production migration or rollout gate.** Only two synthetic
relations are protected. Never apply `setup.sql` or `cutover.sql` manually or to
NewAPI databases; they contain fixture-only password placeholders. The tagged Go
harness owns installation after checking its explicit dedicated test environment.
No application path, lane credential switch, real wallet, owner or ACL is changed.

## Future explicit acceptance

After the owner lifts the current testing pause, separately provision an empty
throwaway PostgreSQL **18.6** Linux cluster, on literal loopback, with durable
settings unchanged. The only ordinary cluster roles must be `postgres` and a
superuser LOGIN `newapi_writer_fence_bootstrap`; the latter must own one database
named `newapi_writer_fence_` plus 16 lowercase hex characters. No other ordinary
databases, objects, client connections or memberships may exist. Default PG roles
and their built-in-to-built-in memberships are permitted. Non-core extensions and configured preload libraries are rejected; separately prohibit external packet/audit capture in this disposable fixture. `max_prepared_transactions` must be zero. Independently record its
system identifier from this **new** instance, not by querying an unknown DSN.
A loopback address alone is not proof of isolation (a tunnel may point elsewhere).
The operator must own and fence the disposable cluster itself and its port.
Require password-authenticated loopback pg_hba rules (not trust); synthetic
passwords must be verified by PostgreSQL, not just supplied by the client. No
external packet, supervisor, SQL-debug, audit, or loader capture may be enabled.
The pg_stat_activity check is only an instantaneous check, not proof of exclusive
cluster ownership throughout the run.

The harness is excluded without `writer_fence_qa`. It requires these explicit
values and rejects inherited `PG*` variables, including credential/service files:
- `NEWAPI_WRITER_FENCE_QA=1`
- `NEWAPI_WRITER_FENCE_EXCLUSIVE_CLUSTER_ACK=disposable-empty-exclusive-cluster`
- `NEWAPI_WRITER_FENCE_SYSTEM_ID`: separately recorded decimal identifier
- `NEWAPI_WRITER_FENCE_DSN`: explicit `postgresql://` URL, bootstrap username,
  synthetic password, literal `127.0.0.1` or `::1`, explicit port and exact
  database; the only query parameter is `sslmode=disable`.

A future command is `go test -tags writer_fence_qa ./ops/qa/isolated-writer-fence
-run '^TestIsolatedWriterFenceSessionGeneration$' -count=1 -timeout=90s` (one line).
Do not run it during the current pause. Do not write a DSN/password into a report,
command log, artifact or Git. The new role passwords are random in-memory values,
not environment values or durable application credentials. PostgreSQL stores their synthetic password verifiers; plaintext is not written to files. The guarded installation suppresses built-in parse/rewrite/plan debug and statement/error/sampling logs before role creation, but cannot certify external capture. No automatic destructive
cleanup/retry occurs. Retain the synthetic database for inspection and destroy the
entire disposable cluster only under its separate lifecycle authorization.

## What the source attempts to test

The guard verifies exact version, cluster/database/login identity, no existing
user objects/roles/memberships/client sessions, non-recovery mode and disabled 2PC
before DDL in the same pinned transaction. Catalog resolution is pinned to pg_catalog at startup and before the first
inventory query. The observed server port must match the explicit direct port. A NOLOGIN owner controls the qualified
private schema; old/new LOGIN identities are bound by OID to immutable generations.
A BEFORE STATEMENT trigger, marked ALWAYS, checks `session_user` (not mutable
`current_user`), then holds `FOR SHARE` on the gate through transaction end.
A monotone compare-and-swap holds `FOR UPDATE`, switches exactly to the nominated
next identity and inserts one receipt in the same transaction. Receipt immutability
is enforced against ordinary writer roles by ACL, not against a superuser or the
NOLOGIN object owner acting through administrative privileges.

Planned executable cases include: old admitted transaction blocks transition;
lock timeout leaves the old generation; old preopened/reconnected sessions are
denied after transition; inherited/SET ROLE and SECURITY DEFINER paths cannot
substitute identity; INSERT/UPDATE/DELETE/TRUNCATE are denied by the exact generation guard, not a generic ACL failure, on both relations;
a pre-cutover REPEATABLE READ snapshot must serialize-fail (40001), rather than use the old gate; matching receipt
replay returns the exact expected generation and altered/backwards/NULL replay fails; admitted new writes remain.

## Explicit missing proof

This is **not** application funding, usage or per-request billing integration.
It cannot stop an old process sending a request it had already authorized. The
fixture does not establish Redis/worker/egress drain, live privilege inventory,
revoked supervisor credentials, loss of COMMIT ACK, prepared-transaction recovery,
role drop/recreate/OID reuse, partitioned/foreign/view DML, DDL owner bypass or
production-compatible rollback. A superuser/owner can disable the protection;
real writers must never possess those powers. Two synthetic relations do not
prove coverage of all production financial/control paths. Gate row SHARE/MultiXact
cost is unmeasured; no throughput or latency claims. Stock im.22 is not authorized
as a post-lane rollback writer. Unknown installation/transition outcomes must be
quarantined and independently read back, never retried or reversed blindly.
