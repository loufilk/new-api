# Scoped text wire rejection and exact refund rehearsal

Source only. Do not run this fixture until the integration-before-testing hold
is lifted and a disposable endpoint has been independently approved. This
fixture does not start New API, run application migrations, connect to Redis,
contact a model provider, or use either `service` or `model` package TestMain.

Use a dedicated, empty, freshly provisioned PostgreSQL **18.6** server on a
literal local loopback endpoint with the same database, role and permissions
prerequisites as the [exact-hold fixture](billing-exact-hold-pair-fixture.md).
Verify the actual port, data directory, database and disposable role before
providing the fixture DSN. In a clean environment, supply
`TEST_SCOPED_WIRE_REFUND_OPT_IN=isolated-temp-pg18.6` and set
`TEST_SCOPED_WIRE_REFUND_POSTGRES_DSN` privately. Do not pass the DSN on the
command line or put it in an evidence file. An unset opt-in is a skip, not a
pass.

Once testing is authorized, select only this case group:

```sh
go test -tags 'newapi_billing_exact_hold_rehearsal,newapi_billing_scoped_wire_refund_rehearsal' ./e2e/billingrecovery \
  -run '^TestScopedWireRefundAgainstSyntheticPostgres$' -count=1 -timeout=3m -v
```

The runner launches a new bounded test process for each of the six final-wire
fields (`functions`, `function_call`, `search_parameters`, `enable_search`,
`search_options`, `extra_body`). Each child starts with an explicit environment
allowlist and closed stdin, verifies its PostgreSQL session before any DDL, and
uses only that session's temporary tables. The separately owned HTTP mock is
loopback only. One plain transport control must reach the mock before the
counters are reset. The rejected request must make no transport round trip and
reach no mock handler.

The ordinary host wallet session must create a real positive held receipt and
one original wallet operation. The selected final-wire guard must return a
non-retryable typed 400 after that hold without expanding it. The production
failure/refund function is then invoked twice. The test joins the tracked worker
before accessing its pinned database connection again; a joined worker is only
an execution barrier, not proof of committed money. Readback must show the
original terminal owner as refunded with zero actual usage, the original
wallet and Key counters restored, the comparison Key unchanged, exactly one
opposite refund operation, and no actual-usage counter or outbox delta. Replaying
both refund admission and execution must not change the owner or ledger again.

This is not a TokenAuth/router/controller integration test, a subscription or
custom-funding case, or a cross-connection lost-acknowledgement test. It does
not prove a production latency target, cache freshness, or safe rollout.
