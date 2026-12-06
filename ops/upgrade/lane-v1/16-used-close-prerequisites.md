# Used paid-lane close prerequisites - source only

Base: `4d643b55767a3f9d002480ad43a07ba4f8084804`. This slice expands
read-only reconciliation to a stopped lane that has historical original owners
and no spend because all were proved never dispatched and cancelled. The
existing unused-return adapter correctly rejects any historical owner; this
observation does not relax that rule. No new DDL, credit, return, runtime,
route, migration, production switch, test or build was executed.

| History | Readback now | Closure |
| --- | --- | --- |
| No original owner, no spend | Not a used-history observation | Existing sealed unused-return contract only |
| All original owners cancelled before dispatch, zero spend | Exact terminal proof per owner and current counters required | Separate used-history receipt still required |
| Positive spend, resolved owners | Existing evidence and conservation unchanged | Separate used-history receipt still required |
| Unknown, held, or unsupported outcome | Refuse | No financial motion or reallocation |
| Fully spent, zero remainder | Observe exact use and zero remainder | A distinct terminal receipt is still required; no zero-value wallet write |

## Prerequisites for a future write, not authorization

1. Fence new dispatch and allocation and finish current owners. Pin an
   independently reviewed deployment manifest of writer relations, routines,
   authenticated login OIDs and exact image/generation, including gateway,
   worker, job and migration identities. The database owner/migrator is not a
   runtime login. A nonowner writer must never be able to bypass, remove or
   redefine its fence. Neither the read-only catalog inventory nor the
   two-table synthetic generation sample establishes this manifest.
2. Prove the deployment fence on the actual protected write paths: legacy and
   candidate open sessions, reconnect, inherited/SET ROLE, definer functions,
   rollback binary, role replacement, fully drained application send leases,
   and no unresolved prepared transactions. An ingress switch, namespace
   advisory lock, startup role flag, snapshot or lease expiry does not alone
   exclude stale writers or previously admitted outbound requests. Keep older
   pooled credentials unable to write even after process restarts.
3. Request one stable close ID bound to immutable lane ID, funding epoch,
   holder generation, original paid user, original finite Key ID/fingerprint
   and linked allocation receipt. One explicit READ COMMITTED transaction
   obtains global writer-generation fence, then group namespace, original
   User, original Key, lane control and grant in that order. Re-check that the
   persisted stopped grant matches current highwater and has no holds in the
   actual close transaction. Never take a request-owner row lock after grant;
   protected terminal evidence is immutable, and fresh reserve/dispatch is
   excluded by the stopped grant and the same grant lock. Re-read the complete
   bounded owner/terminal/funding/ledger cohort on that transaction, and reject
   partial, stale, malformed, absent, conflicting or over-bound evidence.
   Do not enter this write path with a stale readback as an authorization token.
4. Re-check the actual recipients under those locks. The original original
   wallet user must still exist; never retarget paid funds to a replacement
   account or mix funding from bonus/reward/subscription. Require the same
   finite original Key ID, user and constant-time fingerprint; never create,
   enable, rebind or update the remaining balance of a replacement/unlimited
   Key. Stop and report unsupported deactivation/deletion cases rather than
   silently crediting another identity. Reject out-of-range values and prove
   the exact paid-wallet and finite-Key deltas against the bound remainder.
5. Persist the immutable receipt, exact positive original-wallet/Key return
   (if any), drained state, and durable post-commit cache/version notification
   as one transaction. Commit a zero-remainder receipt without a wallet/Key
   write. A distinct unique ID and one close per original allocation prevent
   competing retries. Lost COMMIT ACK is unknown, not a refund/re-credit
   permit. Read exactly the stored close/ledger outcome; changed inputs, owner,
   generation or proof never make a new credit possible. Retain all owner,
   usage, accounting and idempotency evidence through rollback.

The all-writer database enforcement is a blocking integration prerequisite, not
a choice for the readback function to make. Leave `06-sealed-unused-return.sql`,
request ownership and ordinary quota behavior unchanged. There is no new
activation or same-database rollback permission in this batch.

## Unrun regression source

`TestObservedBillingLaneV1ZeroSpendRetainsCancellationHistory` uses only
synthetic evidence. It accepts the complete stopped cancellation-only
inventory, still leaves the grant stopped, and rejects missing/unknown/invalid
owner proof and unsupported settlement evidence. It does not execute or test
the native SQL reader, write isolation, wallet movement or a release.
