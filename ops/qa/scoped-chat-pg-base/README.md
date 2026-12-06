# Dedicated original/scoped Chat PostgreSQL base source

**Source only. Not built, rendered, installed or run. Not a migration, test
pass, production qualification, or completed executable cluster bootstrap.**

This closes the *schema-source* ambiguity in the original/scoped fixture: the
ten original base models, their complete fields, defaults, indexes and generated
sequences now have a fixed offline rendering recipe, rather than an instruction
to guess SQL from whichever models happen to be on disk. It does **not** claim
that the separately trusted fixture has been provisioned.

The remaining exact prerequisite is **one freshly provisioned, exclusive,
no-egress PostgreSQL 18.6 cluster matching [PROVISIONING.md](PROVISIONING.md),
with a sealed installer receipt and the generated schema artifact**. A caller's
DSN, a marker row, arbitrary existing local PostgreSQL, a copied guard nonce, or
a restored production database does not meet it. No runtime role may bootstrap
the database or grant itself guard authority.

## Fixed source inputs

- Source base: `fdb47de0521eac651cad320541098889ce4b320f`.
- Exact source-file SHA-256 and Go/GORM/PostgreSQL driver versions:
  [source-manifest.json](source-manifest.json).
- Guard implementation: the `scopedChatWriterGuardBody` literal in
  `model/scoped_chat_claim_isolation.go`; extracted through Go AST, preserving
  the leading/trailing newline. It is **not retyped** in the renderer.
- Scoped journal: `model/scoped_chat_dispatch_schema.sql`, copied verbatim.
- Original model definitions: imported, not manually reconstructed. The fixed
  list contains `User`, `Token`, `Channel`, `Option`, `BillingFinalization`,
  `BalanceLedgerOperation`, `BalanceLedger`, `BonusSourceLot`, `BonusSourceState`,
  and `BonusSourceAccount`. `UserCallInterception` is rendered separately as the
  external-gateway-only extension, not silently added to the original base.

The renderer uses `Migrator().CreateTable`, **never AutoMigrate**, in GORM
`DryRun` with automatic ping disabled and an explicit no-database `ConnPool`.
Every method of that pool panics without executing anything. SQL is captured
in memory and published only after every model and source identity passes.
The capture permits only unconditional CREATE TABLE and the pinned driver's
exact `CREATE [UNIQUE] INDEX IF NOT EXISTS` form for a simple index on the
currently selected fixed public table. For that index form alone, it removes
the literal conditional prefix, preserving the quoted index name, qualified
target and ordered column bytes. Any altered grammar, including an unexpected
table or `CONCURRENTLY`, is refused, not rewritten. The emitted table and index
DDL is unconditional; duplicate objects must fail. The fixture-only options
lock column is distinctly labeled, never confused with original model DDL.
Output is bounded JSON, deliberately not directly consumable by psql. No DSN, SQL target,
model selector, schema name, credentials or connection can be supplied. It
neither opens network sockets nor invokes subprocesses in its command body.
Dependency/package initialization is still part of the pinned build and must
remain inside the external no-egress isolation when eventually run.

The production dialect's custom `postgresSchemaMigrator` changes existing
column/unique reconciliation, not fresh `CreateTable`. This renderer calls
neither that reconciliation nor `migrateMainSchema`, extension registry,
`model.InitDB`, product startup, main migrations or data cutovers. Fresh-table
sources retain the same original tags and PostgreSQL type mapper. In particular:

- `ChannelGroupList.GormDBDataType` yields text, not a guessed varchar size.
- `tokens.key` remains the standalone unique index represented by `Token`.
- `options.key` comes from the original primary key, not a repaired legacy table.
  Its fixture-only `qa_row_lock` column keeps the original configuration fence's
  `FOR SHARE` while permitting no write of `key` or `value` by runtime after
  insertion. The unchanged GORM model does not use that column.
- `BillingFinalization.request_id` and ledger operation idempotency keys retain
  their original unique owners; queue indexes retain field priority/order.
- `bigserial`/integer widths, nullable fields, NOT NULL, soft-delete timestamps,
  defaults and serial ownership must be taken from the rendered source, not
  approximated from JSON fields. The marker/control definitions and grants are
  separate explicit provisioning operations, not part of the model renderer.

## Deferred offline rendering command

