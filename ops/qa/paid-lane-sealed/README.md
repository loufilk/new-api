# Sealed paid-lane offline preflight

**Source-only checkpoint. Not executed or production-qualified.** This command
only compares local Git identity and an independently approved fixture capture.
It never connects to PostgreSQL/Redis, starts a service, alters a role, migrates,
spends money, unseals a grant, or enables request dispatch.

After the test hold is lifted:

```sh
python3 ops/qa/paid-lane-sealed/preflight.py \
  --repository /path/to/clean/final-candidate \
  --contract /private/approved-contract.json \
  --evidence /private/isolated-capture.json
```

Keep the contract and capture outside the candidate checkout. Use a trusted
local Git installation, process environment and checkout. This gate checks
`HEAD`, its tree ID and ordinary Git status including untracked non-ignored
files. Git optional locks and fsmonitor are disabled for these queries; this
is not a sandbox or verification of Git configuration, index flags, ignored
files, or changes occurring concurrently after the check. Use a fresh
checkout and keep it unchanged during the fixture. Duplicate JSON object keys
are rejected at every depth. The separately reviewed contract contains:

- `schema`: `paid-lane-sealed-contract/v1`; `purpose`: `isolated-fixture-only`.
- `commit`, `tree`: full, approved **final candidate** Git SHA values. Neither
  this source checkpoint nor an old funding prototype is an approved release.
- `capture_sha256`: SHA-256 of the exact approved raw JSON capture bytes.
- `database`: a disposable `newapi_lane_fixture_` name; `disposable_cluster_id`:
  independently verified temporary cluster identity (8–128 characters).
- `old_writer_roles`: exhaustive independently reviewed old-writer role names;
  must include inherited/SET ROLE routes and not just the old service login.

Capture schema is `paid-lane-sealed-capture/v1`, with matching `commit`/`tree`,
`redis_enabled: false`, `lane_activation_allowed: false`,
`real_upstream_allowed: false`. `postgres` contains matching `database` and
`disposable_cluster_id`, loopback `server_address`, `server_version_num: 180006`,
`fixture_mode: isolated`. `old_writers` contains exactly one object per expected
`role`: `can_login`, `superuser`, `owns_database`, `owns_money_relations`,
`effective_money_write`, `membership_escalation` are all false; `active_sessions`
and `prepared_transactions` are integer zero. Missing facts fail closed.

A collector must obtain role/ownership/effective privileges, active sessions and
prepared transactions from real isolated PostgreSQL, not fabricate booleans from
configuration. NOLOGIN alone does not fence already-connected transactions;
PUBLIC privileges, inherited roles, ownership and superuser privileges matter.
The capture must be reviewed outside this script before its digest is approved.
Loopback and a database prefix do not prove isolation (SSH tunnels can proxy a
real database). Never provide DSNs, credentials, customer records or real IDs.

Exit 0 means **only the supplied capture and Git checks are consistent**. It
is not proof that the capture is authentic or still current. Both acceptance
and rejection JSON say `activation_allowed: false`, `live_fence_verified: false`, and
`production_qualified: false`. Runtime fencing must remain held and be checked
again on the exact connection immediately before any later fixture operation.
Live fenced-writer negative tests, transaction rollback/replay, cancellation,
unknown submission and conservation checks remain separate mandatory gates.

`test_preflight.py` contains offline regression methods (including mutation
subcases), covering exact source/capture identity, duplicate JSON keys, dirty
trees, Git command flags, fixture identity, old-role privileges/sessions/
prepared transactions, missing/duplicate writers, and forbidden cache activation
or dispatch. They mock Git and cannot contact a service. They are **written but
not run** in this source-only checkpoint. After authorization:

```sh
python3 -B -m unittest discover -s ops/qa/paid-lane-sealed -p 'test_*.py'
```
