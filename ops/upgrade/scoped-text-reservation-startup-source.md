# Scoped output-reservation startup unit: not wired or qualified

This source-only unit has no `main.go` caller. Its tests have not run. It opens
no resources itself and does not enable a pilot in this change. Do not interpret
the unit's presence, parse success or description as runtime or financial
qualification. Existing global `quota_setting.output_reserve_mode` semantics
are unchanged.

## Exact launch contract for a future integration

The future caller must explicitly supply both the new versioned launch arm
`BILLING_TEXT_OUTPUT_RESERVATION_LAUNCH=scoped-text-v1` and the existing nonempty
`BILLING_TEXT_OUTPUT_RESERVATION_TARGETS` scope. The original scope parser remains
authoritative. Unset/off launch preserves the old inert TARGETS behavior, even
when stale scope text is invalid. Migration and CLI jobs remain exempt.

The plan stores scope inside a closure; its printable summary contains only the
version and number of pairs. No identity list, Key, request or secret is logged.
An enabled configuration failure aborts before resources, with a fixed message.
The plan is immutable startup configuration, not an administrator runtime toggle.

## Precise future integration locations (not edited here)

On the reviewed `5e606f2` source:

1. In `runApplication`, after `common.InitEnv` and before
   `registerStartupExtensions`, `InitIM21Databases` or `initServingResources`,
   prepare and bind only for serving, not `mode == model.IM21Migrate`. CLI already
   exits in `main` before this function. Read environment once; never reparse per
   request or after saved settings are loaded. Keep the returned option callback.
2. Immediately after `model.InitOptionMap` inside resource initialization, invoke
   that callback if non-nil. Thread it through explicitly without a new global or
   moving worker startup. It calls the existing conflict logger; global observe
   or enforce continues to override scoped selection, without another hold.
3. Do not substitute the full local writer-observation runtime: its clean result
   is intentionally not permission to close pools. Separately prove ownership of
   in-flight refunds and recovery before touching shutdown behavior.

This document is not authorization to apply those wiring changes or start a
process. The launcher used for eventual tests must remain a separate fully
isolated PG/Redis/mock-upstream fixture with no external network.

## Transport and recovery boundaries: activation remains HOLD

The scope selects only exact registered Chat, Responses and Messages ingresses.
`PrepareTextOutputReservation` retains the original `BillingSession` and
`CheckTextOutputReservationTransport` excludes provider plugins, AWS/Vertex SDK,
Gemini, unsupported routes and other API types in enforce mode. On the reviewed
source, `GetAdaptor` maps the permitted OpenAI and Anthropic API types to their
HTTP adaptors. Text OpenAI and Anthropic senders reach `DoApiRequest` and
`doPreparedChannelHTTPRequest`, which rechecks the final outgoing body before
HTTP dispatch. Retry selection rechecks transport in `service/tiered_settle.go`.
That source path inspection is not proof of every extension's behavior or of
pricing bounds for unknown upstream behavior. Request-plugin hooks execute code
before the final send; this unit does not sandbox or certify their possible
network side effects. No arbitrary blind sender is authorized by this helper.

Real activation remains HOLD until the integrated candidate demonstrates exact
selected-request handling and zero billable sends on every unsupported path,
parameter override or routing retry; original-owner refund; cross-Key same-user
reservation total; unknown commit/usage recovery; and single settlement. Use an
isolated combined master to cover actual recovery startup: a slave bypasses
`billing-settlement-recovery` in `StartRuntimeWorkers`. Explicit SQL-only fixture
calls are a different test and must not be described as master takeover.

Conservative reserve is still an estimate, not a guarantee against provider-added
invisible usage. No fee, wallet-source ordering, refund policy, price expression,
global setting, Key permission, schema or historical data changes in this unit.
