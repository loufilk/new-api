# Isolated six-route admin-read experiment (not a process split)

Status: source/template only. No build, Caddy validation/reload, server, database,
request, load test, or production change has been run for this increment.
Source reviewed: `8bb2dec7f8bbf60e4b4c7ef89f95aaa575d7fac0`.

This is the smallest reversible HTTP-placement experiment. The optional Caddy
snippet can send six exact management GET paths to an **already approved and
already running isolated combined instance**. It does not implement standalone
`gateway`, `admin`, or `worker` processes; `NEWAPI_PROCESS_ROLE` still rejects
those values. It creates no instance, worker, connection pool, credential or
migration and does not change the checked-in production Caddyfile.

## Exact scope

`admin-read-routes.json` records the audited method, Gin path and handler:

| Method + path | Original handler | Existing authorization |
| --- | --- | --- |
| `GET /api/log/` | `GetAllLogs` | `AdminAuth` |
| `GET /api/log/stat` | `GetLogsStat` | `AdminAuth` |
| `GET /api/log/export` | `ExportAllLogs` | `AdminAuth` |
| `GET /api/data/` | `GetAllQuotaDates` | `AdminAuth` |
| `GET /api/data/users` | `GetQuotaDatesByUser` | `AdminAuth` |
| `GET /api/data/flow` | `GetAllFlowQuotaDates` | `AdminAuth` |

`router/api-router.go` remains unchanged. Each destination must keep the original
API middleware, `AdminAuth`, live session/PAT checks, PAT route scopes and the
controller's own data/role filtering. The proxy does not authenticate requests,
add an administrator identity, convert API Keys into dashboard credentials or
strip Cookie/Authorization. These six `AdminAuth` handlers use the existing
validated dashboard access JWT or scoped PAT; forwarding a refresh cookie does
**not** make that cookie alone a valid admin credential. The original login and
refresh routes are not moved. No new public origin or CORS allowance is introduced.

"Read" means the business operation, **not a read-only DB connection**. In
particular, log export takes/releases a Redis lock, session/PAT validation may
update its activity, and access audit can write. Keep their existing policies;
do not use a read-only replica/credential and assume these six requests are pure.

Only exact raw-URI `GET` paths match, with an optional unchanged query suffix.
The CEL expression compares the original URI case-sensitively, not Caddy's `path`
matcher (which cleans dot/repeated-slash paths, folds case and URL-decodes).
Encoded spellings, case changes, extra slashes and dot segments stay on the old
chain; no request is canonicalized by this snippet. `HEAD`, `OPTIONS`, writes,
`/api/log` (without slash),
self/token reads, `/api/log/search`, new admin endpoints and unknown paths stay
on the original route chain. Gin's existing redirect/404 semantics remain there;
never replace this allowlist with `/api/*`, `/api/log*`, or `/api/data*`.

## Caddy source compatibility, not binary acceptance

Reviewed on 2026-12-05: Debian trixie's package page lists Caddy
`2.6.2-12+deb13u1`; this is **not evidence of CORE's installed version**.
The actual CORE binary/version and full configuration have not been inspected or
validated, and this template must not be presented as production-ready.

