# Original paid-funding identity derivation, source-only V2

## Narrow boundary

`model/billing_lane_funding_identity_v2.go` is a private, callerless offline
consistency check. It converts supplied **original persisted V1** paid-funding
records into `moneyidentity.WalletAssociation` with purpose `FundLane`. There is
no database reader or writer, migration, runtime connection, authorization,
transaction, dispatch or money transition in this change. No V1 file changes.

Its inputs must eventually come from one trustworthy committed source:

1. The original grant, including its frozen user, finite Key, Key revision,
   fingerprint, epoch and holder generation.
2. That grant's original `funding_transfer_id` FK, independently read from the
   persisted grant. Do not fill a missing FK from the transfer's ID.
3. The original immutable transfer receipt and its unique `ledger_operation_id`.
4. That exact wallet operation **header** and exactly one original paid detail.

The sealed `lane-v1/05-sealed-funding.sql` expresses the grant/transfer composite
FK, unique `(lane_id, funding_epoch)`, unique operation FK, immutable transfer,
and immutable grant funding link. This helper neither installs nor verifies
those constraints. The funding signature is the existing deterministic hash,
**not a MAC or evidence of authenticity**. Exact labels alone are insufficient:
all original bindings, signatures, operation identity, amounts and detail
cross-references must agree.

The same existing predicates as the funding section of
`model/billing_lane_used_inventory_v1.go` are reused, without that assessor's
used/stopped activity requirements. Original attribution remains the same for a
valid open, stopped or drained grant. It does not require or authorize the
current control epoch, a live lease, current Key or current available balance.
A later control generation must not rewrite an old funding association.

## Deliberate non-claims

- Supplied coherent records can be fabricated. Acceptance proves only local
  consistency, not committed provenance, uniqueness against unseen records,
  complete inventory, writer exclusion or COMMIT acknowledgement.
- No live reservation, send, return, refund, settlement or grant close becomes
  available. The current V1 seals and unused-only return rules are untouched.
- This positive-amount funding operation requires **exactly one** paid detail.
  Missing/duplicate details fail. It does not classify generic empty wallet
  headers or prove the absence of other money movements.
- Original Key identity is retained within the wallet scope. V1 has no
  independent numeric Key movement receipt, so this helper must not invent a
  `KeyMovementID` or emit a `KeyAssociation`.
- User authorization revisions are checked against the receipt by full V1
  binding equality. The compact V2 scope is not an authorization capability.
- Do not log or expose evidence, fingerprints or associations. No public error
  contains IDs or supplied content; failures use `ErrUnattributable`.

## Source regression cases and validation status

New source tests cover unchanged original association after stop/drain/renewal,
input immutability, omitted/mismatched records, cross-user/Key/revision/epoch/
generation, wrong funding, malformed/zero fingerprint, invalid wallet/Key
bounds and conservation, operation-header/detail mismatches, zero/duplicate
rows, and same-ID unrelated recharge. A deliberately synthetic coherent sample
makes the lack of provenance authority explicit.

Only formatting and Git static checks are permitted at this source stage.
Tests, builds, PostgreSQL/Redis fixtures, migrations, application services and
runtime acceptance have **not run**. Do not describe these source cases as
passed. After the entire source plan is integrated and saved to the designated
development branch, the coordinator must run the authorized focused validation.
