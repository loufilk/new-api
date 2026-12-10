# Short isolated native gateway baselines

This runner selects exactly one native protocol per fresh combined Linux
speed_first campaign: Chat Completions (default), Responses, or Messages. At defaults it schedules 600 hot-account and
60 control-account requests over 60 seconds; 10% of hot requests are two-second
SSE streams, and all other requests are non-streaming. The mock inserts a fixed
20 ms wait and reports 128 input and 16 output tokens. The fixed price oracle
charges 14 units to a paid wallet and its matching synthetic API token. No
redirects, retries, provider credentials, external upstreams or production
resources are needed. Mixed traffic, 120-second SSE, upgrade/recovery,
frontend and capacity are not covered. Responses/Messages must each pass a
post-checkpoint run before reporting any measurements.

## Run only after a GitHub checkpoint

Check out the clean, pushed and read-back full SHA containing this directory.
Use the same Linux cloud fixture for comparisons, not a local/Windows computer.
Use an isolated network workspace with disposable loopback ports, no production
secrets and no routes to production or paid upstreams. Fresh PG data/Redis AOF
and output must live outside the checkout. Never target an existing database,
Redis process or prior result directory. One run at a time on the 56561–56564
loopback tuple. This runner checks that tuple, holds an advisory lock for its
other instances, and shuts down only processes it started. It cannot reserve
ports against a different launcher that ignores the advisory lock.

With the prepared fixture, source its environment script to set the tool paths,
then explicitly select the appropriate Go/build cache; if the reusable prepared
module cache is absent, report the dependency blocker rather than fetching a
different toolchain. When using the Debian PG bundle, pass its library directory
to the launcher. The script requires Python 3.11+ with aiohttp and Linux
Go 1.27.5, PG 18.6 and Redis 8.8.0. It checks PostgreSQL's full executable
version (an optional vendor suffix is allowed), server_version_num=180006,
the newly created data directory, and durability settings. Redis process
identity, exact runtime version, and AOF everysec are checked separately.

```bash
# Inputs: $QA_RUNTIME, $BIN and $RUNS are absolute paths; BIN and RUNS exist
# outside the checkout. Use enough disk for existing + new build artifacts.
SHA=$(git rev-parse HEAD)
GO="$QA_RUNTIME/go/bin/go"
PG="$QA_RUNTIME/pg18/usr/lib/postgresql/18/bin"
REDIS="$QA_RUNTIME/redis-oci/usr/local/bin"
export GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off
"$GO" build -p 1 -buildvcs=true -tags api_only -o "$BIN/new-api" .
"$GO" build -p 1 -buildvcs=true -tags core_upgrade_qa -o "$BIN/seed" ./ops/qa/core-upgrade
python3 -B ops/qa/newapi-goal/perf-baseline-v1/campaign.py \
  --sha "$SHA" --go "$GO" --pg-bin "$PG" \
  --pg-lib "$QA_RUNTIME/pg18/usr/lib/x86_64-linux-gnu" --redis-bin "$REDIS" \
  --gateway "$BIN/new-api" --seed "$BIN/seed" --output "$RUNS/chat-A1"
```

The runner expects at least 1.5 GiB work-disk headroom and 1,024 file
descriptors at launch. It aborts if work-disk headroom falls below 1 GiB
during arrivals. The CLI deliberately caps the workload at 1,200 hot RPM for
two minutes (2,520 requests total). Do not compile, build a frontend, or run
another gateway beside it. Retain old evidence; no cleanup of shared or
historical state is performed.

For native Responses, use `--protocol responses --output "$RUNS/responses-A1"`;
for native Claude Messages, use `--protocol messages --output "$RUNS/messages-A1"`.
A minimal pilot per protocol is `--rpm 120 --seconds 30` (90 planned requests,
6 streams). OpenAI type 1 targets only 127.0.0.1:56565 in Responses mode.
Anthropic type 14 targets only 127.0.0.1:56566 in Messages mode; only that
mode seeds claude-sonnet-4-6 and authenticates with the synthetic x-api-key
and Anthropic version header. The original Chat mock runs on :56564. Each
campaign retains the established fresh loopback PG, Redis and gateway ports,
so never run them concurrently. Neither native client parses Chat wire
format: Responses requires matching response ID/sequence and response.completed;
Messages requires a text block, final usage and message_stop. A separate
non-secret native receipt export checks exact request/event IDs, channel,
model, token usage and lack of adjustment, in addition to the existing 14-unit
wallet/Key and Redis gates.

The defaults are a cold-start operational leg,
with readiness checks and no application warm-up; repeat or warm separately
before reaching comparative conclusions.

`result.json` is the gate. A pass requires a unique terminal client
response, distinct gateway ID, unique corresponding synthetic attempt and
one matching PostgreSQL receipt per planned request, plus exact wallet and
API token deltas. The normal run must exercise Redis settlement without SQL
fallback, drain within the existing 15-second check after clients finish,
and match real XLEN/XPENDING/DLQ readings. A failure preserves its evidence.

Latency is reported separately for hot/control and SSE/non-SSE, including
arrival lag, scheduled-to-first-content, and scheduled-to-completion. The
local mock gives a partial decomposition; the pre/post mock intervals still
include loopback network, the client and the gateway. PG wait/class, SQL
pool and Redis queue observations are sampled every five seconds and are
aggregate, not per-request timing. P99 of a 60-stream cohort is a sample
maximum, not an SLO. Do not compare runs by subtracting percentiles, or cite
this qualification as sustained production capacity.

The manifest binds the source, tools, binaries and harness files to the run.
Only share the allowlisted hashes/files in a passing result; never share the
fixture JSON, generated session secret, database data, or complete logs.
Reusing this instrument to compare different product SHAs requires pinning a
common harness/seed independently; v1 intentionally resolves its harness
from the clean checkout beside it and does not perform an A/B comparison.
