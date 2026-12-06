# Independent outer-COMMIT fixture (SOURCE ONLY, UNRUN)

`TestBillingLaneV1OuterCommitRecoveryPostgres` is a new source-level regression
definition. It has **not been compiled or executed**. Do not count it as a passed
database, fault, performance or production-activation gate.

After the coordinator releases the current test hold, run only on an owned,
fresh, disposable loopback PostgreSQL 18.6 instance. The existing model TestMain
must receive `TEST_MODEL_POSTGRES_DSN` and checks loopback and PG version. The
database name and dedicated role must both begin `newapi_lane_fixture_`; use
literal loopback, `sslmode=disable` and no fallback host. The opt-in must be
`TEST_LANE_OUTER_COMMIT=isolated-real-commit`. Use the exact pinned candidate
source, standard durability, and the narrow Go test selector
`^TestBillingLaneV1OuterCommitRecoveryPostgres$` with `-count=1`.

Unlike the earlier rollback-only fixtures, this commits schema and synthetic
funding/owner/settlement rows. It refuses existing grants or account/ledger rows.
It does not delete its evidence, drop a database, reset a table, or roll the whole
exercise back. Supply a new disposable database to rerun. The fixture alone
removes the closed-schema constraints in that empty database; delivered schema
files still retain their activation seals. No production route is enabled.

The opt-in guard runs inside TestMain **before** opening GORM or its initial
AutoMigrate. It parses the actual PGX destination, forbids TLS/fallback hosts,
uses a normalized startup-parameter allowlist and reuses that checked pool.
Before any DDL it checks real database/role identity, database ownership,
absence of superuser/create-role/create-DB/replication/bypass-RLS privileges or
role memberships, absence of non-system relations, and no other client in the
database. Both pinned sessions recheck durability. The operator must provision
the dedicated role and empty isolated database, and must not grant that role
access to production. The guard verifies this target's ownership and role flags;
it does not enumerate CREATE privileges or ownership in every other database.
Never supply a production role or tunnel. No opt-in leaves the existing
test-suite behavior unchanged.

Two pinned physical connections have independently checked backend PIDs and
fixture session settings. The writer uses real database/sql transactions; the
reader verifies persisted rows after each outcome using a different session.
The one-shot shim at COMMIT either returns the actual result, actually commits
then withholds its acknowledgement, actually commits then cancels the original
context before the facade returns, or rolls back before COMMIT and rejects it.
No fake SQL or monetary rows are substituted.

Cases check exactly one outer transaction, no receipt on ambiguous/error paths,
original-ID readback, a single immutable settlement/cancellation event, exact
grant conservation, no extra root-wallet/Key movement, and changed-generation
rejection. Cancellation before entry acquires no transaction. Lost cancellation
ACK returns the hold to the same grant once, never to the root wallet.

The deterministic ACK shim is **not** a real network disconnect or killed
process, and the fixture sends **zero** upstream requests. It does not establish
provider billing bounds, distributed authorization fencing, dispatch-vs-cancel
races, crash recovery, Redis projections, throughput or latency. Those remain
separate later acceptance cases. Retain the raw Go output and committed fixture
database alongside the exact candidate SHA when execution is permitted.
