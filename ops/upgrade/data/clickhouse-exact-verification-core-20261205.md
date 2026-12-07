# Explicit-cohort projection verification (source only)

Base: `60518e3db2eeb7b6a559283174734dfb0825ecae`. This is an in-memory acceptance comparison
**component**, not an acceptance result, database client, CLI,
scheduled verifier, migration or feature activation. It does not call the
existing exporter, write an ACK, touch wallets, alter any views, or query either
store. No test, build, database process, query or production action ran here.

## Scope and evidence contract

1. Decide a nonempty sample of **1–128 distinct explicit request IDs** and pin
   its expected approved sink ID, namespace and destination digest separately
   from the observations. `NewVerifyCohort` validates known identifier grammars,
   sorts and copies the IDs; no prefix, wildcard or implicit default sample.
   The existing destination digest means SHA-256 over the validated sink URL,
   database, table and namespace array, not an event hash or ACK.
2. A future independently authorized PG adapter reads only the existing
   committed immutable events for that sample and checks the persisted sink
   registration against its actual approved bound namespace/destination. It
   validates each private PG source hash and original row (`TokenID` remains
   inside PG custody), then constructs the same `Event` tuple as the exporter
   and seals its **public wire** hash. It neither reads gateway access logs nor
   fills missing rows from delivery/ACK state. Exactly one original row per ID
   is required; duplicates in authority would be a contract violation.
3. A separately authorized CH reader proves its actual approved destination
   and queries the **raw**, append-only table for the same namespace and sample.
   It retains all observed tuples, including exact replays and conflicts, with
   bounded deadlines/bytes and complete termination. It must not rely on the
   canonical view, an aggregate, `any()`, an ACK, or a silent `LIMIT` prefix.
   The core caps raw rows at 4,096. A reader must detect overflow/truncation
   without silently dropping any row, e.g. by consuming through a bounded
   overflow sentinel. Too much evidence is inconclusive, not a successful check.
   No coercions, defaulted fields or unchecked narrowing of decoded data.

The two future read-only ports are interfaces only, not concrete clients. Each
read supplies its **independently observed** sink/destination/namespace and the
actual explicit selection, and an exhaustive-read observation. Do not blindly
stamp both responses with the requested binding, synthesize an exhaustion bit,
or strip unexpected observations to obtain a pass. Wrong scope, missing binding,
unknown/unqualified state, malformed data, truncation, extra or missing IDs all
fail. A caller-provided `VerifyReadExhausted` value and equality of the inputs
are not actual proof of authenticated readers, database identity or result
completeness. This pure core trusts only future independently qualified adapter
provenance; it cannot authenticate a forged receipt or prove a cross-store
snapshot. If an adapter cannot prove a bound exhaustive read, mark its result
unqualified, not exhausted. Actual positive reader integration still has to run
under separately approved, read-only identities and isolation.

## Exact comparison

`VerifySample` recalculates the existing `Event.Seal()` wire payload hash on
both value copies, then compares all the fields. `(namespace, request_id)` is
the key; the compared body is `(user_id, source, actual_quota, settled_at,
version, payload_hash)`. A stale/copied hash or a single isolated corrupt row
fails even without a second variant. Only an identical CH tuple folds into an
explicit replay count; a newly valid hash for a changed tuple is still a
conflict. Zero samples, a missing source or destination side, and partial
results never count. Errors have fixed text and successful reports contain only
`ComparedIDs` and `IdenticalCHReplays`; do not serialize the inputs or retain raw
IDs/tuples, hashes, DSNs, credentials or underlying errors in public logs.

The result describes only those supplied rows for the explicit cohort. It does
not establish no missing events outside the sample, total coverage, a complete
billing ledger, a synchronized point in time, export lag, unrelated historical
reports, or production readiness; it cannot be used as a recovery trigger or
permission to alter authoritative accounting. Actual source/destination reads,
conflict visibility, permissions, durability and end-to-end recovery remain
separate acceptance gates. Pure synthetic regression source is included but
was not run.
