# Isolated core-upgrade relay gate

This reconstructed harness only starts its own loopback PG/Redis/gateway/mock.
It accepts no production URL or provider credential. Requirements: Python3 with
`aiohttp`, Go matching `go.mod`, PostgreSQL18.6 and Redis8.8.0 under `QA_RUNTIME`
(`go/bin`, `pg18/usr/lib/postgresql/18/bin`, `pg18/usr/share/postgresql/18`,
`pg18/usr/lib/x86_64-linux-gnu`, `redis-oci/usr/local/bin`). Run all children in one
network/process namespace. Never reuse a service data directory.

For consolidated qualification, first integrate and commit the candidate,
non-force push its review checkpoint, and independently read back its full remote
SHA. Build and run that exact clean source for the consolidated batch.
`QA_RUN_AUTHORIZED=yes` is an operator assertion for that batch, not standing
deployment permission. The runner refuses to start without it. Short diagnostic
runs retain their actual duration and outcomes and cannot pass the formal gate.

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
Every scheduled request records its fixture ID. The client independently records
the gateway-generated `X-Oneapi-Request-Id` and the mock's fresh native completion
ID observed on the wire; the persisted usage log must bind those same IDs. See
[the mock witness contract](MOCK-WITNESS.md). Prompt markers alone cannot prove
the mapping. Redirects and retries are disabled.

After arrivals stop, active client requests drain. The runner then waits within
a bounded post-client deadline for two consecutive quiet mock/settlement/
projection samples, stops its gateway, and exports the selected ledger tables
from one read-only repeatable-read transaction. It rechecks final mock counts,
pending queues and shutdown status. The default post-client deadline is90s,
separately from client stream drain and the bounded gateway shutdown allowance.
A timeout, forced process stop, partial export, missing row or leftover queue is
diagnostic evidence only, not a clean drain. No queue is deleted or force-repaired.

To stop **new arrivals** safely, create `STOP_REQUESTED` in this run's evidence
directory. The driver stops scheduling, drains accepted requests normally, and
records `interrupted=true`, actual arrival duration and unissued requests. The
runner still exports available accounting evidence, but exits nonzero even when
the partial ledger reconciles. Do not terminate PostgreSQL, Redis or the gateway
to make an interrupted run appear complete. An infrastructure crash is different:
preserve partial files and report the window as incomplete, not a fresh run.

Per-ID reconciliation checks one observed upstream dispatch/terminal, one settled
receipt and usage log, original account/Key, authoritative usage128/16, exact
original-operation IDs and signed reservation-to-terminal ledger chronology,
independent expected price, and per-source wallet/Key conservation. Opposite
duplicate deltas cannot pass merely because their net is correct. An undispatched
rejection needs no consume log, zero actual charge, and either no funding operation
or the exact original refunded reservation. A missing mock row alone is not proof
of non-dispatch: a partial native witness or unexplained upstream ID in an error
log remains unresolved. Saved reconciliation summaries are recomputed from raw
records before acceptance. These checks validate the exported fixture evidence;
they do not replace real commit/ACK, crash, cancellation and recovery regressions
or independently prove all production transactions execute exactly once.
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

For the requested single-candidate hot-account/control acceptance, use the fixed
30-minute profile with `QA_CORE_PROFILE=core-v1 QA_ACCOUNT_CAP=1
QA_RESERVATION_MODE=enforce QA_REDIS_FAULT_MODE=pause`. The runner migrates twice,
retires the actual isolated bootstrap login, installs a separate restricted
runtime login and finite account policies, then starts gateway/admin/worker.
Before and after load, it captures the actual policies, epoch and writer roles.
Every consume log must identify the matching policy revision, writer generation
and actual native HTTP response, in addition to enforced output reservation.
This disposable fixture helper is excluded from production builds; it does not
unseal the existing closed operator installer. The runner pins its own Redis
child by Linux pidfd, observes two three-second process pauses at 600 and 1200
seconds, resumes the same process, and records successful PING recovery. A failed,
missing or cancelled injection fails the evidence gate. These are cache service
interruptions; worker ownership/crash recovery has separate PG/HTTP tests.
Run the independent two-Key account-cap rehearsal in a separate owned database
cluster using the same executable. Preserve its complete financial history.
The single-candidate gate rechecks that challenge's raw HTTP, policy, ledger and
upstream records as well as the load campaign:

