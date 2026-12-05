# Dormant admin-read handler boundary

Status: source-only, untested. This is not a deployed role or a completed
independent admin process. No listener, database, Redis service, build, test,
benchmark, migration or production operation was run for this change.

## Implemented source

`admin_read_handler.go` is excluded unless the
`newapi_admin_read_rehearsal` build tag is selected. Even then, the constructor
is package-private and has no application caller. It requires both existing
exact rehearsal role/scope values and the digest-pinned shared
`admin-read-routes.json`; default or unknown values publish no handler.

The manifest remains the sole route allowlist. The new code resolves its names
to the six original controller function identities, mounts only those paths on
a fresh Gin engine, and checks the resulting registrations against the existing
admission guard. It does not import the host router, extensions registrar, web
assets, session/login routes, gateway, fallback or plugin route registry.

The original root/API middleware and `middleware.AdminAuth()` are retained,
including access-token route/scope enforcement and audit handling. No callback
can replace authentication. An outer raw-URI gate denies aliases, method
changes, encoded/normalized paths and parsed/raw target disagreements before
Gin. Redirects are disabled; denied requests receive a non-cacheable 404 rather
than a login, SPA or alternate-service redirect. Exact query bytes are retained.

When API limiting is enabled, Redis must remain the configured limiter. The
constructor rejects the in-memory-limiter mode because its existing constructor
starts an unmanaged cleanup goroutine. It never disables the configured limiter,
creates a Redis client or substitutes a more permissive limiter.

## Why this is not a read-only process yet

GET-only does not mean DB-read-only. At this base:

- `middleware/audit.go:finishAccessTokenAudit` calls
  `model.RecordAuditLog` for authenticated PAT reads as well as rejections.
  Replacing `AdminAuth` or dropping that middleware to fit a SELECT-only login
  would change the security/audit contract and is not part of this patch.
- `middleware/auth.go:setAccessTokenContext` also invokes
  `model/user_access_token.go:TouchUserAccessToken` after a permitted PAT read.
  The independently opened primary DB must preserve that last-use/IP write
  contract or introduce an explicitly reviewed alternative, not hide its errors.
- `middleware/auth.go:classifyDashboardCredential` and
  `service/auth_session.go:ValidateLoginSession` use live session/user/token
  resources and cache behavior. They must retain revocation, account status,
  version and scope checks, not a hand-copied role check.
- `middleware/rate-limit.go:GlobalAPIRateLimit` retains Redis counter/expiry
  writes. `controller/log.go:exportLogs` calls
  `service/log_export.go:AcquireLogExportLock`: its Redis path uses `SETNX`,
  ownership-checked renewal and release writes. These are coordination writes,
  not evidence that Redis or all GET processing is read-only.
- Export starts a request-scoped renewal goroutine. The handler defers the
  existing release closure, but that closure closes the stop channel without a
  separate goroutine join. The current helper uses a background context for its
  Redis operations. This constructor neither fixes nor proves process-wide
  drain/close ordering for an export still renewing or releasing its lock.
- A future isolated bootstrap must initialize and own `common.RDB` before
  authenticated dispatch whenever Redis is enabled, including when the API
  limiter itself is disabled. The existing limiter fails a request if its
  client is missing; the export-lock helper dereferences the client directly.
  A role/scope string or successful constructor is not a resource-readiness
  check, and this fixture must not be used as one.
- `controller/usedata.go` accepts broad administrator time ranges, and
  `model/usedata.go:GetAllQuotaDates` / `GetQuotaDataGroupByUser` do not bind
  their query to the HTTP request context. Therefore cancellation, bounded SQL
  occupancy or timely drain cannot be inferred from the raw-URI guard. Query
  bounds, SQL timeout/cancellation and process concurrency need a coordinated
  design and isolated acceptance before enabling this role; these production
  query functions are unchanged here.
- `main.go:initServingResources` calls broad DB/runtime initialization, authz,
  options, caches and other services. The normal serving path starts workers and
  the full router. Neither `NODE_TYPE=slave` nor this handler changes that.

The minimum next coordinated work must separate a no-migration resource opener
from `model/main.go` / `main.go`, define report/auth SELECT permissions plus the
existing audit-write path (`model/audit_log.go`, `middleware/audit.go`), and own
cache/config freshness and shutdown under `service/auth_session.go`,
`model/user_session.go`, `model/user_access_token.go` and the existing user/token
cache modules. It must also own initialized Redis and drain exports/renewals
before closing resources (`service/log_export.go`, `controller/log.go`). The normal
startup and `process_role_policy.go` must continue refusing standalone roles
until those contracts have been implemented and reviewed. Specific table grants,
pool splitting, a new executable and any production route switch are not added
or implied here.

## Deferred verification

The companion build-tagged fixtures cover missing-role/scope rejection,
zero-value denial, unmanaged memory limiter rejection, exact original handler
binding, guest rejection by the real `AdminAuth`, query preservation, method and
alias denial, injected extra-route exclusion, and parsed/raw URI disagreement.
They contain no fake successful authentication and do not exercise authenticated
reads or audit persistence. They were written but **not run**.

After the test freeze is lifted, run these source fixtures with the explicit
rehearsal tag and the existing host-manifest fixture. Separately, with a freshly
owned isolated PG/Redis process, verify real administrator and root reads,
ordinary-user denial, revoked/expired/disabled sessions, PAT scope/route limits,
audit writes, Redis failure, timeouts/cancellation, connection budget and drain.
No authorization, DB-read-only or independent-process acceptance claim can be
made before those checks.

Security review references consulted before the boundary design:

- https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html
- https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html

These references inform reuse of existing authentication and server-side session
validation; they are not evidence that the implementation has been executed.
