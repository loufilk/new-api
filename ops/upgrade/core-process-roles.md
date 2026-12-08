# Core process roles

`NEWAPI_PROCESS_PROFILE=core-v1` enables three separately runnable processes on
the managed PostgreSQL serving path. An unset profile retains the existing
combined process and its `NODE_TYPE` behavior.

## Ownership

| Process | HTTP surface | Background ownership |
| --- | --- | --- |
| `gateway` | Relay, host task protocols, native plugin routes, asynchronous image tasks, token billing reads, health probes | Request and asynchronous image work; local channel/options/plugin/authz sync; local metrics, quota buffers, refunds and cache hydration |
| `admin` | Core console/API, payment callbacks, wallet/A07/support/partner management, public catalogue, health probes | Local caches, configuration sync, metrics and owned request finalizers; durable job creation remains available |
| `worker` | GET/HEAD `/api/healthz` and `/api/readyz` | Referral and bonus maintenance, seven agent accounting/maturity/expiry/settlement duties, support outbox, billing recovery, credential/subscription/auth maintenance, system task scheduling/polling/cleanup |

Every process retains the cache and buffer lifecycle needed by its own writes.
All three install the same local refund and hydration owners before producers
start, and finish those owners before closing shared pools. The existing
projection/exporter commands continue using their own durable consumer claims;
this profile does not silently enable additional ClickHouse consumers.

The `imagegen`, `chuanapi` and `canvaslink` extensions are in this core build manifest. Every
route and lifecycle contribution must declare its process owner. An unknown
extension, missing owner, or worker-owned business HTTP surface rejects startup.
Schema and data migration descriptors execute only in the separate migrator.

## Launch contract

Run the migrator from the exact executable that will serve all three roles:

```text
NEWAPI_PROCESS_ROLE=combined
NEWAPI_PROCESS_PROFILE=<unset>
NODE_TYPE=master
CORE_IM21_MIGRATION_MODE=migrate
CORE_IM21_RELEASE_ID=<32 lowercase hex characters for this release>
SQL_DSN=<explicit primary PostgreSQL URL>
LOG_SQL_DSN=<explicit independent log PostgreSQL URL, or unset when shared>
```

Each process then uses the same executable, database pair, rollout mode and
release ID:

```text
NEWAPI_PROCESS_PROFILE=core-v1
NEWAPI_PROCESS_ROLE=gateway|admin|worker
CORE_IM21_MIGRATION_MODE=serve
CORE_IM21_RELEASE_ID=<the migrator release ID>
SQL_DSN=<primary runtime PostgreSQL URL>
LOG_SQL_DSN=<log runtime PostgreSQL URL, or unset when shared>
HTTP_BIND_ADDRESS=<the intended interface>
PORT=<the process listener port>
```

`CORE_IM21_ROLLOUT_MODE` retains the existing locked/active rollout policy. The
core profile requires managed `serve`; it cannot run automatic schema migration
and cannot be combined with desktop startup proof. Its worker ownership sets
the legacy master scheduling branches explicitly, independently of the supplied
`NODE_TYPE`. Runtime authorization initialization loads deployed policies without
reseeding them or rewriting built-in role grants. Initialize the existing setup
and authorization data before splitting a deployment.

Preserve the same intended session/authentication configuration and Redis
namespace on the gateway and admin, and route each URL family to its owner.
Existing authentication, origin checks, permissions and billing middleware
remain attached to their endpoints. Starting the worker and observing readiness
before admitting new gateway traffic prevents new durable work from waiting on
an absent consumer.

## Restricted dispatch surfaces

The core admin returns HTTP 503 with `standalone_dispatch_unavailable` before
executing these directly dispatched operations:

- POST `/api/user/key-diagnostics/runs`
- POST `/api/user/playground/chat`
- GET `/api/channel/test/:id`
- POST `/api/plugin/task/:key/dryrun`
- POST `/api/request_plugin/dry_run`

Existing diagnostic history remains on admin. The all-channel test endpoint
creates a durable system task, which the worker executes. No browser identity
or credential is forwarded between roles by this profile.

The gateway returns 404 for control namespaces `/api` and `/public-api`, except
its health probes. A plugin whose native path starts with `/api` remains
available through its explicit `/<plugin>/...` alias. This prevents a removed
control URL from unexpectedly becoming a paid native-plugin fallback. Admin
has no native plugin dispatcher; worker has no business routes or frontend.

Provider `scheduled` hooks currently carry only in-process execution state, so
core startup refuses an enabled hook. The permanent registry policy also rejects
later activation, upload or generation replacement that would enable one.
Repeating a provider POST after a lost acknowledgement requires durable evidence;
a process-owner lock does not supply that evidence. Combined keeps its existing
provider hook behavior.

## Worker ownership and recovery

One core worker holds a dedicated PostgreSQL session advisory lock for the
current database/schema (`classid=832653146`). A second worker fails before
admitting background producers. The primary pool needs at least two connections:
one remains dedicated to ownership. Use a direct PostgreSQL connection or a
session-pooling configuration; transaction/statement pooling is outside this
owner contract.

The owner verifies both its PostgreSQL backend identity and its actual advisory
lock every second, with a two-second query budget. An error or missing lock
immediately closes HTTP and worker admission, cancels accepted worker/plugin
work, and causes an error exit after the ordinary bounded shutdown path joins
refunds and finalizers. Graceful shutdown retains the owner connection through
those joins. It discards the physical connection afterward, so the advisory
lock is never left on an idle pooled connection.

A replacement worker starts after the previous owner disconnects, including
after a process kill. Original task leases, financial operation IDs, request
owners and ledger uniqueness determine recovery and settlement. Unknown
upstream delivery remains unknown; acquiring this process lock does not permit
replaying it. A supervisor may retry a rejected worker startup with backoff.

## Switching from a combined deployment

The owner lock coordinates core workers. Old combined binaries do not participate
in it. Before enabling the split deployment:

1. Pin the candidate executable and database pair, preserve original financial
   rows, and rehearse the managed migration on an isolated production-shaped copy.
2. Stop old ingress admission and scheduled production, drain accepted streams,
   asynchronous image tasks, refunds and buffers, and verify per-request ledger
   reconciliation. Stop old supervisors as well as their current processes.
3. Establish and verify the intended old/new database and provider dispatch
   boundary, including preopened connections, reconnects and cached credentials.
   `NODE_TYPE`, a ready probe, a process exit code or an empty process list is
   insufficient evidence that an old writer cannot reconnect or send upstream.
4. Run the exact candidate migrator, start the core worker, then admin and
   gateway, and verify routing, read-only health, failed duplicate worker startup,
   killed-owner replacement, long-stream drain and original-ID reconciliation.

Keep the retained owner/idempotency/event/ledger data when stopping or rolling
back. A rollback executable must understand every state the candidate wrote;
restoring an older database snapshot would discard payments and settlements
created afterward. Lane accounting has its separate compatibility and dispatch
fencing requirements; role separation does not satisfy them.

Security references used for this boundary: [OWASP ASVS 5.0.0](https://asvs.owasp.org/),
[Authentication](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html),
[Session Management](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html),
and [Authorization](https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html).
The affected controls are server-side role exclusion, deny-by-default runtime
contributions, preservation of the original authentication/CSRF chains, and
generic secret-free ownership errors.
