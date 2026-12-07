# Ordinary text reserve arithmetic extraction (source only)

Baseline: `c5b77fd873efa6daf2d557e1a41c3b17d108f114`.

Three private scalar arithmetic functions preserve the existing before-group
estimate. No new pricing reader, pool, SQL operation, caller, admission path,
funding route, or retry behavior is introduced.

- Invalid input and output-cap checks remain before any price access.
- A nonnil tier snapshot still takes precedence over legacy `UsePrice`. The
  existing expression bound is evaluated first; only after success are its
  captured quota unit and multiplier used in the original operation order:
  `cost / 1e6 * quotaPerUnit * max(1, multiplier)`. This keeps even the legacy
  reserve behavior for fixed expressions; it does not change actual pricing.
- Legacy fixed price reads the live quota unit only in that same branch and
  multiplies in the same order. Legacy ratio still selects the largest of its
  current five cache ratios and 1, then uses the existing input multiplier,
  completion ratio and model ratio without reassociation.
- The wrapper still rejects a negative/nonfinite pregroup value before group
  multiplication; uses `common.QuotaRoundStrict` (half away from zero, typed
  int32 clamp) on the same product; uses the minimum-one only for non-tier with
  a positive pregroup and ratio; and applies the original integer reserve floor
  last. It does not substitute legacy initial quote truncation, decimal actual
  settlement, or group-retry arithmetic. Later quote state and original owner
  application are untouched.

## Positive scoped Chat remains on HOLD

This extraction does not make an estimated token/cost bound authoritative, and
must not be used to infer a provider's hidden/context/cached input, billable
output/cap semantics, source ownership, or payment authority. Immutable policy,
trusted original body/DTO and actual selected native sender/attempt/Key/group
and tariff are required before any new hold; replayed held rows are not one-use
wire authority. The prospective sender's owned bytes do not expose `GetBody`;
never build a replay hook merely to call the old generic final guard. No send,
additional hold, fallback, configuration change, settlement or refund is wired.

Source regressions compare exact result bits and typed errors to the baseline
quote, with literal arithmetic examples, tier branch precedence, unsupported
expressions, ratio/cache cases, half-boundary and minimum-one, group zero and
invalid cases, old floor, overflow, and invalid token short-circuit. Only gofmt,
Git source/diff checks and private archival were used. No tests, build, runtime,
SQL, deployment, or push was executed.
