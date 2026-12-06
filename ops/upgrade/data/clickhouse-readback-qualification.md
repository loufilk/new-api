# ClickHouse independent readback: source candidate, not activation

This is a separate optional analytical-readback leg. The ordinary capacity A/B
continues with `shadow_sink=disabled`. Nothing here changes wallet authority,
gateway startup, delivery ACK, an outbox cursor, or settlement. No gateway caller
registers this client and its zero/default configuration is disabled.

## Current boundary

`NewClickHouseReadback` validates an explicit inventory without I/O.
`CaptureRawProjectionSample` may perform five fixed, bounded reads only after an
operator deliberately constructs and invokes it. It returns an **opaque,
unqualified capture**, not `VerifyCHRead`, not `VerifyCHReadPort`, and not an ACK.
There is no `verified=true` flag or public conversion that can qualify it.

The client uses a direct literal-IP HTTPS authority with explicit port, a private
CA pool, normal chain/IP verification and an exact leaf-certificate SHA-256 pin.
No DNS resolution, inherited proxy, redirect, plaintext fallback, HTTP/2,
connection reuse, retry, user-selectable query, write or migration API is exposed.
The reader credential is separate from the writer configuration. Its username
cannot be `default`; URL userinfo and credentials in `Target` are rejected.
Errors and formatting do not expose URLs, credentials, query bodies or rows.

A sample has at most 128 explicit IDs, 4,096 raw rows, 2 MiB of raw JSON and a
10-second **total** deadline. A 4,097th row, server exception, duplicate header,
trailer, truncation, timeout/cancellation or failed body close produces no
capture. Raw duplicates and conflicting same-ID tuples are preserved for later
comparison, never collapsed into an aggregate. The raw-table query is unchanged
from the existing compiler/scanner.

Before and after the raw read the client checks:

- Current authenticated username, `currentRoles()` and `enabledRoles()`.
- Explicit current-user default roles: `default_roles_all=0`, empty list/exceptions.
- Exactly four direct `SELECT` grants: the configured raw table plus
  `system.tables`, `system.users`, and `system.row_policies`. Any granted role,
  write privilege, grant option, wildcard, column-restricted/unrecognized grant,
  missing or duplicated grant is rejected. These are deliberately strict
  rendering rules, not a general SQL grant parser.
- `readonly=1` as a query restriction **in addition to**, never in place of, grants.
- Independently inventoried server UUID/version, raw table UUID, plain MergeTree
  engine and exact reviewed `create_table_query` SHA-256. No view, Distributed,
  replacing engine, learned-on-first-use hash or substituted table is accepted.
- Zero row policies in the isolated server. Counting all policies deliberately
  rejects database/global policies as well as table-specific policies; this
  narrow qualification profile does not attempt to prove policy applicability.

Pre/post results must agree. They are **not an atomic ACL/schema snapshot**, and
cannot prove that a DBA/proxy did not change identity or policy between reads.
This client cannot itself establish that its caller's inventory is independently
approved or that the actual deployment grants only these privileges. Hence its
output remains unqualified until the following independent leg is completed and
a separately reviewed integration is supplied. There is no production command
or automatic promotion in this change.

## Independent evidence required before promotion

1. Pin the final NewAPI source commit and tree and an exact ClickHouse image
   digest/version. Record the approved temporary instance, private network,
   direct endpoint/CA/leaf fingerprint, data volume, resource and durability
   settings. Do not infer these from the very response being checked.
2. An independently authorized administrator creates/reviews a **fresh synthetic
   instance** and a dedicated password-authenticated reader with `DEFAULT ROLE
   NONE`, no assigned roles and only the four direct SELECT grants above. The
   administrative evidence must include the user UUID, assigned/default/current/
   enabled roles, complete grants including implicit rights, settings profiles
   and constraints, and server access-control configuration. In particular,
   independently verify `select_from_system_db_requires_grant` and do not assume
   a user-level `readonly` setting is a privilege boundary. Keep authentication
   hashes/passwords out of logs and shared evidence.
3. Review exact raw DDL and all policies/mutations. The raw table must preserve
   every tuple, with no TTL, replacing/aggregating engine, mutation, view or
   projection that hides conflicts. Freeze ACL/DDL for the observation, and
   independently establish there is no endpoint proxy/user impersonation. Record
   server UUID, table UUID and normalized server `create_table_query` hash.
4. Using a **separate, specifically approved destructive-test identity/setup
   step**, prove the reader cannot INSERT, ALTER/DELETE, CREATE/DROP, grant roles,
   change settings outside its constraints, read unrelated synthetic tables, use
   remote/url/file table functions or turn an inactive writer role into authority.
   Do not perform these negative probes against production or automatically from
   the readback adapter. Record attempted operation, denial classification and
   unchanged synthetic canaries, not raw secret-bearing server errors.
5. Seed synthetic authoritative PG events through the approved isolated flow,
   export via the existing outbox path, then independently read PG committed
   immutable records using its dedicated read-only transaction/identity. Compare
   the complete per-ID namespace/user/source/quota/settled-time/version/hash tuple.
   The PG-private hash and original Key remain PG-only. Missing, extra, altered,
   stale, conflicting and truncated events must fail; identical CH replays are
   counted separately. A local JSON fixture is **not** a PG readback.
