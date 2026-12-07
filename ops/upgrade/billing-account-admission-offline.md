# Outstanding wallet reservation policy: offline source handoff

This is a selected isolated PostgreSQL source slice, not an upgrade runbook.
The private scoped receiver may explicitly require the policy in the original
reserve transaction after owner save and before publish/COMMIT. Ordinary nil
receivers and other existing scoped receivers remain byte-for-byte on their
old path, with no added SQL. No production migration, route, environment flag
or admin API is installed. No
new funding owner, second reserve, balancing write, release-on-expiry, refund,
retry, projection or recovery rule is introduced. Existing reservation checks and
all protocols continue unchanged until a separately approved activation.

If eventually qualified, an enabled per-account policy may refuse a new selected standard
wallet hold (including zero-unit holds) or a reservation increase in the original reservation. It bounds the
count and quota of **committed outstanding standard wallet holds plus the
current staged hold** across Keys and gateways that participate in the same
financial-user row lock. It is not a bound on final price, all-protocol spend,
simultaneous upstream connections or 429 behavior. It cannot prevent insufficient
final charge coverage if the original quote under-reserves. It does not give
settlement workers dedicated PG connections or improve database performance on
its own.

## Selected hook and remaining activation preconditions

- Only the private `reserveBillingFinalization` staged save-and-apply branch
  with a non-nil receiver whose `requireAccountAdmission` is explicitly set,
  after original `receipt → financial User → funding → Key` locking and
  `tx.Save(&stored)`, before publishing a receipt/attempt and before dispatch.
  A refusal must roll back that same outer transaction, including both the
  original wallet and token changes. Replays and no-increase calls retain their
  current path without running this check. Do not make a second owner or recurse.
- Call only for the reviewed standard wallet caller and native PG write tx under
  READ COMMITTED. No SQLite, other funding sources, standalone preflight, read
  replica, separate connection, cache or weaker snapshot is authoritative here.
  `checkBillingAccountAdmissionTx` cannot itself see who locked the financial
  User row. Integration must prove the existing writer and every cap-increasing
  selected peer share it, no new selected zero-unit hold bypasses the count guard,
  and that observation happens **after** the staged owner
  save. Missing/disabled policy returns before owner/isolation scanning; no config
  fallback silently activates a row after a database error. The helper returns
  refusal only; eventual API error mapping is separate.
- Scan the fixed public billing schema with one bounded range query, ordered by
  `request_id` and limited to `MaxPending+1` (at most 4097 rows). Match the saved
  current hold exactly, count even zero-quota holds, count the greater of
  `pre_consumed` and `source_held` for each row, and reject duplicates, bad amounts
  or identity, and total/count beyond policy. Already terminal `settled` and
  `refunded` rows do not count. Unknown-delivery, settlement-review and pending or
  review refunds are not released from exposure simply because no request is
  active. `task_owned`, legacy `refund_pending`, subscriptions and unrecognised
  states conservatively make an explicitly enabled policy unavailable pending an
  audited state extension. This also means an account with old task-owned rows
  is not automatically an eligible pilot account.
- Audit older instances, mixed versions, ops writers and privileges/RLS before
  enablement. Missing policy must really mean absent, not a hidden row. Use a
  dedicated, audited provisioning identity; the eventual gateway role must not
  be able to change policy contents. Validate exact policy read visibility and
  public schema/object ownership, no policy-table RLS masking and no unsafe
  relation substitution. Current source refuses active policy-table RLS even if it hides the row,
  and active PG RLS on `billing_finalizations` for the enabled path. An old writer admitting requests
  without running the check defeats the limit even if it takes the same lock.
- Do not use this source to compare separate lanes/escrows: their execution,
  current upper bound proof, funding ownership and cross-node recovery are
  separate. Do not reclaim an unknown hold, delete failed evidence or migrate
  historical rows to make a trial pass. Drain/recovery remains independently
  scheduled and qualified.