```sh
python ops/qa/core-upgrade/qualify_single.py /absolute/load-evidence \
  --candidate-sha "$CANDIDATE_REV" --bootstrap-sha "$DEPLOYED_REV" \
  --account-cap-evidence /absolute/independent-cap-challenge
```

This recomputes raw joins and validates the exact 30-minute schedule, separate
hot-short/hot-stream/control success rates, 120-second streams, runtime versions,
clean build provenance and the original deployed source. This single-candidate
result contains no baseline speedup comparison. Existing A/B gates remain intact.
For a separate upgrade smoke, `QA_VERIFY_RESTART=1` starts the candidate twice and
checks that both starts preserve the synthetic account/Key balances.

For lock attribution in a diagnostic run, set
`QA_WALLET_LOCK_TIMING_SAMPLE_PERMILLE` from 0 through 1000. The runner passes
this value through its explicit process environment and records it in the
runtime profile. The formal single-candidate profile requires the default 0;
instrumented diagnostic timings stay distinct from its capacity result.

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

After both runs have stopped and their evidence is frozen, the default command
produces a **diagnostic comparison only**:

```sh
python ops/qa/core-upgrade/compare.py /absolute/baseline /absolute/candidate > comparison.json
```

Its `mode=diagnostic`, `qualification_status=diagnostic_only_not_qualification`
and `formal_qualification_passed=false` remain explicit even if its exit code is0.
A single `run.sh` result or matching short runs do not qualify the30-minute profile.

The explicit formal comparison uses the locked CORE production source and the
full reviewed candidate source SHA, supplied independently of the evidence:

```sh
# CANDIDATE_REV is the exact full SHA independently read back before both runs.
python ops/qa/core-upgrade/compare.py --formal \
  --baseline-sha a20c3cddc26056d37b5430a70f44a64901cab283 \
  --candidate-sha "$CANDIDATE_REV" \
  /absolute/baseline /absolute/candidate > formal-comparison.json
```

Formal profile `core-3000-hot-60-control-30m-v1` requires exactly3000RPM hot plus
60RPM control for1800s,91,800 first starts, every tenth hot request assigned120s
SSE, client cap2500 and maximum scheduling lag500ms. Actual starts and paired
client/mock SSE durations must support those declarations. It locks PG18.6,
Redis8.8.0, the original durability and runtime/pool settings, default-off
reservation mode, common seed, and identical complete harness revision/hash
manifest. Both legs must be fresh-seeded, not upgrade smokes. Distinct evidence
directories, run markers, binary revisions/digests and non-overlapping observed
gateway/native attempt IDs are required; copying one run cannot qualify an A/B.
Formal exit0 means `formal_qualification_passed=true`; condition or evidence
findings return1, while a top-level failure to read/parse required comparison
inputs returns2. Even this narrow formal profile is not
production approval, a latency SLO result or10,000 actual concurrent requests.

Both comparison modes fail on differing recorded conditions, interrupted/incomplete windows,
generator misses, retries, fewer than 99% first-attempt successes, or any unresolved
ledger/discrepancy. It retains legacy producer `groups` for compatibility, but
independently recomputes `cohorts_from_raw_first_attempts` from the raw schedule
and `client.jsonl`: `control`, `hot_short`, and `hot_sse` are disjoint. Each shows
scheduled, observed, actually started, first successes, gateway rejections,
client/stream failures, generator misses and missing scheduled records. Counts
are never padded from a final replay or a saved success summary. Invalid or
duplicate schedule, gateway request or echoed upstream attempt IDs invalidate
that leg's breakdown and fail the comparison. A first success requires terminal
HTTP 200 and both transport IDs; the existing three-way reconciliation remains
separate. Missing rows retain the full scheduled denominator and fail the raw gate.