- [v2.6.2 original URI replacement](https://github.com/caddyserver/caddy/blob/v2.6.2/modules/caddyhttp/replacer.go#L171-L173)
  returns the saved original request's `RequestURI`, rather than its decoded path.
  [v2.6.2 CEL matcher](https://github.com/caddyserver/caddy/blob/v2.6.2/modules/caddyhttp/celmatcher.go#L88-L131)
  expands placeholders and compiles the CEL expression. This supports the chosen
  source mechanism, but is not a substitute for exercising this exact expression
  with the selected binary. The v2.6.2 matcher source also marks CEL experimental.
- [v2.6.2 import parser](https://github.com/caddyserver/caddy/blob/v2.6.2/caddyconfig/caddyfile/parse.go#L321-L328)
  substitutes `{args.N}`, not the newer `{args[N]}` form. This template uses
  `{args.0}` and `{args.1}` accordingly.
- [v2.11.2 argument replacement](https://github.com/caddyserver/caddy/blob/v2.11.2/caddyconfig/caddyfile/importargs.go#L88-L114)
  still accepts `{args.N}` and emits a deprecation warning. The
  [current import documentation](https://caddyserver.com/docs/caddyfile/directives/import)
  identifies v2.7.0 as the change to the newer syntax. This is evidence for the two
  reviewed tags, not a guarantee for every intermediate/future/custom build.
- [Debian package reference](https://packages.debian.org/trixie/caddy).

Before an authorized lab rehearsal, record the approved binary version/hash and
validate the whole isolated configuration. If parsing, modules, raw-path tests or
cancellation behavior differ, keep the previous configuration. Do not install or
upgrade Caddy, add an instance, or reload production to make this experiment pass.

## Preconditions before any future isolated rehearsal

1. Finish the agreed source changes and save/read back the combined checkpoint
   before testing, as instructed by the owner. The commands below are not approval
   to restart tests now or touch production.
2. Both destinations must be existing, specifically approved **isolated** instances
   of the same candidate and schema with the same isolated PG/Redis pair, session
   signing material, cookie/origin/trusted-proxy policy and config/plugin revision.
   Inspect their existing roles and workers. Do not create a second master, change
   `NODE_TYPE`, enable migrations, add outbox workers, or use production secrets.
   If no suitable destination exists, keep the old configuration and report that
   blocker instead of creating one.
3. Reconcile the total PG budget, including log pools and workers across all
   existing instances. HTTP placement reserves no SQL capacity and provides no
   per-account fairness. It is not a fix for the same-wallet row lock by itself.
4. Direct private `GET /api/healthz` and `/api/readyz` must work. They are dependency
   checks only, not proof that auth/config/worker takeover is correct. Keep public
   probe denial before this snippet; leave cached public status/pricing separate.
5. Target must be one approved HTTP loopback endpoint on the lab host, not a
   public hostname, production endpoint, user-controlled parameter or upstream
   model URL. The second import argument is the **unchanged public-origin scheme**
   of the surrounding ingress. Use `https` behind its HTTPS tunnel even when the
   inner hop is HTTP; use `http` only in an already-approved plain-HTTP lab.

## Opt-in wiring and rollback

Do not edit `ops/server/Caddyfile` for this step. In a private **isolated copy** of
its already approved configuration, import the snippet file at file scope. Inside
its existing literal `route` block, after private probes are denied and before
any generic `/api` handling, add:

```caddyfile
# EXAMPLE ONLY: 127.0.0.1:33102 must already be an approved isolated destination.
import newapi_isolated_admin_reads http://127.0.0.1:33102 https
```

The snippet definition file is `ops/server/isolation/admin-reads.caddy`. Keep the
outer host matcher, trusted proxies and all surrounding handlers unchanged. The
query string, request body and non-hop-by-hop request headers are not rewritten.
Host and X-Forwarded-Host retain the public host **including its port**, never the
internal address; X-Forwarded-Proto retains the already approved origin scheme.
Normal Cookie, Authorization, Origin and every response Set-Cookie header are
retained. The existing generic proxy uses `{host}` whereas this experiment keeps
`{hostport}`; explicitly test non-default ports and the exact existing
`SESSION_COOKIE_TRUSTED_URLS` policy. The backend's origin guard must not be assumed
to trust X-Forwarded-Proto: original browser login/refresh remain on their original
route and its validated origin policy.
The outer header handler owns the single `private, no-store` value, including
proxy errors. `header_down -Cache-Control` removes upstream cache directives
before reverse_proxy appends upstream response headers. Check the raw header
list, not a dictionary that collapses duplicate fields. In v2.6.2, setting the
same value in both layers would duplicate it; see the
[header handler](https://github.com/caddyserver/caddy/blob/v2.6.2/modules/caddyhttp/headers/headers.go#L90-L103)
and [proxy header copy](https://github.com/caddyserver/caddy/blob/v2.6.2/modules/caddyhttp/reverseproxy/reverseproxy.go#L883-L913).

There is one destination, zero configured Caddy retries, and no configured fallback
to the gateway. This preserves normal HTTP transport behavior; it is not an
exactly-once claim about transport internals or a replacement for export locks. If the isolated destination fails before enablement, do not enable.
If it fails after enablement, record the failure and roll back the config, not the
request. Do not automatically replay a partially emitted NDJSON export. Keep
normal cancellation behavior: `flush_interval -1` is intentionally absent because
it can keep an upstream request alive after a client disconnect.

A partial export may have already sent HTTP 200. Caddy v2.6.2
[logs a body-copy error and returns from the handler](https://github.com/caddyserver/caddy/blob/v2.6.2/modules/caddyhttp/reverseproxy/reverseproxy.go#L903-L913),
so the client can observe a clean HTTP end **without an application success
terminal**, rather than `IncompleteRead`. Other binaries may expose a transport
failure. Both must remain failed/incomplete exports, with no fallback or replay;
this proxy template cannot synthesize a missing business terminal or retroactively
change an already sent HTTP status. Record HTTP status and stream terminal
separately instead of requiring one transport symptom across Caddy versions.

Rollback removes only the in-route snippet import and restores the saved lab
configuration. The file-scope snippet definition may also be removed. Keep both
existing instances and their worker/DB roles unchanged, stop sending new admin
reads to the extra destination, and let in-flight reads/exports finish or cancel
under the original lifecycle. This rollback does not restore a DB backup, delete
new writes, replay a request, or switch application/ledger owners.

## Acceptance to run later, against the final combined SHA

- Record SHA/tree, Caddy version, both existing instance identities and roles,
  total pool budgets, isolated DB versions and the pre/post edge configuration.
- Run the manifest registration/guest denial regression and Caddy template tests;
  validate the isolated full Caddy configuration before a separately approved
  reload. These are different gates; matching a manifest is not a working split.
- Test real same-origin login, refresh, revoked session, anonymous, ordinary user,
  scoped/revoked PAT and admin reads. Compare result/status/filter/pagination to
  the unchanged route using synthetic PG data. Do not print auth headers/cookies.
- Prove exact method/path routing using receiver-side counters: all six GETs hit
  only the approved admin destination; HEAD, writes, self/token reads, callbacks,
  relay, health, plugin aliases and unknown paths keep their original route.
- Check query encoding/duplicates, origin/Host/port, refresh-cookie attributes,
  no-store on 200/401/403/5xx, NDJSON export completion, partial failure and client
  cancellation. Preserve stream order; HTTP 200 alone is not a successful export.
- With local mocks only, compare normal and isolated placement at equal total
  CPU/memory/PG limits. Record query, pool/lock waits and relay TTFT plus worker
  backlog/drain. Do not claim latency gain before comparable measurements.
- Revert the snippet during active reads/exports and prove new requests use the
  original path, no callback is replayed, and existing workers remain healthy.

## What blocks a complete gateway/admin/worker split

- `router/main.go` registers both route families. Dynamic plugins receive the full
  `Engine.Routes()` conflict snapshot and dispatch via `NoRoute`; removing broad
  prefixes changes plugin safety. Keep all registrations on both instances.
- `/api/user/playground/chat` and `/pg/chat/completions` forward paid traffic.
  Key diagnostics dispatch in-process work; image tasks mix TokenAuth and browser
  UserAuth, and `modules/imagegen` re-enters the same router for paid image relay.
  An `/api = control`, `/v1 = gateway` rule breaks these contracts.
- Legacy `/dashboard/billing/*` and `/v1/dashboard/billing/*` are TokenAuth APIs,
  not dashboard HTML. Payment callbacks must keep their method, raw body, host and
  existing signature/auth chain. The six-route snippet changes none of them.
- Every writer still needs its local option/channel/auth/plugin refresh,
  node-sync/WebSocket invalidation, quota/batch/performance flush and drain.
  Those are not interchangeable with centralized durable workers.
- Master-only settlement recovery, system tasks, credential/subscription/auth
  maintenance, and scheduler triggers from node-sync/auto-disable need explicit
  durable ownership and takeover. Slaves also run referral/bonus/support and
  ChuanAPI accounting outboxes. "slave" does not mean "no background workers".
- Readiness must prove the selected config/auth/plugin generations and worker
  takeover; migration must remain a separate job. Preserve old writer fencing,
  long HTTP/SSE/WebSocket drain, uncertain usage and ledger recovery before any
  mixed-role rollout. This patch supplies none of those guarantees.

## Optional application-side aggregate ingress

This is a separate, narrower source-only pilot. It adds no listener or process
role. For a specifically approved **existing isolated child instance only**, the
normal listener can be restricted by setting all of the following in its launch
environment:

```text
NEWAPI_ADMIN_READ_INGRESS=isolated-aggregate
NEWAPI_PROCESS_ROLE=combined
NODE_TYPE=slave
CORE_IM21_MIGRATION_MODE=serve
HTTP_BIND_ADDRESS=127.0.0.1
```

All ordinary managed-serve prerequisites, including the exact migration receipt,
remain required. A conflicting `HOST`, a desktop startup proof, an omitted
explicit role, or any other node, mode or bind is rejected. Leaving the pilot
unset or setting it to `off` preserves the existing combined HTTP handler and
worker arrangement. Never apply this setting to the primary gateway or to a
listener that must keep receiving auth or payment callbacks.

The pilot permits only `GET /api/log/stat` and the existing private `GET`/`HEAD`
probes at `/api/healthz` and `/api/readyz`. It verifies the exact method, path and
original terminal Gin handler before binding. Nonmatching raw spellings,
upgrades and all other methods/routes are rejected before Gin (including plugin
fallback). Existing `AdminAuth`, PAT scope enforcement, trusted proxy handling,
and original request queries are unchanged. The controller uses SELECT-only
aggregates: quota for the selected historical range, and request/token counts
(RPM/TPM) for the rolling last minute with the original non-time predicates.
These remain restricted admin data. Existing audit hooks (including PAT audit)
and PAT last-use tracking can still write according to the ordinary auth policy;
do not use a read-only DB role.
Raw log rows, export and its lease, and user-level reporting routes are excluded.
The *six-route* Caddy template above remains unchanged and **must not be pointed
at this narrower listener**. A lab routing setup for this pilot must explicitly
select only the aggregate request from its existing host chain; keep callback,
relay, user and admin routes on the unchanged combined destination.

The load balancer must continue to treat draining as unready. Both probes still
pass through the process admission gate; existing readiness reports dependency
connectivity, not worker takeover. Full Gin registration and all existing
worker identities, triggers, lifecycle and refresh behavior remain intact.
This pilot does not split worker ownership, shorten PG lock waits, or prove
safe mixed-role rollout. Roll back any isolated proxy routing before turning
off the pilot so rejected paths do not gain a new destination during drain.

Before running any isolated process or acceptance steps, apply the owner's
integration-before-testing hold and the prerequisites above. Staged offline
checks (not executed) cover launch policy, exact registrations, original guest
denial, raw-path and method refusal, disabled fallback and drain-before-probe.
The source check also ties the `OPTIONS *` refusal to the real HTTP server
wiring. The `api_only` tag keeps this gate independent of built frontend assets:

```sh
go test -tags api_only . -run '^TestAdminReadIngress' -count=1
```

These are not a substitute for real same-origin/expired/revoked JWT and scoped
PAT checks, required auth audit, proxy transport checks, or isolated PG/Redis
acceptance. References: [OWASP ASVS 5.0.0](https://asvs.owasp.org/),
[Authentication](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html),
and [Session Management](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html).

## Source references

- Route contracts: `router/api-router.go`, `router/dashboard-router.go`,
  `router/relay-router.go`, `router/plugin-router.go`, `modules/imagegen/register.go`.
- Authentication: `middleware/auth.go`, `service/authz/enforcer.go`.
- Lifecycle: `runtime.go`, `model/runtime_workers.go`, `service/runtime_workers.go`,
  `controller/runtime_workers.go`, `modules/chuanapi/agents/runtime.go`.
- [Caddy exact method/path matchers](https://caddyserver.com/docs/caddyfile/matchers),
  [snippet imports](https://caddyserver.com/docs/caddyfile/directives/import),
  [proxy headers, retries and cancellation](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy).

## Reusable checks, staged but not executed

The Go regression checks actual registrations and anonymous denial without a DB
or listener. The Python suite uses real Caddy with only synthetic loopback
receivers: raw path/method boundaries (including encoding, case, dot/repeated
slashes), exact query/Origin/Host/port, dummy credential and multi-cookie transport,
non-collapsed cache headers, status/no-store, failed target, client cancellation,
partial export termination and config rollback during an active chunked export.
Every export's receiver count is checked; an HTTP 200 with incomplete stream is
not a successful terminal result. These are not replacements for real PG-backed authorization, cancellation,
export/worker drain or performance acceptance. Missing Caddy is a blocked check,
not an automatic download or silent pass. After the owner's test hold is lifted:

```sh
go test ./router -run '^TestControlPlaneReadManifestKeepsHostRoutesAndGuestDenial$' -count=1
CADDY_BIN=/absolute/path/to/approved/caddy \
  python3 -m unittest discover -s ops/server/tests -p test_admin_read_isolation.py -v
```

Record the final combined revision and raw output. No result from these commands
exists for this source-only handoff.
