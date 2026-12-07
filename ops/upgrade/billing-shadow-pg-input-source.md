# Synthetic PostgreSQL input for the terminal shadow

Status: **source only, not executed**. This is a test-tagged fixture reader, not a
production data reader, archive exporter, migration, recovery worker, or money
authority. It does not enable the shadow snapshot in a runtime process. The
owner's pause on tests, builds and SQL remains in effect until integration is
complete and the coordinator releases the acceptance stage.

## Boundary

`e2e/billingrecovery/shadow_input_postgres_test.go` exists only with build tag
`billing_shadow_pg_input`. It uses the existing `recoveryCandidateFixture`
strict explicit-loopback URL and dedicated disposable-role/database guard with
an exact PG 18.6 requirement. The same pinned session is checked before any
temporary DDL or synthetic writes. It imports `model` as a library, so `model.TestMain` is not run. Do not substitute a
production DSN or run the broader model package to reach this fixture.

The reader accepts the pinned fixture `*sql.Conn`, one positive synthetic user
ID, and a strictly ordered, duplicate-free manifest of `shadow-fixture-*` IDs.
It reads only that session's owned `pg_temp.billing_finalizations`, excluding
inheritance descendants, with explicit user and bytewise request-ID filters. It rechecks physical loopback peers, dedicated
owner/non-privileged role, no memberships or persistent user relations, exact
PostgreSQL **18.6**, and its temporary table's identity before reading owner data.
The shared fixture also admits 18.7 for other tests; this reader does not.

A single bounded read-only `REPEATABLE READ` transaction covers metadata checks,
manifest cardinality and uncompressed byte bounds, and all C-collated keyset
pages. At most 4,096 owners, 128 per page, 64 KiB per owner and 8 MiB in total are
accepted. Those limits are rejection boundaries, not truncation instructions.
All 30 current scalar owner fields are read, including token fingerprint and
settlement recovery fields omitted from JSON. The reader checks the exact Go field types
and declared PostgreSQL column types and typmods. A NULL in either a text or
numeric field is refused during the byte-bound query before any owner payload
is fetched. Missing IDs, wrong user, retyped/reordered/extra columns, oversized
input, cancellation and transaction failure return no partial snapshot. SQL errors and owner payloads are not returned.

Only the existing opaque, memory-only snapshot escapes the reader. The fixture
checks exact schema-aware cursor equality against known synthetic owners,
contiguous paging including nonterminal rows, hidden-evidence cursor changes,
and immutable in-memory verification after later database mutation. No raw
owner, ID, fingerprint, evidence body or snapshot digest is printed or written.
The SQL transaction and snapshot are distinct: the snapshot remains a frozen
copy of that explicit synthetic manifest, not a live view.

## Deferred execution

After the coordinator lifts the pause, provision a fresh **empty, isolated**
PG 18.6 database and its dedicated `newapi_recovery_fixture_*` owner on physical
loopback. Follow `ordinary-writer-source-guard.md`: strip inherited application
DSNs and all `PG*` variables, explicitly supply the fixture-only URL through
`TEST_BILLING_RECOVERY_POSTGRES_DSN` and opt in using
`TEST_BILLING_RECOVERY_OPT_IN=isolated-temp-pg`. Keep Redis disabled.

The narrowly selected command is:

```sh
GOWORK=off go test -tags billing_shadow_pg_input ./e2e/billingrecovery \
  -run '^TestBillingShadow(FixtureRejectsUnscopedInput|PostgresFrozenInput)$' \
  -count=1 -timeout=60s
```

This command has **not** been run. Record the exact source SHA, Go and PostgreSQL
versions, fixture-target verification, exit status and sanitized test results.
Never include the DSN or raw fixture rows in an evidence report.

## What it cannot prove

A caller-selected manifest is not a production-wide completeness proof. No
original billing ownership is changed, no wallet or Key is read, no financial
correctness is asserted, and no row is eligible for deletion because it appears
terminal here. This same-session temp-table check does not prove independent
connection visibility, old-writer drain, lost commit acknowledgments, hot/cold
cutover, replay after archival, or durable projection delivery. Those require
their separately authorized fixtures and review.