`cohort_delta_candidate_minus_baseline` reports absolute count differences and
success **percentage-point** differences, not relative improvements. It is null
if either raw cohort breakdown is invalid or recorded conditions differ, while
each valid leg's own counts remain visible. A cohort
with zero scheduled requests has a null success percentage, not 100%. No new
per-cohort SLO is invented: the existing aggregate 99% threshold is unchanged.
For example, 90,000 hot successes plus 882 of 1,800 control successes reaches 99%
overall while control success is only 49%. That hypothetical case must be visible
in the cohort breakdown and cannot support a claim of an unaffected control
account. It is not a measurement from this environment. Review both legs' raw
cohorts and resource curves, even when the aggregate qualification passes.
These first-outcome counts do not replace latency-denominator or ledger review.
`latency_from_raw_first_attempts` now independently joins raw first-success
client events to the **same native upstream attempt ID and fixture ID**, rather
than trusting producer percentiles in legacy `groups`. It reports nearest-rank
p50/p95/p99 and sample counts for first content, terminal duration and the paired
client-first minus mock-first residual. `all`, `control`, `hot_short` and `hot_sse`
also disclose their full scheduled denominator, non-success/missing count, and
completions within versus after the arrival window. In-window completion RPM is
completed requests divided by that fixed window, not offered RPM or a claim of
actual simultaneous concurrency. Long SSEs completing during drain remain
successful but are not inserted into in-window throughput. Empty latency groups
have null percentiles, not zero latency. Failed/missing requests are never folded
into the success-only latency population. Negative paired residuals stay visible
in this descriptive report rather than being clipped; the separate existing
reconciliation gate still rejects inconsistent negative timing evidence.
On SSE, `first_ms` means first parsed content event. On buffered responses it
includes the complete response body read and JSON parse, not wire TTFB. The mixed
population is therefore not a pure TTFT metric. Both raw client and mock terminal
durations must exist and be no earlier than their respective measured first event.

Missing/invalid success timings or a missing, duplicate or mismatched native
mock identity fail comparison. The paired residual includes network and observer
scheduling, not just gateway processing; it is **not** the difference of two
unpaired p95/p99 values. Legacy `groups` remain explicitly marked unverified.
These descriptive metrics do not establish a new latency SLO, account isolation,
real-upstream compatibility, or settlement correctness. Use the independent
per-ID accounting gate and review failure cohorts alongside these timings.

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

## Account admission upgrade rehearsal

`admission_rehearsal.py` runs the real baseline executable with its own legacy
database login, upgrades twice with the candidate migrator, installs the isolated
admission contract, and starts gateway, admin and worker processes with the
restricted runtime login. Candidate, seed and harness must share one clean Git
revision. Use the same prepared PG 18.6/Redis 8.8.0 runtime and binary provenance
environment as `run.sh`, with a new absolute `QA_EVIDENCE` directory:

```sh
export QA_RUN_AUTHORIZED=yes
export QA_HARNESS_REVISION="$(git rev-parse HEAD)"
export QA_BINARY_REVISION="$QA_HARNESS_REVISION"
export QA_SEED_REVISION="$QA_HARNESS_REVISION"
# Also set QA_RUNTIME, QA_BINARY, QA_BINARY_VERSION, QA_SEED_BINARY,
# QA_BOOTSTRAP_BINARY, QA_BOOTSTRAP_REVISION, QA_BOOTSTRAP_VERSION, QA_EVIDENCE.
python ops/qa/core-upgrade/admission_rehearsal.py
python ops/qa/core-upgrade/account_cap_challenge.py --verify \
  --output "$QA_EVIDENCE/challenge" \
  --expected-revision "$QA_BINARY_REVISION"
```

