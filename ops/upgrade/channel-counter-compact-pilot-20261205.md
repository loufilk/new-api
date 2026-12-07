# Ordinary channel counter compaction, source-only fixture

This proposal changes neither settlement callsite, authorization, wallet,
original Key, receipt, ledger, user counters, async work, PostgreSQL parameters,
nor startup. The helper is absent from normal builds. Its explicit build tag
and temporary-table guard permit an isolated differential test, not an
operator toggle, production rollout or safe fallback.

On the recoverable ordinary wallet text path, the authoritative owner and
wallet locks remain held during the channel-counter update. The old channel
operation locks one row then executes a separate UPDATE. The test arm tries one
PostgreSQL statement with a materialized locked row, allowed predicate and a
count of UPDATE RETURNING. A saved round trip is a hypothesis, not measured
latency or proof of less contention. The original user mutation still runs
first. Missing and previously deleted channels remain successful. Zero delta
or invalid channel issue no channel SQL. The signed comparison uses an inclusive
bound; its arithmetic does not overflow. In GORM v1.31.2, SQL NULL read into a
fresh Go int64 behaves as zero. The comparison follows that, while the raw UPDATE
leaves SQL NULL unchanged. SQL errors propagate; a found and allowed channel
must update exactly one row, including when a row trigger suppresses a write.
Any error means roll back the encompassing transaction, not retry or fall back
inside the same partial transaction.

A DML CTE requires UPDATE permission and can fire statement-level UPDATE
triggers even for missing or overflow rows, unlike the old path. RLS, rules,
custom ORM hooks, atypical relation and column types, and changing schema or
roles are not assumed equivalent. Before any service hookup, certify the exact
trusted plain table, unique immutable bigint id, nullable bigint counter,
privileges, absence of incompatible statement triggers/rules/RLS/hooks, and
transaction isolation in a controlled versioned schema. The test neither
certifies the application database nor introduces a runtime capability.

## Deferred verification (not run)

Provision a **separate, disposable PostgreSQL 18.6 process/cluster with private
PGDATA**, containing only the empty fixture database and its restricted owner
role. An empty database on a shared cluster or a loopback socket is not
isolation. The operator must record that the exact process/cluster is disposable,
has no proxy, tunnel, external dependency, or shared/session preload libraries,
before attesting below. The fixture role cannot read all preload settings, and
must not receive extra privileges to do so. The test checks visible local
preloads. Never use existing application databases, Redis, upstreams or billing
credentials. Use the `newapi_cc_fixture_` prefix followed by
1–24 lowercase ASCII letters, digits or underscores for both database and role,
and 16–32 of those characters after the same prefix for its synthetic password.
Leave durability enabled and use a literal loopback PostgreSQL URL with explicit
port and exactly `sslmode=disable`. No inherited `PG*` variables or service
DSNs. This fixture does not use the model package's TestMain. It verifies the
actual server and client addresses, port, role, settings and empty database and
session in the same rollback-only transaction on the pinned connection before
any synthetic temp DDL.
Only after separate authorization to run tests:

```sh
TEST_CHANNEL_COUNTER_FIXTURE_OPT_IN='isolated-temp-pg18.6' \
  TEST_CHANNEL_COUNTER_OPERATOR_PREFLIGHT='recorded-disposable-cluster-no-preloads' \
  TEST_CHANNEL_COUNTER_PG186_DSN='<disposable-loopback-PG18.6-DSN>' \
  go test -tags=newapi_channel_counter_pilot ./e2e/channelcounterpilot \
  -run '^TestCompactChannelCounterDifferentialPG186$' -count=1
```

This is not a lock interleaving or financial owner proof. Before wiring,
verify same-schema concurrent update/delete/serialization, foreground and
recovery with PG18.6, Redis8.8.0 and local simulated upstream, actual-zero
refund, original Key and receipt consistency, cancellation/rollback/replay
and per-ID accounting. Same-condition A/B must measure lock/transaction and
gateway latency, first-attempt outcomes, and drained ledger reconciliation.
