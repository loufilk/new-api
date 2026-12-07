# Finite Key authentication revision: source-only witness

Ordinary relay `TokenAuth` records the authenticated finite Key's positive
owner ID, Key ID and `int64` revision by value in the current Gin context.
The separate diagnostic resolver does not record it. It is not a new
authentication or authorization decision and has no production reader.

The successful publication is after the existing identity and IP checks,
active-account and group decisions, general context setup, final group fence,
local interception decision and token quota check. `SetupContextForToken`
cannot mint a witness: existing callers include the playground's temporary
Key and administrative model-test flow, and the ordinary relay still has
several more possible failures after that helper returns. Both setup and the
start of ordinary/diagnostic relay authorization clear any preceding proof.

The private reader requires an active, non-aborted request, independently
supplied exact owner and Key IDs matching both the witness and existing Gin
identity, and the current request's typed `false` unlimited disposition. It
does not read headers, body or query, and an unlimited Key supplies no finite
witness. No raw Key, fingerprint, quota, pricing, route, or input metadata is
retained in the witness or added to logs, headers or JSON.

This is an ingress observation only. It does not prove current permission or
identify the same revision on the locked database row, certify a finite hold,
identify a fresh financial owner, or observe a Key UPDATE/COMMIT. It cannot
backfill historical requests, authorize movement, close funding, activate
shards or let a failed request dispatch. A future source must independently
match the locked owner/Key/revision and original finite disposition, capture
the database-issued movement in the original transaction, and fence old
writers. The [Key movement HOLD](key-movement-observation-hold-20261205.md)
record describes this remaining boundary if integrated alongside this change.

Security references: the [OWASP Authentication Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html),
[Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)
and [ASVS 5.0.0](https://asvs.owasp.org/) guidance, including 8.3.1 for trusted
server-side evaluation. The source adds no new credential transmission,
session contract or logging. No ASVS verification is claimed.

New focused source regressions include context/body/headers not minting a
proof, exact pair and original int64 value, replacement and malformed finite
scope rejection, Gin copy/abort rejection, setup success/failure, missing and
unlimited identities, and stale-witness removal on the real early fail-closed
branch. The positive binder is tested with an in-process fixture, not a
successful live auth/DB/Redis route. All tests remain **not run**. The final
integrated review should additionally exercise real isolated TokenAuth success,
quota rejection, interception, diagnostic bypass exclusion, and rebind; no
production or billable upstream is needed.
