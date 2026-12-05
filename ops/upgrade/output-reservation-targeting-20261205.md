# Targeting the existing bounded text reservation pilot

This optional process setting changes **who uses the existing reservation
enforce checks**, not actual prices, funds source, terminal accounting, or
ordinary access. It is empty by default. No database option or migration is
added. See [the bounded pilot contract](output-reservation-20261205.md).

Set `BILLING_TEXT_OUTPUT_RESERVATION_TARGETS` only in a controlled isolated
deployment, to a comma-separated list such as `7:chat,7:responses,18:claude`
(example IDs only). Each pair names one internal user account and one exact
ordinary HTTP ingress route. It is **not** a Key value, username, model name, or
a list of accounts crossed with a list of protocols.

| Name | Ordinary registered route |
| --- | --- |
| `chat` | `POST /v1/chat/completions` (OpenAI Chat) |
| `responses` | `POST /v1/responses` (ordinary OpenAI Responses, excluding separately owned task-plugin requests) |
| `claude` | `POST /v1/messages` (Claude Messages) |

- Set the global `quota_setting.output_reserve_mode` to `off` (or leave it
  absent) when evaluating this scoped pilot. Global `observe` and `enforce`
  continue to govern requests exactly as before and take precedence over this
  list. A fixed redacted warning reports the conflict; it prints no account IDs.
- Unmatched ordinary traffic keeps the original policy. For matched accounts
  and routes, unsupported caps, pricing, adaptors, and final wire payloads are
  rejected before the attempted upstream send. They are not downgraded to
  legacy billing. Passing eligibility does not establish a supported quote.
- Empty means no scoped change; malformed nonempty config rejects startup
  before database or listener initialization. Lists are capped at 128 distinct
  pairs and 4096 bytes. Wildcards, duplicate pairs, and protocol aliases are
  invalid. Actor identity comes from valid Key ownership in the ordinary
  `/v1` route, never request metadata.
- Apply the same explicit config to all gateways serving the selected traffic,
  or keep selected traffic on the designated isolated gateway. Do not assume
  that this process setting is synchronized by Redis or the option table.
- For rollback, remove the setting and restart/drain only the isolated
  gateways. Already running requests preserve their reservation mode, quote
  and original owner; the setting is not authorization to release any funds.

The new fixtures cover exact matching, no cross-product, startup parse failure,
global precedence, an authenticated identity mismatch, unchanged unmatched
requests, missing caps, unsupported DTO/egress, and same-owner outbound top-up.
These are source fixtures, not production billing or load results. Run existing
same-owner PostgreSQL and loopback upstream regressions after the source freeze
before considering wider deployment.
