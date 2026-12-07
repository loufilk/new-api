# Expected PG projection rows: offline source preparation only

This source unit validates a supplied explicit cohort of 1–128 distinct original
request IDs. It neither opens PostgreSQL/ClickHouse nor creates a CLI, worker,
role, DDL, reader port, ACK path, delivery worker, or startup hook. No test,
build, SQL, migration or service has run for this source change.

## Destination identity and provenance boundary

`billingprojection.CanonicalClickHouseTarget` shares the exact existing Sink
destination validator. It uses the same existing standard-JSON tuple framing and
SHA-256 of `(URL.String(), database, table, namespace)`; endpoint translation,
trailing slash, port and hostname spelling are not normalized differently.
Existing URL-userinfo, hostname allow-list, HTTPS, literal-loopback test opt-in,
identifier and Sink timeout rules remain unchanged. The pure API does not
instantiate the HTTP transport or inspect process environment. Credentials and
transport settings are not in the digest, and the opaque target retains neither
the endpoint nor a credential. Runtime Sink transport and exporter are unchanged.

The PG registration row retains only `sink_id` and `destination_hash`. It has no
standalone namespace or destination-type column, so do not infer a namespace from
an arbitrary digest or compare a caller-supplied free namespace/hash pair. The
candidate requires an independently derived typed ClickHouse target and a
separately supplied observation of the existing sink row. Both sink ID and
hash must match. A valid target or matching row does **not** authenticate the
endpoint, prove operator authorization, establish the PG database, or attest
that supplied observations came from PostgreSQL; coherent synthetic values can
pass. No code binds or changes a registration.

## Expected rows and privacy

The exact supplied set must contain one valid original event per ID, with no
missing, unexpected, duplicate or differently valued repeat. The source event
validator recomputes the existing PG digest and enforces the existing numeric
quota bound; supplying a malformed field with a fresh private hash is not enough.
Validated rows are copied to the existing ClickHouse wire tuple and sealed with
the existing wire hash. The numeric Key ID, PG-private payload hash and delivery
metadata are not wire fields. Keep all candidate identifiers, analytical values,
endpoint details and digests out of logs and external replies. The model returns
only a local candidate with redacted diagnostic forms, never an exhausted read,
whole-history proof or financial authorization, and has no runtime callers.

## What a separately authorized real reader must still prove

Use an independently configured least-privilege PG verifier role and trusted
handle, not the gateway `model.DB`, exporter writer connection, or fallback DSN.
Qualify that handle's database/role/grants and exact source tables before use.
Select the bound sink row and the explicitly parameterized request IDs under a
short read-only repeatable-read transaction. Enforce the same selection limit
before SQL, verify source and query exhaustion with no partial/truncated result,
close the transaction before any analytical read, and report failure/uncertainty
without a positive result. Another independently authorized adapter must read
the CH raw destination under its own pin and complete bounds. Never infer a
cross-store transaction, delivery ACK, or full ledger reconciliation from a
bounded comparison. Snapshot privilege, concrete readers and wiring remain
HOLD and require separate review.

Source fixtures check old target digest bytes and refusals, independent target
and stored-sink mismatch, all key/digest projection boundaries, omitted and
colliding rows, mutable input detachment, redacted formatting, and rejection of
invalid quota or PG-private hash. These are fixtures, not executed acceptance.
