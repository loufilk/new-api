# Wallet transaction phase timing

This is diagnostic instrumentation, not a change to reservation, settlement,
pricing, token identity or schema. Sampling remains disabled by default.
`WALLET_LOCK_TIMING_SAMPLE_PERMILLE` accepts 0..1000. The existing production
runtime configuration remains unchanged. Logs contain no request/user IDs,
amounts, SQL or error details.

## Interpretation

- `pool_and_begin_us`: client-side elapsed time before the GORM transaction
  callback starts. Includes connection acquisition/setup and BEGIN. It does **not**
  distinguish pool waiting from server BEGIN latency.
- `before_wallet_query_us`: callback entry to the wallet `SELECT FOR UPDATE` call;
  includes request-owner claim/lookup and authorization identity checks.
- `wallet_lock_query_us`: full row-lock query wall time, including execution,
  transport and scanning. It is not pure PostgreSQL lock-wait time.
- `transaction_callback_us`: callback wall time, including nested queries. New.
- `callback_to_tx_return_us`: callback return through COMMIT/ROLLBACK and driver
  return. Includes server acknowledgement and driver overhead. New.
- `after_lock_query_to_tx_return_us`: existing approximate remaining lock-hold
  span. The server can release its lock before the client sees the reply.
- `tx_return_us`: the entire transaction call. Apart from microsecond rounding,
  this equals pool/begin + callback + callback-to-return. The lock-query and
  before-wallet-query measurements are nested, so do not add them again.
- `commit_acknowledged=false`: the call returned an error. It is **not** proof
  that an ambiguous COMMIT failed. Preserve the existing persisted-owner recovery.

Sampling skips non-wallet operations, non-PostgreSQL databases and nested
transactions. Settlement intent persistence occurs before this measured
transaction and must be measured separately when attributing total latency.

## Reproducible verification

Use an empty disposable loopback PostgreSQL 18.6 or 18.7 database with persistence
on. Never point the fixture at a service database. Run:

```sh
TEST_MODEL_POSTGRES_DSN='postgres://qa@127.0.0.1:56565/lanes_test?sslmode=disable' \
  go test ./model -run '^TestWalletLockTiming' -count=1 -v
```

The test blocks the actual users row in a second transaction and waits for
`pg_blocking_pids` evidence before releasing it. It checks no premature timing
acknowledgement, successful reserve+settle, terminal replay without another
wallet lock, rollback without a persisted owner, stage arithmetic, and privacy.
No upstream request, real user or payment is used.
