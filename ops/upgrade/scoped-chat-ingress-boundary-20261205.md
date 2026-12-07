# Dormant native Chat ingress boundary (source-only)

Parent: `cf3d08cf2d68de9154b3d30cc87b301ad4afb9f4`.

## Scope and current stop

Only the exact registered `POST /v1/chat/completions` adds a dormant middleware
before `Distribute`. It stays on the same `/v1` parent after route tagging,
performance checks, TokenAuth and ModelRequestRateLimit. The terminal handler
is the original `controller.Relay(...RelayFormatOpenAI)`. Claude, Responses,
Playground, completions, tools, images, WebSockets and other routes are unchanged.

The exported middleware always constructs `armed=false`. There is no setting,
flag, environment variable or startup caller that arms it. With false, it calls
the original next chain without pinning, reading options/body, setting markers,
validating shape or selecting another policy. The private armed constructor is
only for isolated source fixtures, not an operator enablement interface.

In that fixture, a missing/corrupt pin or unavailable policy is a fixed redacted
503. Valid global/non-target pins preserve the original body and next chain.
Selected requests obtain shared storage with the minimum of the existing global
limit and the 1 MiB decoded inspection budget. Cached storage is
size-checked before Bytes; legacy cached byte slices are checked before storage
creation. ContentLength remains only a hint, including after decompression.
Fresh readers consume at most budget+1 decoded bytes for overflow detection and
retain the original close/sticky-error behavior. This cap applies to the exact
selected **post-auth forwarding path**, not all traffic from a target account:
TokenAuth may use configured call-interception logic to decode/store a body and
answer terminally before this guard. The existing decompression middleware also
runs earlier; its codec working memory is not bounded to 1 MiB by this change.
Neither authentication/interception nor decompression is changed here. Shared storage ownership stays
with `BodyStorageCleanup`; this middleware does not close it or rewrite bytes.

Too-large selected bodies return 413; unreadable/unsupported raw bodies return
redacted 400. A client-canceled selected request is aborted with the existing
499 convention. Even a valid selected pure-text request returns fixed 503
**before Distribute, plugins, parsing/estimation, holds, billing or upstream
send**. This is a staged stop, NOT successful selected forwarding and NOT a
proof that the rest of the application is isolated or production-ready.

## Required next proof, not implemented here

A future trusted selected handler or explicit typed argument must make the
pinned request mandatory downstream; do not infer selection merely by finding
(or failing to find) a marker. Fully erased markers must never silently turn an
armed selected request into a legacy request. Downstream must read the original
pin, not call Pin again or re-read current policy to fill missing evidence.

Before lifting this hard stop, integrate and qualify the exact raw-body to DTO
handoff, frozen negative plugin plan policy/freshness, permitted native sender,
authenticated original owner/Key, immutable price and original hold, final-wire
proof, fault/drain/recovery and exact one-settlement invariants. Existing policy
seams alone do not grant that permission. No startup activation is included.

## Verification status

Source inspection and format/diff checks only. No Go build/test, app, SQL,
container, production access, real inference/payment, public push or activation
was performed. Added (not executed) fixtures cover dormant byte transparency/no pin, global
and non-target passthrough, selected valid/invalid hard stops before downstream,
body overflow including compressed decoded size, cached size before copying,
unchanged memory/disk storage cleanup and replay, sticky read failure, global
limit precedence, auth/rate/plugin refusal and cancellation. Static route-source
fixtures pin the native parent and handler order and the literal false wrapper.
Auth/rate refusal uses synthetic earlier middleware, not live auth or Redis;
these sources do not constitute an executed production-aligned acceptance.
