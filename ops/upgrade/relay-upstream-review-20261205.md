# Relay upstream adaptation, 2026-12-05

Status: source adaptation only. No test, build, benchmark, live upstream request,
production configuration, or deployment has been run for this change. The owner
requested that the complete improvement batch be integrated and pushed before
running tests.

Base: `29bd94b09f5a93a8dd4a37c35be0ef4ca774ea30`.
Official main read from Git at review time:
`6e40d9a639ff048ac4e0ac6634b724a8c16215cb`.

## Included source changes

- [b6977863258161e6f8e3a574c39d55920a2034ac](https://github.com/QuantumNous/new-api/commit/b6977863258161e6f8e3a574c39d55920a2034ac): OpenAI first-output timing no longer latches on role-only, empty, usage-only or error frames. The predicate is evaluated only until the first output. Existing conversion and billing terminal handling are preserved, not replaced with the upstream handler. Tests use deterministic read boundaries instead of wall-clock sleeps.
- [16369071a17e9a34615d5fb6068a215ef25bd6c6](https://github.com/QuantumNous/new-api/commit/16369071a17e9a34615d5fb6068a215ef25bd6c6): `/pg/` is normalized to `/v1/` for request-path filters, route matching, route-level passthrough, and provider hooks. The original HTTP path, query, playground detection, and group/auth context are unchanged. The fork's current `RelayRoute` API is retained; the not-yet-integrated provider-route enablement API is not imported accidentally.

Three timestamps are deliberately separate: `FirstUpstreamEventTime` includes
metadata frames, `FirstResponseTime` is upstream output as above, and
`FirstDownstreamContentTime` is the fork's existing first successfully flushed
native Chat output. The `relay_timing` first-upstream-event field keeps its old
meaning. This is a metric accuracy change, not evidence of reduced latency.

## Remaining review decisions

- [6e40d9a639ff048ac4e0ac6634b724a8c16215cb](https://github.com/QuantumNous/new-api/commit/6e40d9a639ff048ac4e0ac6634b724a8c16215cb): footer sanitization is assigned to the console workstream.
- [fde819b05](https://github.com/QuantumNous/new-api/commit/fde819b05): anonymous user-group lookup is already gated by `userId > 0` in the fork, with extra exclusive-group/projection rules. Do not overwrite the handler.
- [50a976702](https://github.com/QuantumNous/new-api/commit/50a976702): model-not-configured 404 versus temporarily unavailable 503 needs adaptation to token routing, exclusive groups, pinned continuations and config generations; no direct cherry-pick. The fork also intentionally fails closed on channel lookup errors rather than hiding them while trying other groups.
- [5ff8157dd](https://github.com/QuantumNous/new-api/commit/5ff8157dd): tool-schema union flattening weakens/reconstructs constraints. Do not combine it with this transport/timing fix without converter semantics and lost-constraint coverage.
- [3333fc676](https://github.com/QuantumNous/new-api/commit/3333fc676): Gemini missing-usage fallback changes derived billable quantities. Requires billing-owner review rather than importing estimates as authority.
- [1c0b4d647](https://github.com/QuantumNous/new-api/commit/1c0b4d647): subscription-overrun settlement changes billing rules; not absorbed here.
- [944464420](https://github.com/QuantumNous/new-api/commit/944464420), [0c1be7b1a](https://github.com/QuantumNous/new-api/commit/0c1be7b1a): provider route controls/module extraction are larger API changes, not prerequisites silently pulled into playground normalization.

The existing `PreserveFailedRequestBilling` guard remains ahead of the retry
decision: uncertain submitted work keeps its owner and does not authorize another
generation. Completed/handled SSE failures and cancellation stop retries. This
patch does not loosen budgets, replay uncertain requests, or create a new billing
owner. Existing same-request and stream-failure regressions must accompany the
new focused assertions after integration.

## Pending focused checks, not run

- `go test ./common -run '^TestNormalizeRelayPath'`
- `go test ./relay/common -run '^TestInitChannelMeta'`
- `go test ./relay/helper -run '^TestStreamScannerHandler'`
- `go test ./relay/channel/openai -run 'TestHasOpenAIStreamOutput|TestOaiStreamHandler_.*FirstResponse|TestOaiStreamHandler_ZeroOutput|TestNative|TestOpenaiBufferedNativeChatUsageEvidence'`
- `go test ./relay/channel/advancedcustom ./relay/channel/providerplugin -run 'TestPlayground'`
- Existing relay no-replay, early/post-header failure and client-cancel regressions.

No pass counts should be attributed to this unexecuted source checkpoint.

## Follow-up source audit: retry and terminal boundaries

`FirstUpstreamEventTime` is deliberately request-scoped across channel attempts;
it feeds only the ingress-to-first-event metric, never an individual entry in
`Upstreams`. Each HTTP attempt retains its separate transport timing. Channel
metadata initialization does not reset the request event or assert delivery.
A regression source asserts this scope and the separate downstream marker.

The output predicate only controls a timestamp. Every frame still goes to the
existing handler, including empty metadata and a chunk combining content with a
finish reason. Added regression source verifies that the only content in such a
chunk is delivered exactly once, both with `[DONE]` and with missing terminal;
the latter must still fail rather than becoming a completed response. Neither
new regression has been executed.
