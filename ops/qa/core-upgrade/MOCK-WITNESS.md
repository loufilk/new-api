# Synthetic upstream attempt and gateway ID evidence

This is the evidence contract for the isolated native OpenAI Chat load fixture,
not a release result. The mock and client must establish both identities from
independent observations. A matching fixture ID alone is not sufficient to
bind a charge to a particular upstream attempt.

| Identity | Authority and independent observation |
| --- | --- |
| `fixture_id` | The load scheduler puts a unique marker in its synthetic prompt; the loopback mock records the marker it actually received. This associates one planned request with its arrivals, not with execution or billing. |
| `upstream_attempt_id` | On each accepted synthetic mock arrival, the mock generates a fresh `chatcmpl-coreqa-` ID with 32 lowercase hex digits and writes it on that arrival's evidence. Its native response JSON `id` or every SSE data object's `id` carries the same value. The load client must parse the observed wire ID, not derive it from the marker, order, or time. Rejected malformed arrivals increment the mock's received counter but do not get per-ID rows. |
| `request_id` | NewAPI generates the local ID in `middleware/request-id.go`. The client observes it from the same HTTP response's `X-Oneapi-Request-Id`, independently of the body ID. Receipts, ledger and usage are then joined by that gateway ID, not by the prompt marker or mock ID. |

The mock never needs to know or echo the gateway ID. For the inspected source,
`relay/channel/openai/relay-openai.go` preserves the native body ID on buffered
and streaming Chat output. `pkg/privacy` rewrites model/error fields, not the
successful native completion ID. If the mock also returns its attempt ID in
the **upstream response** `X-Oneapi-Request-Id` header, the relay retains it
separately and does not replace the local client-response header. The ordinary
consume-log writer copies that value to `logs.upstream_request_id` for both
buffered and streamed requests. Require the recorded value to agree for this
normal synthetic flow; if a recovery path cannot preserve it, record the gap
rather than passing it as ordinary evidence. A nested stream diagnostic, when
present, must also agree. Neither log field substitutes for the observed ID.
Native source inspection is not evidence that both final Linux binaries return
this format in the current fixture; verify that before using either load leg.

## Acceptance constraints

- For a successful first attempt, require one unique fixture marker, one
  distinct gateway ID, one fresh native upstream ID, one matching mock arrival
  with the same marker and upstream ID, and the expected request-ID-indexed
  accounting evidence. Verify the entire mapping across the run; two client
  rows cannot claim the same upstream attempt or gateway ID. Additional mock
  arrivals for the same marker invalidate the single-dispatch claim even if
  only one success or charge appears. Preserve failed accepted-arrival rows and
  rejected-at-mock counters. The gate requires `received == accepted == row_count`;
  a rejected malformed arrival therefore fails coverage rather than disappearing
  as an unrecorded successful attempt.
- The buffered proof is the full successful native response, not a substring in
  a JSON body. The stream needs a valid terminal finish and `[DONE]`, no
  protocol error, and a consistent ID across parsed JSON frames. A partial
  stream can have a witnessed attempt without a successful terminal.
- Rejection with no mock arrival must have no consumption, zero actual charge,
  and no funding operation or an exact original reservation/refund sequence. Net
  debit of zero alone is insufficient. If a
  mock saw the marker but the client does not have an original wire ID, keep
  the request as unresolved: a timeout, non-200, disconnect or missing log
  cannot prove non-dispatch or a safe refund. An unmatched/duplicate/malformed
  witness or a changed downstream ID fails the corresponding gate, never
  backfilled from the prompt marker. Do not infer lost evidence equals no send.
- Archive the original attempt events and terminal counts separately. Compare
  mock-side received/accepted counts, evidence row count and drain state before
  claiming coverage. Preserve scheduler drops and first-attempt failures, never
  replace them by retries; only paired verified observations can contribute to
  same-request subtraction of mock latency. Do not compare a new parser's
  measurements as if they were historical harness results.

There is no production hook, real provider call, credential logging, or chat
body archive required. This says nothing about other protocols or about proving
delivery after an arbitrary real upstream/network failure. Keep the revised
mock and client parsers, verifier and source SHA together on both future
isolated test legs. Do not restart tests until the owner's hold is lifted.
