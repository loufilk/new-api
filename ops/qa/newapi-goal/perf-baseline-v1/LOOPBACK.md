# Direct loopback controls for the v2 Chat cadence checker

This opt-in Python 3.11+ adapter has no target argument. It creates one
confirmed TCP loopback pair per offer, closes the listener, and uses a
synthetic GET and a close-delimited SSE response. No gateway, proxy, provider,
tools, wallet or credentials. Not a campaign, compatibility test or benchmark.
Keep this confined to an isolated loopback-only environment. Do not adapt it
to capture real users. See CADENCE.md for the offline contract.

## Pin, record, verify (from this directory)

Use a trusted, clean read-only checkout. Independently check the full Git
revision and both script SHA-256 values against the approved checkpoint
**before** execution. Use a fresh private, nonexistent RUN path for each
suite and separate independently retained pin records outside RUN.

    python3 -B -I cadence_loopback.py prepare RUN FULL_REVISION --lead 15
    python3 -B -I cadence_loopback.py record RUN PRE_PIN
    python3 -B -I cadence.py RUN/bundle --plan-sha256 PLAN_PIN --observer-sha256 OBSERVER_PIN --manifest-sha256 MANIFEST_PIN

* Add --controls to prepare for the five-case suite. Lead is in seconds
  (1..120); start record before the first scheduled offer on the same boot.
  Admission at or after the first offer exits nonzero with "first offer
  expired" before creating started.json or opening a socket. Retain the
  prepare receipt, plan and rejection separately; this is not a capture.
  An existing started.json prevents reuse. After admission, retain every
  scheduled attempt, including delayed or failed ones. Check that the
  sealed admission time precedes the first offer. Use a fresh RUN to retry.
* Before record, externally retain prepare's output. Compare adapter and
  observer to the approved hashes. Verify RUN/pre.json against PRE_PIN
  (pre), including its mode list, and RUN/bundle/plan.json against PLAN_PIN
  (plan); check revision, lanes, order, IDs and schedule. OBSERVER_PIN is
  observer. The plan is frozen **before** any request, not reconstructed.
* At close retain record's output independently before inspecting traces.
  Verify RUN/close.json against close, its pre matches PRE_PIN, and each
  listed SHA-256 against started.json, diagnostics.json and bundle/manifest.json
  respectively. Use the externally retained manifest as MANIFEST_PIN. Require
  record exit 0 (transport only). Any exception, divergent body hashes,
  missing seal or interrupted run invalidates the run, not just that row.
  Keep all original files including failed controls; never reuse started RUN.
  Exclusive writes and mode 0400 avoid accidental replacement. They are not
  tamper-proof storage or a substitute for external custody.
* Run the offline checker separately. Confirm the approved revision, every
  scheduled ID in order, both raw arrays, transport diagnostics and expected
  outcomes below. Do not pass a controls run merely because exit was nonzero.

## Required observations

Each offer has text and function arguments on distinct choices at 128 ms per
tick. Independent source and receiver operations share one monotonic clock
but not event arrays. Source timestamps actual serialized events **before**
any buffering; send completion requires successful writes, write shutdown
and close, not proof of peer receipt. The other end timestamps a complete
event on its empty LF line, keeps explicit errors, and reads through EOF.
Body hashes cover SSE bytes including any partial tail, not HTTP headers.
The reader accepts only this generator's narrow wire shape, not general HTTP
or SSE. Both endpoints are in the same process, not independent authorities.

Clean only: checker exit 0, one ok row. Controls: checker exit 1, five rows
in the following order. On **both** sides verify status 200, matching body
hashes and matching ordered event names and payloads (not timestamps), no
transport errors and clean completion with zero remaining bytes except for
the truncated case. Each row starts with seven generated data events. Check
the receiver even on source failures where the checker stops at the sender.

| Mode | Expected verdict | Additional checks |
| --- | --- | --- |
| clean | ok | Normal finish reasons and usage, one [DONE], no late ticks. |
| tail | late-output | First tick on time, ticks 1..6 late (zero-based) on both lanes; normal finish and [DONE]. |
| error | source-protocol-error | Final JSON error with usage, no [DONE]. |
| absent | source-missing-done | Normal final JSON, no [DONE], no partial bytes. |
| truncated | source-missing-done | Normal final JSON, no complete [DONE]; both complete flags false and nine unfinished bytes. |

A source timing miss is not a successful control. Require sender ticks within
their scheduled windows even for negative terminal controls. Synthetic usage
is only a diagnostic. No conclusion about dispatch, billing or performance.
