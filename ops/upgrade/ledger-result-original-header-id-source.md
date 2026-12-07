# Ledger result original header ID, source-only change

## Scope

`model.LedgerResult.OperationID` is the already allocated numeric primary key
of the operation header returned for this call. The Go `int` matches
`BalanceLedgerOperation.Id` and `BalanceLedger.OperationId`. It is omitted from
JSON and is an in-process result field, not a database column, new wire field,
request ID, semantic classification, or authority to spend funds. A zero value
means this result returned no header ID, not proof that no other header exists.
Do not log or expose the new field.

Both successful `applyLedgerTx` paths return the ID of the header they already
insert, including an equal-balance override that writes a header but no detail.
The common `replayResult` returns the ID of the previously loaded and validated
header, whether reached from `applyLedgerTx`, wallet refund replay, or the
existing post-duplicate transaction reread. Other result fields are unchanged.

Credit/debit/transfer zero-value shortcuts remain unchanged. A fully exhausted
refund with no matching credit header, a reservation already at its target,
and an agent top-up result that does not return an ordinary wallet header also
retain zero; `Replayed` alone does not distinguish real head replay from a
synthetic no-op. An operation performed by the existing legacy balance cleanup
or bonus pre-processing is not identified by this call's result.

No lookup, write, schema, routing, cache invalidation, validation, signature,
error mapping, caller, or COMMIT path changes. In a caller-owned transaction a
positive ID may name an uncommitted row that disappears on rollback. `runLedgerTx`
still discards a prepared result on a transaction error other than its existing
duplicate-key resolution; lost commit ACK still requires original-key durable
readback, never a fresh-key retry. No V1 receipt retrofit or V2 activation.

All 15 existing repository literals use keys or are empty; function signatures
and JSON remain source/wire-compatible for inspected callers. The Go struct
layout changes and separately compiled consumers must rebuild. No claim about
ABI compatibility of unmanaged external consumers or their positional literals.

## Deferred PostgreSQL regression

Source-only, **not run**. The tests compare a fresh durable empty header, the
same ID on replay after balance changes, a populated operation, no-header
shortcuts and synthetic refunds, true refund replay, conflict, rollback, and
real PostgreSQL COMMIT with a simulated lost ACK at the driver-wrapper boundary
(not a physical network fault). Before error recovery no prepared ID is returned.

**Do not run against any shared, forwarded, or production endpoint.** Use a
fresh owned literal-loopback PostgreSQL 18.6 fixture, scoped unprivileged role
and database with `newapi_lane_fixture_` names, no TLS/host fallback, no other
clients, and durability enabled. Set `TEST_LANE_OUTER_COMMIT=isolated-real-commit`
and supply `TEST_MODEL_POSTGRES_DSN` through the local environment, with
`TEST_MODEL_MYSQL_DSN` unset. These opt-in inputs make the existing TestMain
`openLaneOuterCommitTestMainPool` preflight validate the actual driver and empty
fixture before any AutoMigrate. Merely relying on the test-body skip is unsafe
because TestMain opens/migrates first. Do not use the default SQLite fallback.

After the combined source/push gate, run only this slice in its own fixture:

```sh
go test ./model -run '^TestLedgerResult(OriginalHeaderIdentity|HeaderIdentityCommitACKLoss)Postgres$' -count=1
```

Fixtures retain their synthetic rows for readback; use a fresh database per run
and do not combine with another test needing an empty fixture. Neither test
loads the sealed lane schema, alters constraints, uses Redis or calls upstream.
