# Finite-budget lanes: qualification and the remaining owner contract

## Checkpoint, not activation

Base: `29bd94b09f5a93a8dd4a37c35be0ef4ca774ea30`. This change is a
read-only operator tool plus an integration contract. It **does not implement
production lanes**, move funds, change normal billing, install schema, switch
accounts, or authorize a rollout. Tests are provided but deliberately not run:
the owner asked to finish planned code changes before the next test phase.

The inspected historical branches are:

- startup fence: `3e02e7fc008dba4bbb3d321af551cb42e71726cf`
- finite-budget dispatch: `9971cfcf6f3504758b8cb1c0491f740d63dbc841`
- financial view: `1d46dfc40e5f3657afbca14eb3064d96bb64ba59`

Their model/HTTP implementation is guarded by `enterprise_lane_lab`, and their
paid escrow + finite-Key balance is not physically sharded PostgreSQL. The
ordinary source at this checkpoint does not contain those tables or gateway
hooks. Copying the lab route into the production handler would create another
request owner independent of `BillingFinalization`, which is not acceptable.

## Read-only qualification command

After the integrated source checkpoint is saved and the owner’s current test
pause is lifted, compile and run against **explicitly authorized isolated PG**:

```sh
go build -o ./lane-readiness ./cmd/lane-readiness
# Supply a temporary, least-privileged read account in the environment;
# do not put DSNs or passwords in a command transcript or a checked-in file.
./lane-readiness -schema public -timeout 5s -require-clear
```

`LANE_INSPECT_PG_DSN` is deliberately separate from the gateway's `SQL_DSN`.
There is no fallback to a production DSN. The tool uses a single connection,
a read-only repeatable-read transaction, a bounded statement/lock timeout, and
schema-qualified relations. `row_security=off` makes a filtered partial read
fail instead of incorrectly certifying invisible rows. It never emits driver
errors, rows, original Key fingerprints, user IDs, or request IDs.

The JSON reports aggregate checks for:

- paid/Key budget conservation and nonnegative bounded counters;
- outstanding/ambiguous requests, immutable user/Key/epoch correspondence;
- receipt totals against each lane's held/spent/open counters;
- more than one undrained epoch for the same lane;
- legacy lane/ordinary `billing_finalizations` request-ID collisions;
- missing, duplicated, wrong-owner or wrong-amount funding/return entries;
- detached projection identity, amount and terminal consistency if present.

Exit 0 means the snapshot inspection completed (and with `-require-clear`, no
legacy escrow blockers were found). Exit 1 means unavailable/partial schema,
permissions, cancellation or timeout. Exit 2 means outstanding legacy escrow.
`activation_allowed` is **always false**, including an absent or clean schema.
An absent schema with remaining lab ledger entries is not clear. A misspelled
or missing schema is an error. No query repairs a discrepancy.

This is a cold reconciliation scan, not a request-path query. Five seconds may
not suffice for a large authorized copy; increase up to 60 seconds explicitly,
record the elapsed time and DB load, and treat timeout as unverified, not clean.

Limitations: it does not validate every operation-signature encoding or prove
historical completeness after illicit deletion. It cannot reconstruct original
Key escrow if historical data were altered. A snapshot cannot fence a running
old binary or prevent a later writer. Clean output is **not** a substitute for
continuous authority enforcement, protocol tests or funding approval.

## Smallest safe Off-first implementation contract

Do not create a second request owner table. `BillingFinalization.request_id`
remains the only financial owner for normal, lane, task and recovery paths.

1. **Additive metadata, disabled writer**: add an immutable optional binding
   (`lane_id`, `funding_epoch`, original holder generation) associated with the
   existing finalization owner, not an independent debit authority. Each public
   entry point must consult this binding before selecting normal or lane code.
   No binding means the existing owner path is unchanged. A bound owner may
   never fallback to ordinary precharge, re-price, or bind a replacement Key.
2. **Funding grant**: one PG transaction verifies the original user's funding
   policy, original finite Key and immutable identity, records the globally
   unique transfer operation, subtracts the exact paid and Key allocation,
   and inserts the lane budget/epoch. Budget source shares need explicit
   representation before bonus/reward/subscription support; do not flatten
   them into paid funds. Retries verify the exact transfer tuple, not a boolean.
3. **Reserve and dispatch**: in the same transaction claim the existing request
   financial owner, bind the lane/epoch, and debit only that finite budget's
   available balance into held exposure. The resulting cap must cover the
   qualified quote and output bound. A separate commit-acknowledged one-way
   dispatch claim verifies current generation and admission state. Lost ACK is
   not a new dispatch grant. Neither Redis nor a lease timeout can authorize
   re-issuance of an uncertain charge.
4. **Settle**: use the original owner and observed final usage. Atomically move
   held to spent, release only unused allocation inside that same bucket, and
   write the unique settlement/outbox evidence. Actual over cap is review, not
   silent debit of a second wallet path. A committed owner replay only returns
   its recorded result. Unknown delivery is retained indefinitely until there
   is real evidence, not expired into available funds.
5. **Stop and drain**: disabling the feature blocks new allocation/reserve and
   dispatch; it does not stop settlement/recovery of existing owners. A stopped
   generation cannot be replaced while dispatched/unknown/held owners remain.
   Return only unspent allocation with original funding-share and Key identity
   in one unique return transaction. Deleted/revoked Keys are not revived.
6. **Runtime isolation**: an instance reads generation from PG when obtaining
   dispatch authority; notifications are only acceleration. Redis loss fails
   closed where correctness depends on it. A lease expiry removes dispatch
   permission, never makes funds reusable. Shared PG connection budget must
   reserve service capacity for completion/recovery without merely multiplying
   each instance's pool. There is no claimed performance benefit until measured.

### Lock order and rollback boundary

Existing wallet code takes the durable request owner before financial user/Key
locks in its reserve/settle path. Before connecting lanes, inventory *all*
funding, grant, request, release, top-up, Key rotation, revoke and admin writes.
Use a single documented order: request owner (where applicable) -> financial
user (only root transfer/control operations) -> original Key (where applicable)
-> lane grant/epoch -> budget row. No drain may hold a bucket while waiting for
a request owner; stop first, then reconcile and claim closure without reversing
the order. Prefer small per-request bucket transactions with no root user lock;
that is the point of finite prefunding, not an additional lock layer. Exact
existing lock order must be rechecked when adapting, never asserted from this
proposal as implemented fact.

A common owner/binding migration alone does not make old writers compatible.
Deploy reader-aware binaries everywhere before permitting the first nonempty
lane binding. Off mode must still settle/drain existing bound owners and refuse
an unsafe downgrade. Original `6b7346c` / `a20c3cdd` cannot be promised a same-DB
rollback after activation. Require a compatible drain/recovery version or zero
outstanding bindings and a verified stop of old writers. Rollback does not drop
columns or erase request idempotency/ledger records.

### Acceptance deferred, cases already specified

Written PG qualification regression covers clean/absent/partial schemas,
unknown delivery, generation mismatch, ordinary-owner collision, funding/return
corruption, SQL-identifier rejection and cancellation. Integration still needs
same-request concurrent ordinary/lane admission, dispatch ACK loss, same owner
restart, Key revoke/rotate, all funding sources, transfer/return once, timeout
without expiry refund, stale-worker fence, old/new compatibility, projection
replay, and final per-ID reconciliation under the user's fixed load.

A complete closed loop requires coordinated edits to the existing ordinary
session/owner handling, finite budget implementation, startup/control writers,
and protocol-pricing qualifications. They are deliberately not half-connected
in this patch. Neither read-only tool nor paper contract counts as completed
production multishard functionality.
