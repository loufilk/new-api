# Optional Chat cadence trace check (v2)

This offline Python 3.11+ tool instruments a **different, explicitly paced
synthetic shape**. It is not invoked by the campaign. It does not accept its
legacy captures, launch a server, measure capacity, prove the source of a file,
or replace any client, receipt, queue, ordinary JSON, or accounting gate.
There is no live capture adapter here. Never record secrets or customer data.

From this directory, after the QA checkpoint:

    python3 -B -m unittest -v test_cadence
    python3 -B cadence.py DIR --plan-sha256 PLAN_PIN --observer-sha256 OBSERVER_PIN --manifest-sha256 CLOSE_PIN

Use a trusted read-only checkout and a fresh isolated evidence directory.
Before offering requests, independently record outside DIR the SHA-256 of the
approved cadence.py bytes (OBSERVER_PIN) and the exact UTF-8 plan.json bytes
(PLAN_PIN). Check the observer against the pin **before executing it**; a
self-check is not authentication. Separately vet and pin any capture adapters;
their identity, observation fidelity and chronological sealing are external
requirements, not things this offline verifier can establish. Never generate
pre-run pins from a closed bundle. Freeze source.json and client.json independently
at close. manifest.json is an object mapping exactly the four names plan.json,
source.json, client.json, cadence.py to lowercase SHA-256 of their respective
bytes (cadence.py from the trusted checkout). Independently seal the SHA-256 of
the exact manifest bytes outside DIR (CLOSE_PIN) **before** reading results.
The verifier compares both pre-run digests to the files and the sealed
manifest before opening either capture. The caller verifies the revision
against the approved run. Self-supplied hashes or jointly fabricated traces
do not establish authenticity.

## Trace contract

See fixture() in test_cadence.py for executable deterministic examples. JSON
objects must have unique keys. All times are integer microseconds on **one**
host monotonic clock; do not combine clocks, start ticks at first receipt,
or discard failures. Source and client are independently recorded arrays
keyed by the same unique synthetic attempt as the plan. No retries. Missing
rows fail their planned offers; extra or repeated attempts invalidate the set.

* plan.json: schema "chat-cadence-v2", revision (40 lower hex), period_us P
  (positive multiple of 8; e.g. 64000 for a pilot, not a production SLO), and
  nonempty cases. Each case has attempt ("chatcmpl-coreqa-" plus 32 unique
  lowercase hex digits per ID), offer_us (scheduled start), and nonempty lanes
  of [choice index, null for text or tool index]. Indices are nonnegative
  integers; pairs must be unique. A tool choice ends with tool_calls; otherwise
  stop. For each lane, pieces(attempt, choice, tool) defines seven distinct
  strings. Tool arguments concatenate into JSON, never executed.
* Both source.json and client.json rows have exactly: attempt, status,
  complete (true only on independently observed clean completion), eof_us,
  and ordered events. Each event is [timestamp, event name, joined SSE data
  string]. Record every error, including errors after HTTP 200 or after
  useful data. No reconstruction from planned output or from the other end.
  A v1 source summary without observed terminal events is insufficient.
* source.json: record the synthetic sender's actual event payloads and
  generation times **before** any deliberate hold. One event must complete
  one mark on every lane at each tick 1..7. At tick 8 record a single
  event with all finish reasons and usage (128 prompt, 16 completion, 144
  total, synthetic counts, not tokenizer estimates), then [DONE]. Record
  actual clean sender close after successful writes, not intended success.
  A sender tick outside [scheduled, scheduled + P/4] or sender close later
  than tick 8 + P/4 invalidates that observation. Tick j is scheduled at
  offer_us + j*P, never relative to an earlier delayed tick. Only the Chat
  fields below are supported, with no extra source JSON fields. An upstream
  failure or missing terminal cannot pass even if the client appears clean.
  An observed matching usage payload on an error can still be reported.
* client.json: timestamp the complete event boundary, not the first byte;
  require clean HTTP EOF with no unparsed tail. The client must not precede
  source [DONE] with its own [DONE]. Decode UTF-8 strictly, join multiple
  data lines with LF, omit comments, retain explicit errors even without data.
  For ordinary data use an empty or message event name. Retain [DONE] as a
  string. This is a Chat-only shape: every JSON body must retain the attempt
  ID as id; choices carry index, delta and optional finish_reason. Only role
  assistant, content and tool_calls are supported deltas. Tool entries carry
  index and optional type function, id "call-C-T" for indices C,T, function
  name "sample" and arguments. Metadata alone never starts a useful clock.
  Require exact content, per-choice finish, matching usage on the last JSON
  body, then one [DONE] and clean EOF. HTTP 200 with error is not success.
  Source usage is not a local wallet or key charge.

An incoming delta can span or split marks. Each cumulative UTF-8 boundary
takes the time of the event that **completes** it. Detect even partial
delivery before generation. A late mark fails if observed after either actual
generation + 5P/8 or scheduled + 3P/4 (including terminal [DONE]); EOF must
arrive by offer + 9P. First useful and completion times are relative to offer;
late_ticks are zero-based. A late sender is not evidence against a gateway.
Do not interpret these thresholds as capacity or compare against unpaced runs.

Exit 0 means all offered traces satisfy only this instrument. Exit 1 includes
a failure or unmeasurable offer; exit 2 means invalid bundle or invocation.
Keep failed runs. Independently enforce all existing acceptance requirements.
