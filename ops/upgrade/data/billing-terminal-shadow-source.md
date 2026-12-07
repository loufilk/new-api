# Terminal-owner shadow source (private, dormant, not an archive migration)

This is a bounded, **memory-only** exact-copy seam. It has no callers in the
runtime, no database access, no worker, no schema change, and no deletion or
financial authority. It does not replace `billing_finalizations`, the original
request-ID uniqueness constraint, recovery or the ledger. All original rows
remain authoritative. It is not an implementation of production hot/cold storage.

`NewBillingTerminalShadowSnapshot` accepts an already complete frozen synthetic
slice of the actual owner type. It deliberately does not use a JSON DTO:
`TokenFingerprint` and `SettlementRecovery` have `json:"-"` and must still be
preserved. All exported scalar fields are copied and canonically framed with
schema/type identity and length prefixes before hashing. A future pointer, map,
slice, floating-point, embedded or unexported field fails closed. Nil input is
unknown, not an empty snapshot. Callers must not mutate input concurrently while
it is being copied; source mutation after construction does not alter the copy.

Limits are 4,096 rows, 128 rows/page, 64 KiB scalar payload/owner and 8 MiB total
scalar payload. Struct/hash metadata adds bounded overhead. Strings are detached
from caller backing buffers. Inputs must already be unique and bytewise sorted
by `RequestID`; no silent sort or deduplication can conceal an extraction error.
A future database adapter must explicitly use equivalent collation and obtain a
complete transactionally consistent source. Neither that adapter nor a durable
shadow destination is present here.

Every source ID, including nonterminal/unknown states, participates in the frozen
manifest and traversal hash. Only exact `settled` and `refunded` rows are copied
into pages as **candidates**, never as archive-eligible records. An all-nonterminal
page advances the cursor and is not end of scan. `VerifyPage` checks exact field
values as well as hashes/counts. `VerifyTraversal` requires contiguous full
coverage from offset zero, detecting omitted, repeated or reordered pages.

For a restart, persist only the opaque `Cursor` through a future approved
checkpoint mechanism, reconstruct the **same** complete snapshot, then resume.
The cursor contains only hashes and an offset; it is not an authorization token.
Any changed field anywhere in the reconstructed source, even behind the prior
cursor, invalidates the checkpoint. A suffix resumed from a cursor is not proof
that earlier pages were retained. There is no durable checkpoint implementation
or crash-recovery guarantee in this source seam.

Raw owner values are inaccessible through the public API. Snapshot/page JSON
serialization returns a fixed error; ordinary Go formatting, including `%#v`, is
redacted. Do not add logging or export of these private values or hash them into
public telemetry. The source does not load real customer records.

## Authored checks, not run

The stdlib-only package regression covers frozen/reconstructed snapshots,
nonterminal-only pages, typed nil versus explicit empty input, invalid/duplicate
IDs, repeated/skipped/reordered pages, tampered copies/counters/cursors, bounded
payloads, unsupported field types and formatting/serialization redaction. A
source-AST fixture reads the actual `BillingFinalization` declaration and requires
every scalar field to affect the manifest without importing the model package or
running its database `TestMain`. These are source fixtures only: no test, build,
SQL, service, benchmark or migration was executed for this commit.

After the owner's integration-before-test hold is lifted, the targeted pure
package command is `go test ./internal/billingshadow`. It is not PostgreSQL
acceptance. Any future actual database extraction, durable copy, resumption,
ledger/dependency eligibility and physical data movement require a separately
reviewed integration and production-matching isolated PostgreSQL validation.
