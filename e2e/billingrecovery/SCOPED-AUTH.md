# Scoped ingress authentication rehearsal (auth-only, not yet executed)

This test-only source is a **partial** vertical slice. It imports the real
`middleware.TokenAuth`, `RequestId` and `ModelRequestRateLimit`, serves a fixed
in-process `httptest` request, and reads actual disposable PostgreSQL rows.
It does not call `SetupContextForToken` as an authentication substitute, bypass
identity with the diagnostic resolver, open an HTTP listener, or call a provider.

## Isolation and invocation

Requires both build tags `newapi_billing_exact_hold_rehearsal` and
`newapi_scoped_auth_rehearsal`. Provision the dedicated empty PG18.6 database and
restricted login required by `exact_hold_setup_guard_test.go` first. The existing
fixture rejects inherited service/application/PG configuration, verifies the
actual loopback endpoint/version/owner before any DDL, and creates only pinned
session-local temporary tables. This new test adds only explicit `pg_temp`
columns and two temporary lookup tables, never AutoMigrate or permanent tables.
No production database, account, Key, real upstream, or Redis connection belongs
in this rehearsal. PostgreSQL durability settings are not modified.

After the coordinator's source-integration/push-before-tests gate, invoke only:

```sh
TEST_SCOPED_AUTH_OPT_IN=isolated-temp-pg18.6-auth-only \
TEST_EXACT_HOLD_FIXTURE_OPT_IN=isolated-temp-pg18.6 \
TEST_EXACT_HOLD_POSTGRES_DSN="$OWNED_DISPOSABLE_FIXTURE_DSN" \
go test -tags='newapi_billing_exact_hold_rehearsal,newapi_scoped_auth_rehearsal' \
  ./e2e/billingrecovery -run '^TestScopedAuthenticatedIngressPostgres$' -count=1
```

The test launches this same test binary as an exact single-test child with only
its four named environment variables, no shell or inherited app credentials.
Failure output is not copied into the parent result. Source credentials are fixed
synthetic strings; they are never real user credentials. Global options, caches
and rate-limit settings are initialized in that short-lived isolated child.

## What the authored checks cover

- Missing or disabled Key returns 401 before the final handler.
- Key IP restrictions and disabled owner return 403 before the final handler.
- A valid limited Key reaches the terminal spy with original owner, Key, finite
  remaining quota, group-version fence, model-limit context and unchanged body.
- A second same-account request is refused by the **actual memory rate limiter**
  with 429; an independently owned account remains admitted.
- Before/after totals confirm no wallet, Key quota, usage, request count, original
  finalization, operation, ledger or projection-event mutations from any of these
  auth-only requests. No quote/reservation or upstream adapter is registered.

## Explicit remaining boundary

This is **not** Redis rate-limit or multi-instance qualification. It does not
execute `Distribute`, enforce that downstream model/channel selection, prove the
private finite-Key witness externally, or bind the same request into the selected
native-Chat hold/Claim/transport/Observe/settlement fixture. The latter's receiver
and proof ports are model-private and have no externally callable trusted issuer.
Importing the middleware/service chain into model tests creates a package cycle.
A future reviewed bridge must carry actual authenticated ingress ownership and
pricing/route evidence without minting authority from caller-supplied flags or
scalars, and then invoke the original service settlement scheduler. Separate
passing auth and model fixtures must never be reported as passing this missing
end-to-end request. This source has not been compiled or executed.
