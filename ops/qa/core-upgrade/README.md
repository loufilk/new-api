# Isolated core-upgrade relay gate

This reconstructed harness only starts its own loopback PG/Redis/gateway/mock.
It accepts no production URL or provider credential. Requirements: Python3 with
`aiohttp`, Go matching `go.mod`, PostgreSQL18.6 and Redis8.8.0 under `QA_RUNTIME`
(`go/bin`, `pg18/usr/lib/postgresql/18/bin`, `pg18/usr/share/postgresql/18`,
`pg18/usr/lib/x86_64-linux-gnu`, `redis-oci/usr/local/bin`). Run all children in one
network/process namespace. Never reuse a service data directory.

```sh
python -m unittest discover -s ops/qa/core-upgrade -p 'test_*.py'
# Embed REAL built web/dist, not a placeholder, for the formal comparison.
go build -o /absolute/path/new-api .
go build -o /absolute/path/core-seed ops/qa/core-upgrade/seed.go
QA_RUNTIME=/absolute/path/runtime QA_BINARY=/absolute/path/new-api \
 QA_BINARY_REVISION=$(git rev-parse HEAD) QA_SEED_BINARY=/absolute/path/core-seed \
 QA_SEED_REVISION=$(git rev-parse HEAD) QA_EVIDENCE=/absolute/path/NEW-evidence \
 QA_RPM=3000 QA_CONTROL_RPM=60 QA_SECONDS=1800 QA_STREAM_SECONDS=120 \
 ops/qa/core-upgrade/run.sh
```

The fixture contains two synthetic accounts, each with one bounded monetary Key.
Only paid wallet funds are seeded. Trust-based zero precharge is disabled. PG
fsync/synchronous_commit/full_page_writes and Redis AOF everysec stay enabled.
One gateway uses GOMAXPROCS4 and PG pool50/idle20 (these are not hard CPU limits).
No production customer-specific rate/price settings are assumed.

3000RPM hot-account independent arrivals for1800s =90,000 first starts, plus60RPM
ordinary account. Every tenth hot request streams120s; other responses have20ms
mock latency. If all accepted, about600 long streams should become active; only
observed counters count as evidence. No retry/replay. Lag>500ms or client cap2500
is generator_unsent, distinct from gateway rejection, client/stream failure.
Every request records fixture ID and generated X-Oneapi-Request-Id. All active
requests drain after arrivals stop, followed by5s accounting wait.

Per-ID reconciliation checks one upstream dispatch/terminal, one settled receipt
and usage log, original account/Key, authoritative usage128/16, exact ledger net,
no charge for undispatched requests, per-source wallet and Key conservation.
Pending/ambiguous settlements fail closed. Eleven self-tests inject duplicates,
missing records, wrong Key, incorrect charge and missing Key debit. Passing
accounting alone does not convert refusals into successful capacity: report the
first-attempt outcome summary alongside it. Resources are sampled every2s.

For a separate synthetic upgrade smoke add QA_BOOTSTRAP_BINARY and
QA_BOOTSTRAP_REVISION. Baseline creates schema and fixture, stops; candidate
starts on that database. Before/after schema and user/Key balances are retained.
For a **separate** strict supported-text smoke set QA_RESERVATION_MODE=enforce;
default is off. Do not mix a strict run into the default-off A/B. This only
covers the supported OpenAI text route with paid funds; other funding/protocols
need independent tests. Observe is also supported as a separately labelled leg.

Archive source and evidence durably after each completed stage. Record source,
working diff, binary/seed/harness SHA, versions and raw events. A formal A/B must
use the same reconstructed harness on both legs, matching builds/limits/load
and durability. Do not splice short runs or pre-reset evidence into a long run.

This is not production-size DDL, real-upstream compatibility, rolling upgrade,
crash recovery, browser acceptance or multishard qualification. No production,
real inference, payment, deployment, branch force-push or migration is performed.
