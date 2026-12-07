# Original Key disable and finite-Key paid lane: private source seam

**SOURCE ONLY. No test, compiler, SQL, connection, provisioner, migration or
runtime was executed for this change. Not a production release.**

Base: `389529bb4caf98ae476a738331c7198f1f5f886e` (tree
`1def1eea4ad998f11305551afbc58243a1a77d08`).

## What changed

`Token.updateStatusForOwner` now calls a private transaction-body method.
The ordinary wrapper still owns the identical `DB.Transaction` and applies the
same receiver/status/revision mutation only after successful COMMIT. Existing
owner role/status/auth-version, group-version, enable-time expiry/quota/group,
routing validation, permission invalidation, previous-status and error behavior
remain in their original order. No new callback, public API, option, migration,
actor permission or ordinary lane read was added.

A **test-only**, separately build-tagged fixed fixture composes that exact
original writer with `stopBillingLaneV1GrantTx` in one native PostgreSQL
transaction. Its only action is disable one fixed synthetic finite Key:

1. Inspect the actual transaction, PostgreSQL 18.6, durability, native identity,
   three fixed roles, memberships, active old sessions, 2PC and effective table
   **and column** privileges. The first accepted native identity is retained and
   later transactions must match it; names/flags alone are not reused as proof.
2. Validate a tiny synthetic fixture rather than a copied customer database.
3. Run original status writer: lock User, lock Key, advance its permission
   revision, update its status. These writes are **uncommitted**.
4. Verify the original finite Key and paid-only owner binding; enumerate at
   most two non-drained grants for the original Key **before filtering by
   generation**. Exactly one matching open grant is required. A different or
   additional grant fails closed and rolls back the original status write.
5. Stop that grant using the existing native helper, then COMMIT once. There is
   no new User/Key lock after grant acquisition. No ledger/owner/usage/quote,
   wallet, Key balance, held, spent or return field is written by this adapter.

If dispatch wins the grant first, it can remain dispatched/unknown and held.
If stop commits first, later fresh dispatch must reject the stopped grant.
Neither a stop, a lease timeout, a missing ACK nor a retry releases or reallocates
unknown money. A second disable attempt is refused rather than used to create a
new generation. The native fixture error is fixed and never echoes DSNs, Keys or
PostgreSQL error text.

`billingLaneV1CredentialIntegration` is still **false**. Ordinary enable,
SelectUpdate, token delete/edit/batch, User/role changes, funding/renewal, config
writes, legacy workers and other binaries are **not** claimed fenced by this
fixture. Existing comments saying that general integration is absent remain true.

## Restricted fixture contract (not provisioned)

This source deliberately contains **no installer**, AutoMigrate, seed DDL, caller
DSN, arbitrary SQL callback, role switch, generic action or unsealing helper.
A separately reviewed trusted installer must prepare a fresh isolated, no-egress
cluster and must remain quiescent during the run. Never point this at a renamed
production database or transfer any real account/key data.

- Literal `127.0.0.1:55486`, database `newapi_lane_fixture_key_fence`.
- Native login `newapi_lane_fixture_key_writer`; the fixed credential is clearly
  synthetic and only belongs to this disposable fixture.
- NOLOGIN/non-superuser owner `newapi_lane_fixture_schema_owner` owns DB, public
  schema and the four tables. NOLOGIN/nonprivileged retired role
  `newapi_lane_fixture_old_writer` has no membership, live session, prepared
  transaction, CONNECT/CREATE/TEMP, effective data mutation or accessible
  application SECURITY DEFINER function.
- PostgreSQL **18.6**, fsync/full_page_writes/synchronous_commit all on,
  max_prepared_transactions=0, no PG environment settings, no alternate DSN.
- Runtime has SELECT on `users`, `tokens`, `billing_lane_grants_v1` and
  `billing_finalizations`, column UPDATE only on `users.auth_version`
  (required by PostgreSQL for the existing User `FOR UPDATE`),
  `tokens.status/cache_revision`, and `billing_lane_grants_v1.phase`.
  No table-wide UPDATE, INSERT, DELETE, TRUNCATE, REFERENCES, TRIGGER, MAINTAIN,
  schema CREATE or DB CREATE/TEMP. It also needs direct EXECUTE on the built-in
  `pg_catalog.pg_control_system()` for actual system identity readback.
