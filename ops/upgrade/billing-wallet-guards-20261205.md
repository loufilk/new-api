# Wallet reservation and buffered-usage repair checkpoint

Development-only, based on `29bd94b09f5a93a8dd4a37c35be0ef4ca774ea30`.
No tests, builds, PostgreSQL/Redis services, benchmark or live upstream calls have
been run for these changes. The owner has paused all testing until the integrated
candidate is complete and saved to a development branch.

## Narrow changes

1. A settled, refunded or task-owned BillingSession can no longer report a
   successful Reserve/ReserveBeforeSubmit, even for zero/already-covered quota.
   It returns the existing ErrBillingFinalized without obtaining new funds.
2. Native buffered OpenAI Chat automatic recovery requires explicit, internally
   consistent final text counts before fallback. Cache/tool/nonstandard or
   post-processed usage remains outside this recovery pilot. The final service
   checks the fields again. Ordinary-text proof additionally checks raw tools:
   `tool_calls` may only be absent, null or an empty array; malformed/nonempty
   arrays and any legacy `function_call` field do not confer recovery authority.
   This does not change the decoded response, normal usage counts or prices.
   The existing v1 snapshot and original owner/Key
   contract are unchanged. Old empty recovery snapshots remain manual.
3. In strict output-reservation mode only, native buffered Chat missing a field
   or final completion marker records unconfirmed usage. An explicit zero is
   distinct from a missing completion count. Valid cache counts are not rejected
   merely because the stricter automatic-recovery pilot excludes cache requests.
   A supported `content_filter` terminal with complete explicit counts likewise
   keeps its existing ordinary settlement policy, without enabling automatic
   ordinary-text recovery. Missing counts still remain unconfirmed.
   Missing-input fallback always records local-estimation provenance. Legacy-off
   numeric price calculation and response fallback are not changed.
4. New positive Key holds check locked current status and expiry, and unlimited
   authority is the intersection of the original request and current database
   flags. A changed cached unlimited flag cannot bypass a now-limited budget.
   The atomic transaction rolls back source changes if this check fails.

This is NOT a guarantee of a final Key recheck before every provider attempt:
zero-extra-hold/replayed reservations are not forced into another token query.
Settlement and refund continue using the original credential identity even if
it has since been revoked; they do not reactivate authentication or move charges
to a replacement Key. Recovery does not resend the upstream request.

## Existing coverage and effects that must not be oversold

The existing ReserveBillingFinalization user lock plus source and Key update is
already atomic across Keys. The supported strict path does not need a second
account-exposure counter. Default `off` and unsupported protocol paths are NOT
therefore covered by enforced output budgets.

Observed recovery snapshots currently bring per-user and channel usage updates
inside the wallet terminal transaction. This can increase lock hold times; this
repair is correctness work, not a demonstrated latency improvement. Moving those
counters outside requires a durable idempotent projection and mixed-worker
compatibility, which this patch does not introduce.

## Deferred verification (do not execute until release coordinator clears)

- Unit: terminal Reserve, buffered usage presence and narrow eligibility.
- Isolated PostgreSQL 18.6: original 1-to-14 recovery, lost commit ACK, concurrent
  workers/replay, old empty snapshots unchanged; revoked/expired Keys block new
  positive holds but old original-owner terminal adjustment stays consistent.
- Locked-token scenarios use an empty disposable database via
  `TEST_LOCKED_TOKEN_POSTGRES_DSN`; never a production DSN.
- Integration: actual handler through router and durable wallet, not a manually
  set marker alone; exact request ID joins, zero repeated provider dispatch.
- Same-condition final performance comparison after code review, not the old
  unfinished candidate run. Keep strict/default modes distinguished.

Credential checks follow server-side validity/expiry and generic error principles
from the OWASP Authentication and Session Management Cheat Sheets, read 2026-12-05:
https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html
https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html
No broad ASVS compliance claim is made; affected checks remain unexecuted.

## Pre-dispatch error classification

Only source-proven `ErrTokenInvalid` is now `access_denied` / HTTP 403, for
initial durable reservation and an existing session's extra hold. It never
selects another funding source. Token quota exhaustion retains
`pre_consume_token_quota_failed` / 403. Both are SkipRetry.

The existing-session fallback previously labeled every raw error as
`insufficient_user_quota` / 403. Known wallet/bonus/subscription quota failures
remain 403; a retired original subscription period remains a quota refusal.
The existing subscription `used exceeds total` text is unchanged but now wraps
an explicit sentinel, avoiding driver-message substring matching. A finalized
owner is now `request_rejected` / 403, not an alleged quota failure. Unclassified
SQL/timeouts/missing-record/invariant failures become `update_data_error` / 500,
SkipRetry. Existing typed API errors keep their original declared response.
All new mapped messages are generic/localized and preserve their error cause
for internal `errors.Is/As`; no DB address or credential detail is returned.
No terminal settlement/refund mapping or charging policy was changed.

Deferred regression source now covers wrapped Key expiry/revocation versus DB
failure, token/wallet/bonus/subscription quotas, terminal owner, timeout/cancel,
non-sentinel lookalike text, existing typed API errors and protocol-safe messages.
This remains written-only coverage, not an executed result.
