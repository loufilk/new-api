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

1. `TestOrdinaryReservationRejectsUnsupportedSourceBeforeSQL`: unsupported
   source rejection for initial and extension calls; zero callbacks and no
   prepared-reservation authority.
2. `TestOrdinarySourceEvidenceRejectsBeforeWalletLock`: a nil transaction must
   not be used for a wallet lock or ledger query, including through the wrapper.
3. `TestOrdinarySourceGuardPostgresCompatibility`: an opt-in, empty real-PG
   fixture checks that wallet and subscription authorizations reach the atomic
   callback; callback failure rolls the owner back; zero wallet hold settles
   once; an empty-source legacy task DTO still updates its original Key counter.

### Fixture requirements for the future authorized batch

Do not launch these tests until the integrated source is complete, its
development checkpoint has been pushed and the full remote SHA has been read
back, and the consolidated isolated test batch is authorized. Do not use
SQLite, MySQL, a production/borrowed database, or any previously used fixture.

`-run` selects test bodies; it does not bypass package initialization or
`TestMain`. [`model.TestMain`](../../model/task_cas_test.go#L25) opens
`TEST_MODEL_POSTGRES_DSN` and runs broad `AutoMigrate` before `m.Run`; without
that DSN it can fall back to MySQL or in-memory SQLite. The first two cases
only make the DB or transaction unavailable **inside their test bodies**. They
still require a genuine outer PostgreSQL fixture. The compatibility test opens
its own `TEST_ORDINARY_SOURCE_POSTGRES_DSN`, refuses a nonempty database, then
runs its own migration. That emptiness check does not verify the endpoint,
role or version. Do not point the two DSNs at the same database.

1. Provision a new isolated PostgreSQL cluster for this batch with a fresh data
   directory and a literal loopback listener. Provision distinct initially
   empty databases with dedicated non-superuser fixture roles for the outer
   `TestMain` and the inner compatibility case. Do not share fixture credentials
   with other databases. Use a clean test environment without inherited DSNs,
   database client/default-service overrides, real credentials or outbound access.
2. Before starting a Go test process, verify both actual connections point to
   the newly created cluster, record its listener port and launched data
   directory, and confirm the expected database and role, no preexisting user
   objects, and server version `180006` (18.6). Bind those checks to the exact
   fixture endpoints used by the test. A loopback string, a PostgreSQL 18 binary
   path or a variable name is not sufficient. The model fixture also accepts
   18.7 internally; that does not meet this production-matching batch's 18.6
   requirement. Abort if any check is missing or mismatched. Keep DSN values and
   credentials out of commands recorded in evidence, source files and logs.
3. Only after verification, run the three named model tests with `-count=1`,
   setting `TEST_MODEL_POSTGRES_DSN` to the outer fixture and
   `TEST_ORDINARY_SOURCE_POSTGRES_DSN` to the separate inner fixture in the
   test environment. If running just the first two tests, still set the outer
   DSN and omit the inner one. A rerun needs fresh fixtures; do not reuse a
   previously migrated one. A skipped compatibility case is not a pass.

Related tests in `./service` require their own verified disposable PostgreSQL
18.6 fixture via `TEST_SERVICE_POSTGRES_DSN`:
[`service.TestMain`](../../service/task_billing_test.go#L52) also migrates before
`m.Run` and otherwise defaults to SQLite. Both package fixtures intentionally
disable Redis. These are PostgreSQL package regressions, **not** a combined
PostgreSQL/Redis service or gateway acceptance run. Do not substitute an
unconditional repository-wide test command for the fixture-specific gates.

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
