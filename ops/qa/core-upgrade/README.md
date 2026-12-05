# Isolated core-upgrade relay gate

This reconstructed harness only starts its own loopback PG/Redis/gateway/mock.
It accepts no production URL or provider credential. Requirements: Python3 with
`aiohttp`, Go matching `go.mod`, PostgreSQL18.6 and Redis8.8.0 under `QA_RUNTIME`
(`go/bin`, `pg18/usr/lib/postgresql/18/bin`, `pg18/usr/share/postgresql/18`,
`pg18/usr/lib/x86_64-linux-gnu`, `redis-oci/usr/local/bin`). Run all children in one
network/process namespace. Never reuse a service data directory.

**Do not run during implementation.** On 2026-12-05 the owner asked to finish and
integrate the planned changes before any further test/build/load batch. After
integration, commit and non-force push the development checkpoint, independently
read back its full remote SHA, and only then authorize the consolidated batch.
`QA_RUN_AUTHORIZED=yes` is an operator assertion for that batch, not standing
deployment permission. The runner refuses to start without it. The new preflight
and comparison checks below are authored but not yet executed at this checkpoint.

```sh
# Only after the integrated checkpoint is pushed/read back and testing resumes:
python -m unittest discover -s ops/qa/core-upgrade -p 'test_*.py'
# Embed REAL built web/dist, not a placeholder, for the formal comparison.
REV=$(git rev-parse HEAD)
VER="$(cat VERSION)+g${REV:0:12}"
go build -buildvcs=true -ldflags "-X github.com/QuantumNous/new-api/common.Version=$VER" -o /absolute/path/new-api .
go build -buildvcs=true -tags core_upgrade_qa -o /absolute/path/core-seed ./ops/qa/core-upgrade
QA_RUN_AUTHORIZED=yes QA_HARNESS_REVISION="$REV" QA_BINARY_VERSION="$VER" \
QA_RUNTIME=/absolute/path/runtime QA_BINARY=/absolute/path/new-api \
 QA_BINARY_REVISION="$REV" QA_SEED_BINARY=/absolute/path/core-seed \
 QA_SEED_REVISION="$REV" QA_EVIDENCE=/absolute/path/NEW-evidence \
 QA_RPM=3000 QA_CONTROL_RPM=60 QA_SECONDS=1800 QA_STREAM_SECONDS=120 \
 ops/qa/core-upgrade/run.sh
```

The harness tree must be clean and match `QA_HARNESS_REVISION`. The binary/seed
must contain matching Git revision and `vcs.modified=false` in Go build info.
`--version` must equal the declared version with its `+g<first12SHA>` suffix;
`/api/status` must agree again after launch. `VERSION` is not inherited by the
version probe or gateway. Bootstrap runs additionally require
`QA_BOOTSTRAP_VERSION` alongside `QA_BOOTSTRAP_REVISION`. Missing build provenance
fails closed; do not invent a revision for a binary or strip these checks.
Build the seed from its package (not an isolated source file) so VCS provenance
is available. Its dedicated `core_upgrade_qa` tag excludes the fixture from normal
package builds; it does not use the generic `ignore` tag. This validates native
Linux binaries, **not OCI image digests**.

For A/B, build the baseline separately at its own locked clean SHA and version,
but use the same candidate-harness SHA, seed binary, runtime, parameters and
resource budget for both runs. Keep PG18.6 and Redis8.8.0 exactly pinned; PG19,
Redis upgrades, extra replicas/pool slots, or changed reservation mode belong in
separate labelled experiments, not the original comparison. The runner checks
these database version numbers before initializing any service.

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

To stop **new arrivals** safely, create `STOP_REQUESTED` in this run's evidence
directory. The driver stops scheduling, drains accepted requests normally, and
records `interrupted=true`, actual arrival duration and unissued requests. The
runner still exports available accounting evidence, but exits nonzero even when
the partial ledger reconciles. Do not terminate PostgreSQL, Redis or the gateway
to make an interrupted run appear complete. An infrastructure crash is different:
preserve partial files and report the window as incomplete, not a fresh run.