## Schema and index proposal, DO NOT execute as part of this slice

Review ownership and grants, migration tooling and exact runtime schema first.
The selected writer requires the fixed five-column permanent policy table,
unique primary key, no RLS or inheritance, runtime SELECT but no policy writes,
and no runtime schema ownership. A missing table is unavailable, not disabled.
Policy changes must acquire the same original financial-user lock and follow
the selected fleet drain/version rules; arbitrary external updates are not
qualified by this hook.
The canonical policy is one row per user. This example does not register GORM
AutoMigrate, create a default enabled policy or add a foreign key that could
change existing user deletion semantics. Details must be validated on the isolated
PG18.6 production-aligned rehearsal before any future operational change.

```sql
CREATE TABLE public.billing_account_admission_policies (
    user_id bigint PRIMARY KEY CHECK (user_id > 0),
    enabled boolean NOT NULL DEFAULT false,
    max_pending integer NOT NULL CHECK (max_pending BETWEEN 1 AND 4096),
    max_reserved_quota bigint NOT NULL CHECK (max_reserved_quota BETWEEN 1 AND 2147483647),
    revision bigint NOT NULL CHECK (revision > 0)
);

-- Independent reviewed step, not inside a transaction block. Do not assume
-- existence by name implies the same definition, completeness or validity.
CREATE INDEX CONCURRENTLY idx_billing_finalizations_admission_open_user_req
    ON public.billing_finalizations USING btree (user_id)
    WHERE state COLLATE pg_catalog."C" IS DISTINCT FROM 'settled' AND state COLLATE pg_catalog."C" IS DISTINCT FROM 'refunded';
```

Before activation, verify exact public relation, index columns/predicate in
`pg_catalog.pg_get_indexdef`/`pg_get_expr`, and `indisvalid`, `indisready`,
`indislive`. The expected shape has exactly one key and one total attribute:
`user_id`, with no INCLUDE columns. The historical index name remains unchanged;
an older covering definition must be replaced through the reviewed migration.
The narrow key permits same-account B-tree deduplication. The query still reads
the original owner rows and sorts by `request_id` before its bounded LIMIT; no
ordering or owner validation is delegated to this index. State transitions still
change indexed data, so this is not a promise of HOT updates or constant index
size. A failed concurrent index build may leave an unusable index; handle
it by a separate inspected migration, not an unconditional drop/retry. EXPLAIN
and benchmark the actual limit+ordered query on an isolated full-size, churned PG
copy, including cold reads and realistic visibility map/dead-row behavior. The
query bounds returned rows, not wall time, leaf pages, or heap fetches. Screen
unsupported active states and manual backlog rather than silently filtering them.
Measure p95/p99 in-lock time, SQL lock/pool wait, scan latency, recovery throughput,
archive impact and index/write overhead against the same no-policy baseline.