Before opening the three roles, the rehearsal temporarily replaces the original
reservation-mode option with an invalid value. Real standalone launches with
and without admission, plus a combined launch with admission, must exit with
the fixed strict-options error before accepting an HTTP connection. It preserves
the raw launch logs, option snapshots and financial snapshots, restores the
original option, then starts the normal roles. Combined startup with admission
off retains its existing option-loading behavior.

The rehearsal first creates one settled request as original history. Its cap
challenge gives a second Key to that same synthetic account, locks the financial
user row while setting `max_pending=1` with a new policy revision, and holds a
five-second stream on the first Key. The second Key must receive HTTP 429 with
`billing_account_admission_limit`; the original request IDs, wallet, both Keys,
financial owners, ledger operations and upstream counters prove that refusal
has no financial or dispatch side effect. After the first stream settles, the
second Key must complete successfully. The original finite policy is restored
with another strictly increasing revision.

`challenge/context.json` binds the actual gateway executable, Go source revision,
startup manifest, PG system identifier and database OID. The verifier recomputes
the result from raw HTTP, upstream, policy, epoch and financial snapshots, checks
the actual consume admission trace, and preserves every original historical row.
It ignores the `passed` summary. The orchestration joins all three roles and
exports the final database evidence after shutdown.

Run this challenge in its own fresh cluster and pass its `challenge` directory
to the formal qualifier. Its system identifier must differ from the long-load
campaign while its source revision and actual executable digest match. This
keeps challenge requests outside the 30-minute load denominator. On failure,
the evidence directory and original database remain available; create a new
campaign to retry rather than deleting financial owners or ledger history.

## Full application PostgreSQL and ClickHouse profile

The integrated single-candidate gate requires `QA_ANALYTICS_PROFILE=pg-ch-v1`,
along with `QA_CORE_PROFILE=core-v1`, `QA_ACCOUNT_CAP=1` and enforced reservation.
Build the two actual consumer commands from the same clean candidate as the
gateway, seed and harness, before starting a campaign:

```sh
go build -o /absolute/artifacts/billing-projection ./cmd/billing-projection
go build -o /absolute/artifacts/billing-projection-exporter ./cmd/billing-projection-exporter
export QA_PROJECTION_BINARY=/absolute/artifacts/billing-projection
export QA_EXPORTER_BINARY=/absolute/artifacts/billing-projection-exporter
export QA_CLICKHOUSE_BINARY=/absolute/runtime/clickhouse
export QA_ANALYTICS_PROFILE=pg-ch-v1 QA_CORE_PROFILE=core-v1 QA_ACCOUNT_CAP=1
export QA_RESERVATION_MODE=enforce QA_SECONDS=1800 QA_STREAM_SECONDS=120
export QA_REDIS_FAULT_MODE=pause QA_REDIS_PAUSE_AT_SECONDS=600,1200
export QA_CH_OUTAGE_AT_SECONDS=900 QA_CH_OUTAGE_SECONDS=10
bash ops/qa/core-upgrade/run.sh
python ops/qa/core-upgrade/qualify_single.py "$QA_EVIDENCE" \
  --candidate-sha "$QA_BINARY_REVISION" --bootstrap-sha "$QA_BOOTSTRAP_REVISION" \
  --account-cap-evidence /absolute/separate-campaign/challenge \
  --ack-loss-evidence /absolute/separate-clickhouse-component
```

Use the existing required provenance and runtime environment from the earlier
sections and a new evidence directory. The preflight checks actual Go build
metadata for both consumers and the real ClickHouse 26.11.12.3 binary. The
isolated seed helper runs the additive analytical migrations twice while the
actual legacy login still owns the empty fixture, then installs three restricted
analytical logins after the normal admission handoff. They have no wallet, Key,
financial-owner or ledger write permission. All three application roles enable
the real transactional outbox; captured process settings and executable hashes
verify that the flag reached the running programs.

