# Private one-shot native Chat transport: source, not release qualification

This slice keeps public selected ingress closed. It does not enable a route,
install credentials, create a financial owner, add a fallback or change ordinary
relay behavior. A nil/zero `service.ScopedChatDispatchPermit` cannot send.

`sendWithPermit` binds SHA256(exact decoded outbound bytes) and
SHA256(`POST\n` + exact frozen URL), then consumes the concrete service permit
immediately before the only `Client.Do`. The attempt copies body, target and CA
roots; copied wrappers share one CAS. Its transport is new and private for each
attempt: HTTP/1 only, no proxy, no reused connection, no keepalive, no compression,
no `GetBody`, no idempotency header and no redirect. Both307 and308 stay terminal
HTTP responses and are not followed. Request timeout covers dial, headers and
body; live deadline must be no more than10 minutes away. Header cap64KiB, complete
nonstream response cap8MiB, only one application/json content-type, no trailers.

`ClaimAcknowledged`, `Entered` and `Completed` are separate local facts. A claim
can be acknowledged yet context canceled before Do. Once Do is entered, even a
dial/TLS/header/body error is conservative delivery-unknown, not permission to
replay or refund. A complete HTTP200 response is not authoritative usage.
No prompt, response or credential is added to logs or journal by this slice.

## Still incomplete

The complete isolated flow remains missing:
`route -> original finite-Key auth/hold -> immutable pricing/input proof -> durable
claim -> permit -> send -> native terminal usage -> observe -> original settle`.

The original-owner issuer, isolated startup qualification and actual selected
credential authority are separate. A source-only callback, synthetic ACK,
readback or unknown COMMIT cannot replace them. Production old-writer exclusion
and real deployment egress are not proved. This initial consumer rejects streams
before claim; later strict SSE reader work must retain its own terminal guard.

## Authored tests, not run

No-network source tests cover missing/foreign/corrupt receipts, stream rejection,
deadline/cancellation, copied wrapper one-use, refused claim, zero concrete permit
and cancellation between acknowledged claim and Do. Opt-in loopback TLS tests
cover immutable exact POST, environment proxy avoidance, concurrent copies,
307/308 with zero second-target requests, truncated/oversized/trailer/compressed/
invalid-MIME/empty/400 responses, body cancellation, and server consuming a whole
POST then abruptly closing without a response. That ambiguous case records one
receipt and no terminal or retry. All positive test ACKs are synthetic, not PG
proof or financial acceptance. Do not infer billing correctness from them.

Only after the root's save/push and test gate on the integrated service API:

```sh
go test ./relay/channel -run '^TestScopedChatNativeAttempt' -count=1
go test -tags newapi_scoped_chat_transport_qa ./relay/channel \
  -run '^TestScopedChatNativeLoopback' -count=1
```

No test/build/SQL/listener/network call was run during authoring. Gofmt and
`git diff --check` are source checks, not execution evidence.

## Cloud recovery provenance

Original unarchived local commit843a392 was lost during cloud executor reset.
This is a reconstructed source candidate based on restored be6ff1a. Its described
contract and named scenarios preserve the intended behavior, but byte-for-byte
or original-SHA equivalence cannot be claimed. The reconstruction receives its
own commit and independently retained archive before further changes.

## Strict SSE source inspection, still NOT a live stream route

A separate private offline qualifier now rejects incomplete/ambiguous SSE rather
than estimating tokens. It requires stable response ID/model/created, one choice
index zero, assistant text only, exactly one stop/length finish, exactly one
explicit native usage object afterwards, DONE and clean EOF. All three counts
must be present exact nonnegative integers with prompt>0 and an exact sum; output
cannot exceed the frozen cap. It reuses the existing plain-native usage semantic
check. Cache/audio/extensions/other price tiers/tool output, duplicate keys,
partial bodies, missing usage or malformed terminal framing remain unqualified.

The input is capped at8MiB, each line64KiB, decoded JSON depth8/nodes256 and
65536 data frames. Accepted LF/CRLF raw bytes determine the immutable SHA256;
comments confer no authority. One data field per frame is intentionally narrower
than general SSE. No missing token count becomes zero, no text token estimator is
called and no settle/refund method is called. The evidence result is NOT a claim
or ledger capability. A future owned live stream sender must feed only its own
HTTP response, preserve client cancellation/backpressure and bind the evidence
to the original committed claim. Existing nonstream sender still refuses streams.

Authored no-network tests include complete native usage, explicit zero output,
bounded reasoning details, identity/shape/terminal permutations, escaped duplicate
JSON keys, cap violations, cache/audio/pricing extensions and malformed frames.
These are source tests only, not run. No TokenAuth bridge or public issuer was
added; genuine same-invocation auth/hold/claim integration remains a blocker.

## Subsequent private incremental receive wiring (source only)

The nonstream constructor still rejects streaming receipts. A distinct private
stream constructor now requires the exact frozen stream body to explicitly carry
`stream_options.include_usage=true`; it never injects that field after binding.
Its shared send path uses the same one-use attempt state, exact permit binding,
private HTTP/1 nonreuse transport and sole `Client.Do`. Switching the wrong mode
or omitting a frame sink refuses before claim/network. No auth issuer, selected
credential, public route or user-facing client writer has been added.

The strict reader is incremental, bounded to one frame (64KiB plus delimiter),
line64KiB, JSON depth8/nodes256 and8MiB total. Native completed usage also stays in
the original ledger's MaxQuota domain and configured request-token cap. Validated
nonterminal frames use a synchronous private backpressure sink; DONE is NOT
forwarded. The sink presently has only `_test.go` implementations. A full product
writer must still prove bounded context-aware writes and exactly one sanitized
post-header error/cancellation terminal. It must not use an unbounded detached
queue or turn a partial body/client disconnect into a refund/retry permission.

After native usage+DONE+clean EOF and transport trailer/context/close checks, the
owned receiver wraps evidence with exact attempt and request context. Only the
concrete permit entrypoint additionally binds its permit; synthetic callback
receives keep nil permit. Standalone byte inspection cannot mint this envelope.
It is still private source evidence, NOT a cross-package settlement capability.
The future adapter must bind original auth/body/price/route/hold, persist terminal
observation and settle the original owner before presenting successful client
completion. No such adapter is claimed here; default production ingress is closed.

Additional authored opt-in loopback source tests force first-frame delivery before
the server sends the rest, check exact outbound stream/Accept, hold DONE, and
verify partial EOF/client cancellation never grant terminal evidence or allow a
second wrapper to send. No network/test/build/SQL was executed. The ordinary
request path and TokenAuth remain unchanged.

Independent source review tightened the terminal barrier: NOT ONLY DONE but
also the finish_reason and usage frames are retained. Only preceding content
frames can reach the sink. At most three bounded terminal frames are carried in
the owned evidence envelope for a future original-ledger adapter; incomplete or
malformed terminal input exposes none of them. This avoids a success-looking
finish reaching a client before later missing usage, malformed suffix or EOF
failure. The receiver still does not supply a production client writer, ledger
adapter, permission issuer or any route activation.