After the whole candidate is saved before testing, inside the dedicated
cloud no-egress environment, with the **exact checked-out candidate** and its
pre-existing audited Go 1.27.4 module cache, invoke from the repository root:

```sh
env -i HOME="$HOME" PATH="$PATH" \
  GOTOOLCHAIN=local GOWORK=off GOPROXY=off GOSUMDB=off \
  GOMODCACHE="/path/to/owned/prepopulated/module-cache" \
  GOCACHE="/path/to/owned/disposable/build-cache" \
  go run -mod=readonly -tags=scoped_chat_pg_base_source_qa \
    ./ops/qa/scoped-chat-pg-base --render-source-only \
    > /path/to/new/private-evidence/base-source.json
```

The paths above are operator-supplied **local cache/output paths**, not DB
destinations. Choose new private evidence paths; do not overwrite prior evidence.
The example is not executed during this source task. No dependency download is
permitted. Missing exact dependencies means stop, not switch Go/driver versions.
Do not pipe output into psql. Review it, preserve its SHA-256 and candidate SHA,
and use only the independently qualified provisioning step described below.

A source hash or dependency version mismatch is an intentional hard stop.
After an integration legitimately changes a pinned input (even a function-only
change), independently review it and update the manifest in a new source commit
before generating. Do not accept a flag that ignores mismatches. Running an old
prebuilt renderer beside a new checkout is not reproducible-source evidence.

## Compatibility with pending same-request driver

Source inspected: model bridge `5df00cc44c1cfecf911fe1adad3ab19daafac5eb`
and external driver `1792b951dff79ca8a0b6b9a4ea3cd6bcfb01fe6c`.
Those changes are separate from this branch. Do not infer that they are integrated
merely because this document names them.

The external driver's extension SQL requires **12** base public relations,
including the three bonus-source relations and marker, all empty except the
one manifest row. It then creates the thirteenth, `user_call_interceptions`,
with runtime SELECT only. Original paid-only wallet code still reads
`bonus_source_lots` and `bonus_source_states` and inserts an account-cutover row;
omitting these because the fixture uses paid money would fail real accounting.
No bonus allocation/restoration data is permitted by this paid-only case.
The extensions and optional account-admission fixture have different manifests;
do not silently enable admission, outbox, Redis, lanes or log projections here.

Only **one** of these alternatives may create the interception table:
the independently reviewed original external extension, or a qualified installer
consuming this renderer's separately labeled extension artifact. Applying both
must fail. It is not an idempotent production migration.

## Re-running and retained evidence

Offline rendering may be repeated with unchanged sources. Database rehearsal
requires a **new** owned disposable cluster for each run, fresh random credentials
and fence nonce, independently pinned actual identity and a new receipt. There is
no reset, DROP, TRUNCATE, DELETE, `IF NOT EXISTS`, data repair, reuse or replacement
mode. Keep prior failures and accounting evidence. Existing fixture rows are a
refusal, not permission to clean them.

Nothing here weakens the existing tagged original/external `TestMain` selectors,
writer guard, empty-state preflight, one-send claim or original recovery code.
The external driver's source assertions are not claimed as execution results.

## Deferred acceptance, not completed results

1. Renderer: exact snapshot emits stable complete schema JSON; changed hash,
   wrong Go/driver, forbidden environment, extra CLI argument and attempted
   query each refuse without partial output or socket creation.
   The pure `TestNormalizeCreateSource` cases cover the pinned conditional
   index forms, original table bytes, and fail-closed alternatives; not run.
2. Provisioner: wrong endpoint/system ID/database/roles/nonce, nonempty tables,
   views/partitions/RLS/triggers, extra memberships/ACLs/default privileges,
   non-durable settings and concurrent app sessions refuse **before first DDL**.
3. Catalog: compare every column/default/index/constraint/sequence to rendered
   sources; verify restricted runtime cannot CREATE/TEMP or change marker/guard.
   Confirm the original `options` FOR SHARE works with only the inert-column
   UPDATE grant, while policy-column or nonnull inert-column updates are denied.
4. Run original model and same-request external fixture separately, each on its
   own fresh provisioned target; retain SQL catalog receipt, request-ID readback,
   exact source/harness SHA and original exit status. No paid provider calls.

Only source inspection, file hashing and whitespace/Git checks were performed
when authoring this directory. No Go compilation, tests, SQL, listeners or
provisioning has been run.