PostgreSQL 18 documents the [deduplication restrictions for INCLUDE indexes](https://www.postgresql.org/docs/18/btree.html#BTREE-DEDUPLICATION)
and the [indexed-column requirements for HOT updates](https://www.postgresql.org/docs/18/storage-hot.html).

The predicate includes NULL states and compares terminal names byte for byte.
NULL, differently cased terminal names, and unfamiliar states must reach the
validator and fail closed. A previously installed index using `state <> ...`
does not cover this predicate. Inspect its definition and provision the corrected
index in a separately reviewed offline/concurrent migration before activation;
`CREATE INDEX IF NOT EXISTS` cannot upgrade that old definition. Keep all owner
rows intact during an index replacement.

The ordinary selected writer validates the entire bounded `max_pending + 1`
set in PostgreSQL and returns one aggregate. It checks each row's state, source,
UTF-8 byte length, exact Go whitespace rule and amount bounds, duplicate request
IDs, and the exact current owner before checking count/quota limits. A malformed
row anywhere in that set yields unavailable even if an earlier row already
exceeds the cap. Missing exact current-owner evidence also yields unavailable,
including when that owner lies beyond an already overflowing bounded set.
Ordering and LIMIT still precede aggregation; settled history
and query-plan cost remain part of performance qualification. The checked rows
are materialized after this bound so the shared validity expression is evaluated
once per row before the aggregate consumes it. Qualification, exact-current
matching and amount checks remain part of the same fresh statement.

## Authored acceptance cases and still-needed proof

The fake-driver source regression covers fixed SQL/arguments, inherited GORM
filters, guard rails, missing/disabled policy's single read, count/quota boundary,
zero holds, exact current owner, cross-account/duplicate/missing rows, unknown
states, transactions and cancellation. It does not prove a lock, PG schema,
query plan, rollout safety or production protection. No tests or migration ran.

After source integration and checkpoint approval, a real isolated PG18.6 test
must attempt concurrent new holds/increases across many Keys sharing one user,
prove rollback unchanged for rejected wallet+Key+receipt updates and exactly one
charge per accepted request, preserve replays and unknowns, and show that reads
made after lock wait see other committed holds. Also demonstrate missing/off
transparency for unaffected accounts, independent account isolation, configuration
revision/rollback/fleet consistency, no hidden rows under the chosen role,
unchanged settlement/refund and TTL/crash recovery, and measured recovery access
under load. This slice neither wires those gates nor claims completion.

## Optional original-PG fixture extension (authored, not run)

The existing dedicated `scoped_chat_original_pg_qa` fixture accepts the additional
explicit `TEST_BILLING_ACCOUNT_ADMISSION_QA=original-wallet-selected-only` value.
Its required original opt-in, exact test selector, pinned empty PG 18.6 identity,
restricted role, no-egress, durability and no-AutoMigrate rules still apply.
Do not run this variable with an ordinary untagged test command. The tag and
original opt-in are the actual pre-connection runner selection guard.

Before any fixture writes, an independent installer must prepare the above
policy schema with immutable fixture rows `(1,true,1,100,1)` and
`(2,true,1,100,1)`, in field order user_id/enabled/max_pending/max_reserved_quota/
revision. The runtime receives SELECT only, not any policy write or owner
credential. Start the empty users identity sequence at 1; the fixture explicitly
refuses another original-user ID. Installation is not performed by these tests.
With no additional opt-in, existing scoped fixture behavior and preflight reads
are unchanged. No flag arms a production request.

The extension calls the original paid-wallet and finite-Key writers under
receipt→User→funds→Key locks. Two independent Keys contend for user 2's single
100-unit policy slot; exactly one is expected to commit. The rejected owner,
ledger detail and idempotency header must all be absent. User 1's existing hold
remains unchanged, providing an account-isolation comparison. The pinned
independent physical observer verifies wallet/Key conservation. Replays perform
no extra callback or fresh ACK; unknown delivery still consumes the slot.
No additional Claim, send or settlement is performed by this extension.

This first receiver only allows fresh positive initial holds. Zero and increase
requests are refused by its existing entry contract before SQL; they are **not**
newly supported scoped admission modes. Ordinary nil-receiver holds retain their
prior semantics, including zero, increments and other funding sources. Source
unit cases preserve the evaluator's count of old zero holds. Whole-fleet
protection still requires every selected cap-increasing writer to use an
eligible entry; this is not an all-protocol or legacy-writer guarantee.

Only `ErrBillingAccountAdmissionLimit` can map to a pre-dispatch 429 once a real
HTTP caller is qualified. Other errors remain unavailable/operational failures,
not automatically RPM or balance exhaustion. No HTTP mapping or user-visible
rate-limit claim is introduced here. An output upper-bound quote remains a
separate prerequisite; this cap measures committed outstanding reservations.

Tests/build/SQL have not been run. Concurrent goroutines are authored but do not
by themselves prove a PostgreSQL lock-wait overlap or performance improvement.
