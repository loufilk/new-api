# Sealed unused-return source checklist (not executed)

This is NOT a production rollout or a passed acceptance report. Current scope
returns only a stopped grant with no retained owner history and zero spent,
held and open requests. Existing source seals and lab-only capability remain.
It does not return a grant with completed consumption, unknown delivery or even
a retained never-dispatched-refund owner. It never changes a Key's status,
fingerprint, revision or `used_quota`, and never creates a replacement Key.

## Atomic and replay matrix

`billing_lane_return_v1_test.go` specifies rollback-only real PG fixtures:
- open grant rejects; stopped with default return seal rolls back both paid
  wallet credit and original Key remaining-capacity restoration;
- ledger operation does not survive the failed receipt insert;
- replacing original Key material rejects a fresh return without restoring it;
- a fresh return requires the locked original Key to still be explicitly finite.
  An unlimited or NULL quota mode, even with the same fingerprint, leaves the
  wallet, Key counters, stopped grant and return operation untouched;
- immutable historical replay remains readable after an already returned Key's
  mode changes, without another credit;
- exact return replay returns historical receipt without another credit;
- another return ID or wrong funding ID fails after original return;
- any retained owner vetoes return even if aggregate counters incorrectly zero.

`billing_lane_savepoint_v1_test.go` specifies transport-injected cancellation,
rollback-to failure, release failure, and panic cleanup. These tests alone do
not prove driver/PG behavior. The real PG fault campaign must separately cover
connection loss during ROLLBACK/RELEASE and COMMIT ACK loss. No fixture may
silently turn an ambiguous commit into permission to fund or return again.

## Required two-connection PG fixture (not run)

Keep the namespace, parent grant and owner tables in a dedicated disposable
`newapi_lane_fixture_*` database. No production copy or real credential.

1. Connection A begins, stops the unused grant, prepares full return and holds
   commit. Connection B begins a fresh owner INSERT for that same epoch.
   Observe B waiting at `billing_lane_fresh_owner_v1_live` NO KEY UPDATE.
   Commit A: B must reject stopped/drained after its wait, not create an owner.
   Roll back A variant: B may proceed only if grant remains open and live; if
   stop was already committed before A, B must still reject stopped.
2. Connection B wins fresh owner INSERT and retains parent NO KEY UPDATE.
   A must wait without locking an owner row. Commit B: after locking parent, A
   must see the owner and reject return. Roll back B: no owner is counted, so a
   separately stopped zero grant may return. The AFTER INSERT trigger must NOT
   run for ON CONFLICT exact replay; replay after stop/expiry remains read-only.
3. Try `drained` without receipt; force deferred constraints immediately: must
   fail. Try receipt without drained parent: must fail. Try wrong credit user,
   operation kind/account/amount or extra ledger row: must fail.
4. Lose return COMMIT ACK, then change original Key mode or rotate/delete it
   and repeat SAME IDs: read historical immutable proof only; no restoration of
   new Key authority. Before any successful return, missing/replaced or no
   longer explicitly finite Key must reject, not recreate. The finance and Key
   write remain under the same transaction's locked row and finite-mode CAS.
5. Place wallet or original Key at quota ceiling before return. Reject safely;
   keep grant stopped, all escrow/counters/receipts unchanged and recoverable.
6. After successful return, advance original generation and replay older return:
   old receipt acknowledged, new grant and wallet untouched.

## Remaining acceptance and rollout gaps

- Source/SQL are not compiled or executed in this task phase by user request.
- The schema has both receipt-to-drained and drained-to-receipt checks. Exact
  request-binding/signature verification remains in the application in addition
  to DB identity/FK/amount/direction checks. Reconciliation must repeat both.
- Funding/return helpers are SQL-only and explicitly refuse Redis-enabled lab
  processes. Runtime durable version/outbox/cache publication remains required;
  no cache invalidation may run inside this financial transaction.
- Global namespace lock is a review safety boundary, not a performance result.
  Before activation, EXPLAIN the owner existence query on production-sized
  synthetic data with `billing_finalizations_lane_v1_epoch`; record rows/buffers
  and lock wait separately. Do not run schema/index scripts on production.
- Avoid counting a scan of all history while holding the namespace lock. The
  current source has an epoch index; production migration must independently
  assess online index creation, free disk/WAL and lock timeout.

## Fresh-owner SQL follow-up boundary

`08-sealed-fresh-owner-gate.sql` rejects non-held initial states, nonzero actual
usage, expired/stopped original grants, and caps above current paid/Key lane
availability. It does not prove input estimation or atomically certify the
application's subsequent grant CAS. The current quote has no certified input
upper-bound field. A runtime adapter remains forbidden until that contract and
a fresh-owner unique-event/CAS witness are implemented and reviewed. Do not add
an all-history same-epoch aggregate scan to every production transaction merely
to mask this missing contract; full aggregation belongs in independent bounded
reconciliation/acceptance, not the hot admission/settlement path.
