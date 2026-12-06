# Typed money operation identity, source-only V2 candidate

`internal/moneyidentity` distinguishes the origin of a root wallet header or an
independent Key movement. This is a private design seam, not a migration, a
production reader or writer, a release gate, or authority to change funds. The
new regressions are source only and have not been run.

| Scope | Responsible future source | Relation |
| --- | --- | --- |
| Ordinary request | The original globally unique stored financial owner, not a header or client field | Exact user, original request ID, frozen funding kind, canonical phase and durable step sequence, and either the exact original Key or a positively known no-Key owner. Subscription identity includes the positive original subscription and period; the Key movement is not a wallet credit/debit. |
| Unrelated business | The durable record for that business event with independently assigned immutable event identity | Payment and chain recharge, grants, reward/referral/agent events, check-in, redemption, bonus expiry/revocation, subscription purchase, invoice fee/reversal, or an audited administrator change. The event identity must be unique in its declared source namespace, including when several event subtypes are grouped. A Key adjustment additionally requires the original Key identity and cannot classify a wallet operation. |
| Paid lane | The exact retained original grant/control and immutable original funding-transfer receipt | Original user, original Key, grant ID, epoch, holder generation, original funding-transfer ID, and fund versus close purpose. The Key binding covers numeric ID, original revision, original owner, and nonzero stored identity digest. Valid original Key status, finite capacity and closed ownership must be proven by a future authority. |

The tagged relationship covers a wallet operation header even when no details
were written. It does not synthesize a wallet operation for a Key-only event or
for a spent grant's zero remainder. A zero-remainder close will need its own
terminal closure receipt, not a fabricated ledger credit. Value equality here
is a comparison primitive, not the uniqueness enforcement of economic actions:
a future writer must bind the entire identity immutably to its own transaction,
reject a mismatching replay, and enforce uniqueness on the independently chosen
original scope identity (request phase/step, durable business source/event, or
original grant purpose). A retry must reuse its persisted step and original
identity rather than guessing from a request ID, idempotency prefix, or delta.

Typed business events, including a legitimate recharge on the same account, are
not attributed to a lane even if IDs happen to have the same spelling. A future
close would serialize with concurrent authorized root mutations, read current
balances under lock, and return only the original remaining escrow to the proper
source. This package neither calculates the remainder nor locks or changes any
balance. It accepts no prior label-only operation as proof: unclassified old
operations, absent source, conflicting owners or missing prior Key identity
remain non-attributable. Keep legacy escrow and its original liability visible
as pending review; never clear it, create a compensating credit, or credit a
replacement Key because missing evidence could not be read.

Future wallet and Key mutation APIs, their legacy retries and detached workers,
business credit/debit sources, and deferrable checks must either populate the
same transactional contract or be excluded from the fenced generation. In
particular nothing here proves old writers disconnected or blocked, ties the
numeric ledger or movement ID to an existing database row, makes associative
values tamper-evident, establishes the complete history, or implements durable
migration, fund, rebate, settlement, or lane closure. The digest is not a Key
and must not be logged or returned as a payload. No external serialization or
on-disk schema is defined by this package.