6. Exercise real ClickHouse transport and ACL rejection: wrong user, inactive or
   default/inherited role, excess privilege, wrong server/table/DDL pin, policies,
   HTTP errors, body interruption/cancellation, oversized and incomplete result,
   mismatched query ID and actual timeout. The loopback mock tests only cover
   their synthetic HTTP/TLS behavior, not real driver/ACL behavior.
7. Preserve source SHA, exact commands, approved inventory hash, event counts,
   private per-ID evidence and hashes, before/after administrative evidence,
   redacted result and failure states. Report `not_run`, `failed`, `capture_only`,
   and `qualified` separately; qualification is limited to this exact isolate,
   role, schema, version and observation window, never production-wide proof.

## Reusable capture-only test (not executed in this change)

Only after explicit isolated execution approval, the coordinator may run:

```sh
# Run from a clean, independently inspected checkout of the final source commit.
git diff --exit-code
git diff --cached --exit-code
export NEWAPI_CH_READBACK_SOURCE_SHA="$(git rev-parse HEAD)"
export NEWAPI_CH_READBACK_APPROVED_ISOLATE=capture-only-no-acl-claim
export NEWAPI_CH_READBACK_INVENTORY=/absolute/owner-only-isolate/inventory.json
go test -tags clickhouse_readback_real_qa ./pkg/billingprojection \
  -run '^TestClickHouseReadbackApprovedIsolateCapture$' -count=1 -timeout=30s
```

The tagged test is absent from ordinary tests and application binaries. It
contacts only a pre-provisioned direct `https://127.0.0.1:PORT/`, never creates a
listener/server and never executes writes/DDL/privilege probes. It requires an
owner-only regular JSON inventory and owner-only sidecars in the same directory.
Sidecar names are basenames, not arbitrary paths. Its declared `source_sha` must
match the separately exported source pin. A placeholder inventory must not run:

```json
{
  "source_sha": "REPLACE_WITH_FINAL_40_HEX_SHA",
  "endpoint": "https://127.0.0.1:REPLACE_PORT/",
  "database": "newapi_analytics",
  "table": "billing_events",
  "namespace": "synthetic_readback",
  "sink_id": "isolated-ch",
  "username": "projection_reader",
  "password_file": "reader-password",
  "ca_file": "isolate-ca.pem",
  "leaf_sha256": "REPLACE_WITH_64_HEX_LEAF_SHA256",
  "server_uuid": "REPLACE_WITH_INDEPENDENT_SERVER_UUID",
  "server_version": "REPLACE_WITH_EXACT_FOUR_COMPONENT_VERSION",
  "table_uuid": "REPLACE_WITH_INDEPENDENT_TABLE_UUID",
  "create_query_sha256": "REPLACE_WITH_64_HEX_REVIEWED_DDL_SHA256",
  "expected_synthetic_rows": []
}
```

`expected_synthetic_rows` must contain 1–128 valid, sealed `Event` tuples from the
approved synthetic setup, with one tuple per ID. The password file is exact
password bytes without a trailing newline. The test compares each raw observed
tuple, requires every expected ID and counts exact duplicates. Its successful
output is deliberately `capture_only=true acl_qualified=false
pg_reconciled=false`. It does not qualify ACL or pretend fixture input is PG.

Ordinary pure constructor/parser tests are named
`TestClickHouseIndependentReader*`. The prior `clickhouse_readback_loopback_qa`
tag remains a separate **mock** transport/scanner test. Neither tag belongs in
capacity A/B or a production gateway build.

## Source status and primary references

This revision was prepared by static source inspection and formatting only.
Build, unit tests, real ClickHouse, PostgreSQL/Redis, ACL denial probes and
cross-database reconciliation are **not run**, pending the parent gate. No
runtime startup caller, read-port implementation or evidence-promotion API is
added. Private capture and metadata must not be advertised as qualified readback.

- [ClickHouse access control](https://clickhouse.com/docs/concepts/features/security/access-rights)
- [SHOW GRANTS](https://clickhouse.com/docs/reference/statements/show)
- [Current/default role inventory](https://clickhouse.com/docs/reference/system-tables/users)
- [Row-policy inventory](https://clickhouse.com/docs/reference/system-tables/row_policies)
- [currentRoles, enabledRoles, serverUUID](https://clickhouse.com/docs/reference/functions/regular-functions/other-functions)
- [Own/inherited grant rendering implementation](https://github.com/ClickHouse/ClickHouse/blob/master/src/Interpreters/Access/InterpreterShowGrantsQuery.cpp)
- [Row-policy system-table privilege behavior](https://github.com/ClickHouse/ClickHouse/blob/master/src/Storages/System/StorageSystemRowPolicies.cpp)

The public master documentation/source above guides design; it is not a pinned
ClickHouse runtime or evidence that the selected target version passed these
checks. Freeze its exact version before executing the separate qualification leg.
