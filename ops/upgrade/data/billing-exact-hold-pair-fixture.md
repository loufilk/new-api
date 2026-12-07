# Genuine input fixture for the private exact-hold pair experiment

**Source only, not executed.** This tagged test checks the setup of two real,
durably held synthetic requests and their independent Key and ledger evidence.
It does not call the package-private pair settlement helper, validate the
pair's terminal states, or enable any production worker or feature. No
application bootstrap or `model.TestMain` is used by this e2e package.

## What the setup proves when run

- One synthetic wallet has a known opening paid amount; two distinct
  synthetic Keys and one shared synthetic channel start with known counters.
  Only these opening fixture values are inserted directly, never owner rows,
  ledger entries or debit outcomes. Bonus and rewards are zero in this narrow
  fixture; this does not certify mixed-funding or bonus-lot behavior.
- `ReserveBillingFinalization` opens the ordinary owner transaction.
  `wallet.Funding.PreConsumeInTx` produces the actual debit and authoritative
  receipt, and `ReserveBillingTokenTx` freezes quota on the original Key in the
  same transaction. The new owner must be acknowledged and already held.
- Independent SQL snapshots before and after each amount (23 and 37) check the
  corresponding Key's remain/used delta, the untouched other Key, the account
  balance, unchanged usage counters and the per-request ledger and operation
  links and before/after amounts. No owner or wallet delta is assumed from
  aggregate totals alone.
- `RequestRecoverableBillingSettlement` persists the original v1 policy and
  synthetic measured amount as an exact-hold intent. Readback checks both
  original identities, policy and amount, and that intent creation itself
  changes none of the wallet, Key, usage, ledger or projection counters. No
  provider is contacted. The test does not edit the retry timestamp to make an
  intent artificially due; a future pair rehearsal must respect that gate.

The model's pair helper is package-private, including under the build tag. An
external test cannot call it without a separately reviewed tagged bridge or a
different fixture composition. Do not bypass this with linkname, a fake owner
or broad package-level model migrations. This pinned session also cannot test
overlap with a second backend session or read temporary tables after a real
disconnect. Those are distinct future checks on a separately guarded shared
disposable fixture. No performance or terminal-settlement claim follows here.

## Future isolated execution

Run only after the integration-before-testing hold has been lifted. Provision a
dedicated empty disposable loopback PostgreSQL **18.6** database and its own
non-superuser owner before launching Go. Use a clean environment without PG
overrides, other application DSNs, Redis credentials, real Keys, or inherited
service settings. Independently check the exact endpoint, port, data directory,
role and database first. Then set `TEST_EXACT_HOLD_FIXTURE_OPT_IN=isolated-temp-pg18.6`
and set `TEST_EXACT_HOLD_POSTGRES_DSN` through the test environment to the
explicit literal loopback PostgreSQL URL (dedicated role and database names
beginning `newapi_exacthold_fixture_`, no options except `sslmode=disable`).
Do not put the DSN in commands recorded as evidence or in logs.

The test verifies the resolved server and pinned physical session before DDL,
then creates only that session's temporary tables. It accepts no fallback
hosts, version alternatives or privileged roles. Initialization and assertions
discard SQL and driver error text. Only when authorized, select the exact test:

```sh
go test -tags newapi_billing_exact_hold_rehearsal ./e2e/billingrecovery \
  -run '^TestExactHoldPairGenuineReservationInputs$' -count=1
```

An unset opt-in skips and is not a pass. Any schema/version/identity mismatch
fails closed. Source review or formatting is not evidence of a test result.