The owned ClickHouse server listens only on loopback HTTPS. Its locally generated
CA and leaf pin are fixed before startup; the actual exporter uses its pinned
qualification transport with an INSERT-only ClickHouse identity. A separate
read-only identity exports all raw and canonical rows. Query threads are limited
to two, server memory to 1 GiB, and each PG consumer pool to two connections. The
extra analytical CPU, memory and PG work are part of this load profile and are
recorded in `analytics/resources.jsonl`.

At the actual load clock's 900-second point, the controller kills its owned
ClickHouse process, records the exit and refused TCP connection, keeps it down
for ten seconds, captures the original unconfirmed delivery claims, and restarts
the same server with its existing data. The original exporter retains its
120-second claim leases and retries normally. The runner never resets a cursor,
shortens a lease, clears failure history or deletes an original request.

After the application roles drain, the consumers must finish every PG aggregate
and ClickHouse delivery before shutdown. `analytics_evidence.py` recomputes the
complete settled-owner ID set, PG private hashes, per-Key 15-minute buckets,
consumer generations and destination binding, exported wire hashes, every raw
ClickHouse row and the canonical set. Identical raw replays are counted;
conflicting, missing or extra tuples fail. It also proves that the observed
failed IDs recovered in newer generations after their original lease deadlines.
An empty PG-local pending cursor alone cannot pass this gate.

For a short wiring rehearsal, set a shorter positive duration and choose a
ClickHouse outage entirely inside its actual arrival window, for example
`QA_SECONDS=30 QA_STREAM_SECONDS=5 QA_RPM=120 QA_CONTROL_RPM=60
QA_CH_OUTAGE_AT_SECONDS=5 QA_CH_OUTAGE_SECONDS=6`. Natural lease recovery can add
two minutes to this rehearsal. The formal qualifier still requires the unchanged
30-minute hot/control, 120-second stream, per-cohort, latency-evidence and Redis
fault gates plus the fixed 900-second ClickHouse interruption. Earlier runs with
`shadow_sink=disabled` keep that definition and do not satisfy this profile.

The real service outage may happen before an INSERT reaches ClickHouse. The
independent confirmed-INSERT lost-response component covers the other ordering:
the real server confirms the matching query ID, then the test proxy closes the
reply before the exporter can acknowledge PG. In the dedicated existing
loopback component fixture (the `TEST_PROJECTION_PG_QA`,
`TEST_PROJECTION_EXPORT_POSTGRES_DSN`, `TEST_PROJECTION_CLICKHOUSE_HTTP`,
`TEST_PROJECTION_CLICKHOUSE_USER` and `TEST_PROJECTION_CLICKHOUSE_PASSWORD`
environment documented by its Go test), capture one clean candidate as follows:

```sh
QA_RUN_AUTHORIZED=yes python ops/qa/core-upgrade/ack_loss_evidence.py capture \
  --source /absolute/source-tree --output /absolute/new-component-evidence \
  --build-lock /absolute/shared-go-build.lock
python ops/qa/core-upgrade/ack_loss_evidence.py verify \
  /absolute/new-component-evidence --candidate-sha "$QA_BINARY_REVISION"
```

The capture builds the actual test executable under the shared build lock,
records the clean Git revision/tree before and after, retains its actual digest
and Go build information, and saves raw `go tool test2json` output. The new raw
artifact preserves all three phases' original PG events/deliveries, every raw
and canonical ClickHouse tuple, and the confirmed query IDs and dropped replies.
Its two synthetic leases are explicitly advanced by the component test; the
long-load controller separately waits for natural expiry. The formal qualifier
requires this component's candidate revision/tree and validates the original
tuples, generations, ACK windows and two identical replays instead of trusting
a PASS line or a duplicate-count summary.
