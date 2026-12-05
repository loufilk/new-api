# Optional read-only analytical delivery inspection

**Source only, not run or approved for production.** The existing
`billing-projection -mode=inspect` reports the PG-local projection's own
`delivered_at`. It is not the PG→ClickHouse sink queue. The existing exporter
still defaults to disabled, retains claims on errors, and does not identify
whether the next batch is blocked by a malformed old event or a sink failure.

The separate `billing-projection-status` command also defaults to disabled. It
has no gateway hook, worker loop, migrations, source mutations, or ClickHouse
connection. For a later explicitly approved **isolated** validation, set
`BILLING_EXPORT_INSPECTION_APPROVED=true` and supply a dedicated
`BILLING_EXPORT_INSPECT_PG_DSN` for a read-only role. Grant only CONNECT, schema
USAGE, and SELECT on `billing_projection_events`, `billing_projection_sinks`,
and `billing_projection_deliveries`. Do not fall back to the gateway or exporter
write DSN. Command: `billing-projection-status -inspect -sink=<existing-sink>
-batch=32`. No credentials belong on the command line or in this source.

## Interpretation

- One read-only repeatable-read PG snapshot reports exact source and per-sink
  cursor counts: never claimed, active lease, expired lease, acknowledged,
  and invalid cursor state. Cursor anomalies are a **separate overlapping**
  subset of unacknowledged rows (payload hash or generation); do not sum them
  into the state counts. PG-local shadow ACKs and other sinks are ignored.
- The oldest timestamps are the minimum **source creation time** among the
  committed rows visible to the snapshot (all rows, and unacknowledged rows).
  They are not PostgreSQL transaction commit timestamps, a terminal proof, or
  window cutovers. Missing timestamps or untrustworthy age produce null. A
  **positive** PG acknowledgement is not ClickHouse durability or reconciliation.
- Use the same `-batch` as the exporter. The inspector samples that many oldest
  currently claimable candidates (1–128) in the same ordering. It reports a
  count and the first position with an invalid source record, invalid wire
  fields, conflicting cursor payload, exhausted generation, or invalid cursor
  generation. Nonpositive generation is anomalous, not proof it will block.
  The payload/wire check uses a fixed valid probe namespace; actual destination
  configuration, endpoint availability, other candidates, and active-leased
  payload validity are not checked. Zero issues does not establish health or
  complete export. No automatic skip, reclaim, reset, replay, or repair occurs.
- Timeout, denied read, missing/malformed sink binding or unavailable schema
  produces an error and **no** counts. A one-connection, five-second call with
  two-second statement and 250 ms lock timeouts bounds waiting, not I/O. Counts
  and oldest age may scan retained history. This is an operator diagnostic,
  not an enabled periodic poll or a performance claim; measure its query plan
  on representative isolated data before choosing any monitoring cadence.

The result contains counts, timestamps, and fixed reason codes only. It never
prints request identifiers, account/Key IDs, hashes, DSNs, credentials or payloads.
The fixture source covers multiple cursor states, malformed oldest and later
candidates, no binding, empty queue, per-sink isolation and unchanged source/cursor
rows. No build, PostgreSQL SQL, or tests were executed. The fixture runs in the
standalone command package so that the generic model `TestMain` cannot migrate
before the fixture target is checked. It does not use the generic model test DSN.

For later isolated acceptance: `go build ./cmd/billing-projection-status`, then
`go test ./cmd/billing-projection-status -run '^TestBillingProjectionDeliveryStatus'`
with `TEST_ANALYTICAL_STATUS_OPT_IN=isolated-temp-pg` and dedicated
`TEST_ANALYTICAL_STATUS_POSTGRES_DSN`. It requires a literal loopback URL with
explicit port and exactly `?sslmode=disable`; database and non-privileged owner
names begin `newapi_projection_fixture_`. The **actual** normalized driver config
is used without a second DSN parse. Before creating even a temp table, a read-only
server check verifies the actual loopback address, the approved disposable name,
role/ownership, empty application schema and PostgreSQL version 18.6/18.7. The
fixture writes only temp tables on that verified pinned session; no migrations,
schema creation/deletion, or persistent fixture writes take place. Use a fresh
owned test instance, never a port-forward to an app database.
