# Paid-lane integration boundaries, pinned to checkpoint 8bb2dec

Source-only design plus pure allocation arithmetic. Neither interface proposed
below is implemented as a funding/settlement runtime. There is no endpoint,
worker or environment switch that can call this code. Ordinary billing remains
unchanged. No tests or services were run after the owner's hold.

## Interface 1: atomic paid-wallet and original-Key transfer

Proposed model primitive:

```go
FundPaidLaneGrantTx(tx, immutableBinding, transferID, allocation, lease)
    -> immutableTransferReceipt, preparedGrant, replayed, error
```

Existing ordinary requests already freeze both sides in one transaction:
`service/BillingSession.reserveDurableLocked` calls
`model.ReserveBillingFinalization`, whose callback invokes
`modules/chuanapi/wallet/Funding.PreConsumeInTx` / `ReserveInTx` and then
`model.ReserveBillingTokenTx`. This is per-request preconsume, not grant funding.

A grant funding implementation must lock the financial user, original finite
Key and lane control row in that order; verify enabled state, expiry, original
Key digest, Key revision, user auth and scope revisions; claim a unique transfer
receipt and compare the complete immutable request on a replay; transfer paid
balance and finite-Key capacity and INSERT the grant in the SAME transaction.
A unique transfer ID is not itself proof of wallet+Key commit. Lost COMMIT ACK
must query the original transfer receipt, never repeat a debit based on absence
from a non-locking SELECT. Epoch/generation allocation also needs a persisted
per-lane high-water fence; changing the current grant in place is forbidden.

`DebitQuotaTx(..., AccountPaid)` is the existing strict nonnegative paid-only
ledger primitive. It can supply the wallet side with a separately classified
allocation reason and stable operation key. **Do not call
`applyLockedTokenQuotaDeltaTx(-allocation)` for the Key transfer**: it increments
`used_quota` and updates access time. Preallocation is not actual consumption.
A new private escrow mutation must change only original `remain_quota`, leave
actual used quota unchanged, record original values in the transfer receipt and
apply cache fencing. Return requires the original transfer and complete receipt
reconciliation, and must never credit a replacement Key after rotation/deletion.

`planBillingLaneV1Allocation` now defines the bounded pure arithmetic and stable
request signature. It neither claims a transfer nor writes any table. It proves
no transaction/lock/commit. This deliberately stops short of an unsafe half
funding primitive: existing auth reads only root remaining capacity, and normal
quota overrides can still ignore outstanding escrow. Schema seals are a safety
barrier, not an implementation of those missing integrations.

## Interface 2: same request owner, atomic lane transition

Proposed model primitive:

```go
ApplyLaneOwnerEventTx(tx, requestID, originalBinding, frozenQuoteDigest, event)
    -> storedOwner, storedGrant, changed, preparedDispatch, error
```

- Reuse ONLY `billing_finalizations.request_id`, never a second request-owner
  table. Reserve claims that primary key first, then the grant. Existing ordinary
  source owns the request forever; there is no lane-to-wallet fallback.
- `model.requestBillingSettlement` is ordinary observe; ordinary final settle
  is `model.settleBillingFinalization`; ordinary release is
  `RequestBillingRefund` / `ApplyBillingRefund`. Keep their source validation
  intact. Lane ownership must branch BEFORE ordinary `Shares()`, source-ledger
  checks, Key delta or wallet locks. Do not simply accept lane source in validate.
- A lane observation persists the immutable original measured actual first;
  only trusted terminal usage plus frozen price is authority. Same actual is
  an acknowledgement; changed amount is a conflict. Unknown retains the hold.
- Lane settle/release updates owner and grant together and enqueues a unique
  durable accounting event. Known settle spends only allocated capacity;
  actual above cap enters review, never a new root debit. Never-dispatched
  refund returns capacity only to that original grant, not root wallet/Key.
- Fresh acknowledged dispatch is one-shot. A stored dispatched row or ambiguous
  COMMIT is never a send permit. Revocation must serialize with this same grant
  lock and stop all relevant grants before the authorization mutation commits.
- Wall-clock expiry alone is not a permanent generation fence. A DB-clock
  rollback must not revive an expired worker: recorded stop/fence and original
  generation authority are required. Current clock checks only reject leases
  that are expired at the observed database time.

## Coordination needed before any runtime enablement

| Owner | Files / concrete entrypoints | Required change, default behavior |
| --- | --- | --- |
| Lane module | private `billing_lane_*_v1`, standalone schema | add exact transfer receipt, common-owner SQL mutation and return/recovery; no route or auto migration |
| Credential/auth | `model/token.go`: `ValidateUserTokenIdentity`, `ValidateUserTokenQuota`, `EffectiveStatus`, `userTokensQuery`, `updateWithGroupConfig`, `updateStatusForOwner`, `SelectUpdate`, `deleteForOwner`, `BatchDeleteTokens`; `middleware/auth.go:TokenAuth` | original active-grant budget visibility; stop/drain barriers for edits, immediate stop for revoke; unenabled users keep ordinary path and no extra cache/db operations |
| Wallet/admin | `AdjustUserQuota`, `OverrideQuotaTx`, `model/user.go:UpdateWithTx/delete/hardDelete` | absolute balance or scope changes cannot ignore escrow; revoke must retain unresolved liabilities; regular accounts unchanged |
| Group config | group namespace rename/apply and permission revision writers | fixed grant scope cannot be silently rebound; follow namespace→user→Key→grant lock order, no unknown-money return |
| Billing service | `BillingSession.reserveDurableLocked`, `captureBillingIdentity`, `terminalReceiptLocked`, `settleDurableWithAccountingLocked`, refund/recovery callers | select owner once, dispatch/unknown tracking, original quote and Key; unsupported request rejected before send, not fallback after reserve |
| Statistics | `ApplyTaskUsageDeltaTx`, projection enqueue/logs, Key and user totals | do not reintroduce synchronous hot-user/channel lock per request or count allocation as spend; durable deduplicated events and read-model acceptance required |
| Release gate | startup/version guard, old gateway and worker drain | prevent old writers from modifying a lane-owned account; no mixed-version or rollback claim before validation |

Next acceptance must include fresh/upgrade seals, original Key cancellation and
rotation race, account/group edit race, unknown/over-cap retention, crash at each
transfer/owner/settlement COMMIT boundary, and all root+grant+per-request sums.
State/counter unit specs are not substitutes. Production remains untouched.
