# Scoped Chat billing handoff: source-only refusal

Baseline: `cf3d08cf2d68de9154b3d30cc87b301ad4afb9f4`.

`CheckScopedChatBillingHandoff` is a separate, intentionally **uncalled**
pre-estimator checker. It is not inserted into `PrepareRequestBilling` or any
route. No positive admission, original-body receipt, quote, wallet freeze,
native sender proof, startup activation, or production capability is supplied.
Even the structurally supported case returns HTTP 503 with skip-retry. There is
no successful `nil` return and no call to ordinary billing on refusal.

What it can check without side effects:

- Existing positive immutable ingress pin and actual RelayInfo owner, original
  Key, exact registered native Chat route/format and request-context lineage.
  Missing, corrupt, unselected or global-mode pins refuse; it never calls Pin or
  re-reads live configuration to make a replacement decision.
- Concrete nonnil GeneralOpenAIRequest, exact original model, stream flag and
  one bounded positive output cap. Pure model grammar reuses the existing
  classifier with a bounded model-only probe, **not original-body evidence**.
- Only primitive string/text-block messages and narrow native controls.
  Unknown nonzero DTO fields, nil-vs-empty tool declarations, media and cached
  parsed media, continuations, reasoning, extensions and arbitrary method-
  bearing content refuse. A shallow allowlist plus IsZero preserves unknown
  field rejection without invoking DTO or custom content methods.
- Text bytes and node counts are bounded before traversal. No body read,
  GetTokenCountMeta, estimator, media lookup, log, quote or wallet method occurs.

The original raw shape still cannot be reconstructed from a DTO: JSON duplicate
keys, ignored null/unknown fields and transformations may already be lost. The
checker therefore deliberately refuses even a valid-looking DTO. The media
cache regression covers a string Content that masks earlier parsed media.

## Required before any future wiring

1. An explicit authenticated, armed route contract must distinguish ordinary
   requests from an armed request whose proof disappeared. Do not infer this by
   sniffing whether a pin exists in ordinary PrepareRequestBilling.
2. Preserve a trusted bounded original body/parse receipt, not fresh serialized
   DTO bytes; bind owner, Key, request, model, cap and immutable plugin plan.
3. Validate before any pre-estimator side effect, preserve existing sensitive-
   text moderation and retry moderation, and do not rebuild live plugin plans.
4. Bind the actual selected native sender/channel/group/attempt and tariff;
   reject task/provider, conversions and unsupported pass-through. Check retry
   adjustments before increasing a hold and final wire before upstream .Do.
5. Prove original-owner no-send refund, durable ambiguous delivery/recovery and
   exactly-one settlement with production-aligned isolated PostgreSQL/Redis.

## Validation status

Tests are authored only. **No tests, build, SQL, runtime, network request,
benchmark, push or production operation has run for this change.** Existing
service pin tests cover positive/negative decisions and lineage independently;
they do not prove this new caller complete. New tests cover primitive DTO bounds,
unsafe fields/media/cache, no custom method calls and no missing-pin re-Pin.
The cloud checkout has no `gofmt` executable in PATH or /usr/local or /opt;
formatting and compilation remain unverified.

Ordinary/global and unselected requests continue through the byte-identical
existing PrepareRequestBilling implementation. Existing estimation, sensitive-
text moderation, legacy pre-consume, settlement and recovery are not edited.
The exact baseline-versus-candidate textual hashes are recorded below as static
source evidence, not runtime or monetary acceptance.

- Entire existing code from PrepareRequestBilling through EOF: both sources
  SHA-256 `be348041f68acdd7f917a19d0a805210f7a9739e3accabd19e3327900c1df154`, 10626 bytes, exact match.
