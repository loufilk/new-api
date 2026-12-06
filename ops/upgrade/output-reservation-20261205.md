# Bounded text output reservation pilot

This patch changes only the opt-in **reservation**. It does not change the
price, wallet source order, actual usage, or final cost. The original
PostgreSQL billing owner remains authoritative. Estimates are not receipts.

## Modes

Option: `quota_setting.output_reserve_mode`. Existing databases default to
`off` and need no migration.

- **off** (or absent/empty): legacy request and billing behavior, without the new
  final-body inspection.
- **observe**: record an administrator-only proposed budget and status. Do not
  add a hold, change trust/settlement, mutate the wire payload, or reject traffic.
- **enforce**: reserve using the estimated text input and declared output cap,
  and raise that same owner's hold if the final outgoing body increases the
  quote. Unsupported requests are rejected before upstream dispatch with 400;
  unaffordable requests with the existing 403. Earlier holds are not reduced
  by a later attempt. Do not enable globally.

Mode and reservation multiplier are captured per request. Switching off changes
new requests only, not already-held funds.

## Coverage

Enforcement covers selected OpenAI/Anthropic HTTP adaptors and explicit
single-candidate text Chat, Claude Messages and Responses payloads.
Interpret the final wire output limit in its own protocol: Chat
`max_tokens` or `max_completion_tokens`, Claude `max_tokens`, Responses
`max_output_tokens`. A field belonging to a different protocol is not proof.

**Gemini is observe-only.** Counted output can include candidate and thought
tokens separately and can include other modalities. The first pilot does not
assume `generationConfig.maxOutputTokens` bounds their combined billed amount.
Native Gemini input, the initial or fallback Gemini adaptor, and final Gemini
wire formats are explicitly excluded from enforcement. Off/observe continue
to forward and never authorize a new hold on Gemini's estimate.

Not covered: server continuation/context IDs, file/media/opaque signed input,
tool declarations and search-preview fees, multiple candidates, legacy/batch
completions, WebSocket/Realtime, non-HTTP SDK/plugin paths, uninspectable
bodies or unbounded expression arithmetic. Other existing image/task/audio
billing contracts are not rewritten by this flag.

Both global `enforce` and a scoped enforcement request reject the final wire
presence of opaque vendor/search/legacy-function controls, and Claude
`mcp_servers`, `container`, and `context_management`. These can introduce
work or server-held context not bounded by the inspected local text. The
presence check also rejects empty/null forms and casing aliases, including
values introduced by the last parameter override. This is not a new ban in
`off` or `observe`; their existing forwarding and inspection behavior remains.
Strict inspection also rejects duplicate or noncanonical case-folded spellings
of the top-level input, output-cap and other eligibility fields it inspects.
This does not claim complete nested JSON or provider semantic validation.
The request-captured mode controls this check through retries. Refusal happens
before growing the original hold or calling the upstream; an initial hold may
already exist and remains subject to the original never-dispatched refund rules.
No pricing or settlement arithmetic changes. Ordinary nonempty tool declarations
were already excluded; this does not add a separately priced tool allowance.

This narrower eligibility check has only authored regressions in this update;
it has not yet been compiled or executed in the current round. It neither
identifies the cause of the six production examples nor proves a provider-wide
upper bound.

The final body inspection is limited to 8 MiB. Input is re-estimated from the
complete outgoing text, with serialized byte length as a conservative floor.
Provider-added invisible tokens cannot be certified by local estimation.
Output caps must be respected by the upstream. An unexpectedly higher actual
amount may still require existing settlement review; this is not a guarantee
against all balance-related or upstream outcomes.

The expression interval considers both conditional branches and bounds
non-negative usage categories. Unsupported expressions are not guessed.
Conservative alternatives can substantially overreserve. Strict mode does
not use locally estimated, incomplete, or flagged unconfirmed actual usage,
or an invalid/clamped settlement expression. It keeps the existing durable
hold for recovery rather than assuming a charge, refund or second dispatch.
Terminal usage provenance must remain integrated with provider adapters.

## Isolated regression

Use a **fresh disposable loopback PostgreSQL database** and the repository Go
version. Service tests create and clear fixture tables; do not point them at
any used database. Tests retain normal database durability:

```sh
go test ./pkg/billingexpr -run '^TestReservation' -count=1
TEST_SERVICE_POSTGRES_DSN='postgres://qa@127.0.0.1:56566/billing_recovered?sslmode=disable' \
  go test ./service -run '^(TestTextOutputReservation.*|TestWalletFundingEligibleOrderSpendsBonusThenRewardThenPaid|TestWalletFundingIneligibleModelSpendsRewardBeforePaid|TestSubscriptionReserveUsesTargetDeltaWithoutDoubleCount|TestSubscriptionReservationOldPeriodSnapshotUnknown|TestPolicyPreservingSettlementFinalMoreLessAndReplay|TestBillingLifecycleReservationCommitAckRecovery|TestBillingLifecycleUnknownDeliveryNeverAdmitsRefund|TestBillingSettlementSurvivesCancelledClient)$' -count=1
go test ./relay/channel -run '^TestTextOutputReservationActualHTTPDispatch$' -count=1
```

The real PostgreSQL cases verify paid-wallet and Key reservations: three
synthetic amounts (`1064→1274`, `96→172`, `74→960`), one account with
12 simultaneous Keys and room for only five 200-quota holds, repeated exact
settlement, pre-dispatch insufficient funds, and unknown usage retained without
refund. Separate existing money-contract regressions cover bonus/reward/paid
order and refunds and subscription-period/replay behavior; that does not turn
them into strict-mode tests. The real HTTP sender tests use loopback upstream
and a billing stub, separately from the PG tests. They assert zero dispatch
when rejected and original bytes/legacy estimate context preserved when sent.

This is a reconstructed patch from source review evidence after a cloud
executor reset. It should be identified by its new commit, not by the earlier
unavailable commits. Regenerate evidence on any integrated candidate SHA.
These tests are not full protocol coverage, production load, actual upstream
calls, a rolling rollout, or permission to touch real balances.
