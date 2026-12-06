# Ordinary financial writer source boundary

Source audit baseline: `29bd94b09f5a93a8dd4a37c35be0ef4ca774ea30`.
This patch does **not** implement, admit or migrate quota lanes. It is independent
of the sealed lane schema and transition-planning experiment. No tables, flags,
funding factories, dispatch paths, retry policies or billing prices are added.

## Two early guards

* `ReserveBillingFinalization`: allow only `wallet` and `subscription` before
  beginning SQL, claiming a request, locking a user or invoking either callback.
  An unsupported source returns the existing unsupported-receipt classification
  `receipt_invalid / review_required` rather than reaching later source work.
* `validateBillingSourceWithWalletTimingTx`: move the existing unsupported-source
  rejection before the root-wallet lock. Its classification remains
  `source_evidence / review_required`.

Do not apply this guard to `ApplyBillingTokenDeltaTx`: that helper intentionally
accepts partial, source-less identity DTOs from already-owned task/MJ mutations.
It is not an independent ordinary request-owner claim.

## Complete direct caller audit at this baseline

`ReserveBillingFinalization` has one production caller,
`service/billing_reservation.go:reserveDurableLocked`. Its initial and extension
callers are:

| Caller | Source boundary before reserve |
| --- | --- |
| `BillingSession.preConsume` | `durableTerminalSource` permits only wallet/subscription and the host-owner capability |
| `BillingSession.reserve` | same durable-source check; alternate funding retains its existing separate path |
| `BillingSession.reserveObservedRealtime` | rejects unless the same durable-source check succeeds |
| `PreConsumeFreeRealtimeBilling` | explicitly creates wallet funding and requires durable-source capability |
| `ReserveMidjourneyBilling` | explicitly creates wallet funding and requires durable-source capability |

`captureBillingIdentity` always gets `Source` from `funding.Source()`, **not**
`RelayInfo.BillingSource`. This includes lazy initialization of manually created
sessions. Built-in wallet funding returns the literal `wallet`; built-in
subscription funding returns `subscription`. `NewBillingSession` chooses those
explicit factory keys. There is no empty-source normalization at this owner
entry. Normal subscription authorization initially lacks subscription ID/period;
the source callback fills them, so the new entry guard checks the source alone,
not the full held-receipt shape.

The direct test callers in `billing_finalization_test.go`,
`token_locked_mutation_postgres_test.go`, and `wallet_lock_timing_test.go` all
construct explicit wallet authorization. No direct initial/extension caller
uses an empty source.

`validateBillingSourceTx`/`validateBillingSourceWithWalletTimingTx` production
callers are exhaustive below:

| Caller | Validation already preceding source evidence |
| --- | --- |
| `CommitBillingTask` | `claimBillingFinalizationTx` validates the source; free task creation explicitly requires wallet |
| `CommitMidjourneyBilling` | wallet-only argument check plus validated common claim |
| `RequestBillingRefund` | validated common claim; requires an existing held owner |
| `ApplyBillingRefund` | stored receipt validation before state/evidence work |
| `settleBillingFinalization` | validated common claim, measured-amount and owner-state checks |

The direct source-evidence test in `token_locked_mutation_postgres_test.go`
constructs a wallet receipt. `claimBillingFinalizationTx` and `receipt.validate`
already reject an empty/unknown source; existing corrupt/historical source-less
owner rows were not executable through these paths and are not rewritten here.

### Legacy/empty-source paths preserved

* `service/billing.go` without a BillingSession uses its existing
  `PostConsumeQuota` fallback, not the guarded reserve function.
* `service/task_billing.go` allows empty historical task source and constructs a
  partial identity for `ApplyBillingTokenDeltaTx` after task-owned funding work.
* `service/midjourney.go` constructs the same partial identity for debit/refund.
* Normal `terminalReceiptLocked` retains the original source from the funding
  identity. No valid empty-source owner is converted to a wallet here.

This is a source compatibility audit, not a live-data validation. Malformed or
unsupported callers now fail earlier, so a database outage or identity collision
will no longer take error precedence over their unsupported source.

## Regression sources and execution status

**Written, not executed.** The user's stop-testing instruction is in force. No
build, test, PostgreSQL instance, migration or service was run for this patch.
Only formatting and static diff inspection are allowed at this stage.

`model/billing_ordinary_source_guard_test.go` covers:

1. Empty/unknown/lane/whitespace/case-variant source rejection for initial and
   extension calls with a deliberately unavailable DB; zero callbacks and no
   prepared-reservation authority.
2. Source-evidence refusal with a nil transaction, proving it must not reach a
   wallet lock/ledger query even through the wrapper.
3. An opt-in real-PG fixture which refuses a nonempty database: wallet and
   subscription initial authorizations reach the atomic callback; callback
   failure rolls the owner back; zero wallet hold settles once; an empty-source
   legacy task token DTO still updates its original Key counter.

After tests are authorized, run the first two without any configured DB and the
third with a newly provisioned empty, disposable PostgreSQL database:

```sh
go test ./model -run '^(TestOrdinaryReservationRejectsUnsupportedSourceBeforeSQL|TestOrdinarySourceEvidenceRejectsBeforeWalletLock)$' -count=1
TEST_ORDINARY_SOURCE_POSTGRES_DSN='<isolated empty PostgreSQL DSN>' \
  go test ./model -run '^TestOrdinarySourceGuardPostgresCompatibility$' -count=1
```

The ordinary wallet/subscription lifecycle, current Key-policy and task/MJ
regressions remain required in the integrated candidate. This narrow fixture
does not replace subscription funding or end-to-end ledger acceptance.

## Future lane integration must remain atomic

The guard must not be loosened merely to admit a new source string. A separate
implemented adapter must atomically claim the **same** unique request owner,
hold its original Key budget, bind quote and funding generation, and establish
durable dispatch fencing before any paid call. Lost dispatch ACK or unknown
delivery must retain funds without replay/refund authority. Settlement/refund
and owner terminal state must commit together; stopped-grant drain must reconcile
all owners and restore unused backing budget atomically. Until those edges and
fault recovery are implemented and verified, lane traffic remains disabled.