Per-ID reconciliation checks one upstream dispatch/terminal, one settled receipt
and usage log, original account/Key, authoritative usage128/16, exact ledger net,
no charge for undispatched requests, per-source wallet and Key conservation.
This is a per-ID **net amount and conservation** check, not independent proof
that a settlement transaction executed exactly once. Opposite duplicate deltas
can cancel in a net sum. Owner/operation uniqueness and valid reservation-to-final
sequences still need their dedicated database/fault regressions; do not promote
a clean net reconciliation into an exactly-once claim.
Pending/ambiguous settlements fail closed. Authored self-tests inject duplicates,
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

## Independent price oracle for the new consolidated fixture

This revision explicitly pins the disposable `gpt-4o-mini` ratio-mode fixture:
model ratio `0.075`, completion ratio `4`, group `default` ratio `1`, no fixed
model price or personal/group override, paid funds only. `seed.go` saves a public
contract without Key material. The runner captures the six actual option rows
before and after load. Every consume log exports its original model/group and
settled pricing metadata; the mock independently records the actual requested
model and `128` input/`16` output counts. None of these fields is read from a
current customer account or production.

`price_oracle.py` checks those records, then uses independent Python Decimal
arithmetic: `(128 + 16 * 4) * 0.075 * 1 = 14.4`, rounding positive half away from
zero to `14`. This matches the contract of `service/text_quota.go` ordinary
ratio-text calculation and `common.QuotaFromDecimalChecked` (`Round(0)`), not a
call into their implementation. The independently computed amount must equal
the receipt, consume log and ledger net. Internal agreement on another amount
does not pass. Missing prices, different model/group/rates, cache/tool pricing,
or a changed contract fail closed; the oracle never assumes every request costs
14 or authorizes a financial correction.

The explicit fixture and evidence format are new. Apply exactly the same new
seed to both future baseline and candidate legs. Do not relabel or rewrite old
`a20`/`086` evidence, denominator, metadata or price defaults to pass this check.
This narrow oracle does not qualify other protocols, prices or funding sources.

Archive source and evidence durably after each completed stage. Record source,
working diff, binary/seed/harness SHA, versions and raw events. A formal A/B must
use the same reconstructed harness on both legs, matching builds/limits/load
and durability. Do not splice short runs or pre-reset evidence into a long run.

After both runs have stopped and their evidence is frozen:

```sh
python ops/qa/core-upgrade/compare.py /absolute/baseline /absolute/candidate > comparison.json
```

This fails on differing recorded conditions, interrupted/incomplete windows,
generator misses, retries, fewer than 99% first-attempt successes, or any unresolved
ledger/discrepancy. It retains hot/control and short/long groups from `result.json`.
Each result is cross-checked against its own preflight source revisions, Go build
settings, version files and captured status responses. Upgrade bootstrap binaries
are separately bound and are not interchangeable with fresh-seeded capacity legs.
The same first-attempt load gate also applies to a single `run.sh` leg, not only
to the final A/B comparison. The denominator is recomputed as
`floor(hot_rpm * seconds / 60) + floor(control_rpm * seconds / 60)`, exactly the
two independent schedules, not a trusted summary counter. Both gates read every
raw client record and check run/account/index coverage, stream distribution,
scheduled time, first-attempt identity and unique gateway request IDs. Raw outcome
counts must match the summary and reconciliation client/success counts; the
reported result must match the underlying summaries. A shortened/rewritten
summary, replay or missing raw row cannot qualify a full plateau.
Old evidence without these fields remains archived
as-is and cannot pass the new provenance gate by assuming missing values.
It does not independently establish latency SLO, hard CPU/memory limits, repeatable
storage conditions or production readiness. Inspect raw resource curves and
report the latency denominator explicitly: all HTTP-success records differs from
the settled-only subset. See [operational boundaries](OPERATIONS.md).

This is not production-size DDL, real-upstream compatibility, rolling upgrade,
crash recovery, browser acceptance or multishard qualification. No production,
real inference, payment, deployment, branch force-push or migration is performed.