- Only those four ordinary permanent tables, no views/partitions/inheritance,
  RLS/rewrite rules, extra application relation or noninternal triggers. This
  deliberately **does not qualify the full production lane-trigger schema**.
- One synthetic User ID 910001 (`original-fence-qa`), one finite enabled Key ID
  910002/name `original-fence-qa`, fixed fixture Key string, `fixture-group`,
  no expiry, no auto/smart/cross-group route. All initial auth/cache revisions 1.
  Paid-only wallet with quota=quota_paid, bonus=reward=0.
- One fixed lane `original-key-fence-qa`, epoch/generation=1, frozen original
  binding; valid existing held owner rows and conservation checks. The fixture
  must retain synthetic owner evidence and grant values for inspection.
- No status invocation can create or fund a grant. No runtime writes owner rows.

The guard prevents the named retired role from continuing old writes under this
fixed fixture policy. It is **not a security boundary against a trusted DBA**,
proof that no other process holds the new runtime credential, a replacement for
process isolation, or a complete production old-writer migration protocol.

## Authored regression coverage (all unrun)

`TestBillingLaneOriginalKeyFenceQA` contains:

- Exact single generation accepted; absent, second, changed revision/generation,
  or already stopped grant rejected (pure checks, not authorization by itself).
- Stop before fresh dispatch rejects it (existing pure planner).
- Dispatch then unknown then stop preserves owner and all held amounts; no
  refund/drain allowed (existing pure planner).
- Native transaction deliberately errors **after** original status/revision and
  grant stop; failed COMMIT followed by independent readback must equal baseline.
- A successful native disable changes only status, cache revision and grant
  phase; User/Key quota, existing owner rows/quote/held/unknown data stay equal.
  A second call fails without another revision increment or monetary change.

The two dispatch ordering cases are sequential planner regressions, **not real
concurrent MarkDispatch races**. No transport, current production DDL trigger,
full credential-writer inventory, Redis invalidation, actual cancellation or
COMMIT-ACK network loss has been exercised by this fixture. These are remaining
qualification items, not inferred passes. The runtime fixture itself still
requires independent preparation/review before its first execution.

## Future exact selector (NOT executed)

After separately approved fixture preparation only:

```sh
TEST_SCOPED_CHAT_ORIGINAL_PG=owned-disposable-original-owner-no-egress \
TEST_LANE_ORIGINAL_KEY_FENCE=fixed-disposable-original-writer-only \
go test -tags=billing_lane_original_key_fence_qa ./model \
  -run '^TestBillingLaneOriginalKeyFenceQA$' -count=1 -parallel=1
```

The lane-specific **TestMain selector** runs before the existing scoped Chat and
ordinary model bootstraps. Setting `TEST_LANE_ORIGINAL_KEY_FENCE` without its tag
(including an empty or malformed value), or tagging without both exact opt-ins,
refuses before any connection or ordinary AutoMigrate. A wrong
run/count/parallel/bench/fuzz selector or inherited PG/DSN settings also refuse
before a connection. With the lane tag absent and its opt-in unset, the original
scoped Chat selector runs unchanged. The two fixture tags are explicitly
mutually exclusive: combined `billing_lane_original_key_fence_qa,scoped_chat_original_pg_qa`
panics in init before TestMain instead of falling through to either environment.
A pure selector regression covers those opt-in boundaries; it is authored only.
All lane-specific files are `*_test.go`; no application binary gets an opener or
caller from them.

Local checks performed: formatting and `git diff --check` only. No runtime
pass/count/performance result is asserted. Source review applies server-side
live owner checks, revision invalidation and secret-free error reporting from
[OWASP Authentication](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html)
and [Session Management](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html).
This is not a claim of ASVS certification.
