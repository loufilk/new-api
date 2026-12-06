# Bounded ClickHouse raw readback shape (source-only HOLD)

Base `882f1e084ae1a2ca1c030748d8fa6ed0e196071c`.
This isolated source unit compiles a fixed readback query and parses a bounded
capture. It does not implement `VerifyCHReadPort`, create or use a transport,
accept credentials, query a service, set an environment option, alter exporter
behaviour, or attest that a real role is read-only. Not a CLI or rollout gate.

## Exact query intent, no connector or credentials

- The plan's source is the existing immutable `VerifyCohort` pinned to 1–128
  explicit distinct request IDs, namespace, approved sink ID and destination
  digest. The existing `CanonicalClickHouseTarget` checks the separately
  supplied endpoint policy and database/table/namespace grammar and computes
  the identical destination digest to the writer. Digest equality is an
  input-binding check, not evidence about the current database, permissions or
  actual raw table. The plan cannot echo that pin as an observed read.
- Database and table are quoted only after the canonical identifier validator.
  Namespace and every ID have separate ClickHouse typed `String` parameters;
  no caller SQL, expression, aggregate, sort, arbitrary output format, `FINAL`,
  `DISTINCT`, deduplication or limit is accepted. The query reads the
  eight existing projection wire columns directly. Future deployment must
  independently verify the target object is the expected raw append-only table
  and not a view, profile rewrite or intermediary with filtered results.
- The query reads at most 4,097 raw rows: the 4,097th is an overflow sentinel,
  never counted as an exact sample. The request description binds fixed read,
  execution and result budgets with `throw` rather than `break`; a server error
  or a shortened result cannot be reported as a completed sample. It also
  describes a read-only request, synchronous output and no query cache, not
  permission to log in. Any unsupported/rejected setting keeps real readback
  unqualified until a version-pinned acceptance run verifies that shape.
- Scope and timeout are explicit, with no ambient config, DSN or writer
  fallback. Nonempty existing `Config` credentials are rejected outright. A
  future authorized sender must have separately supplied, narrow read-only
  credentials, a bounded end-to-end context at or below the planned timeout
  (max 10 seconds), authenticated direct transport, no redirects/default proxy,
  no unsafe HTTP fallback, and control of endpoint/audit logging. Treat request
  IDs and parameters as sensitive on both client and server. Do not log the
  request URL, parameters, query ID, raw body, underlying errors or credentials.

## Frame checking, not trusted observation

The capture records status, every relevant response header value and the
complete bounded response body. A future sender must enforce the 2 MiB body
bound **before** reading/allocating it, capture read/close and framing failures,
reject unsafe encoding, and use a fresh per-request correlation nonce. The
parser requires one exact-length matching query ID and one nonempty JSON
content type no longer than 256 bytes before MIME parsing. It rejects duplicate
or oversized header values, encodings other than bounded `identity`, and any
exception header without parsing its payload. A generic proxy 200 is not
evidence. A complete
`FORMAT JSON` document is required, including ordered column metadata, array and
final row count, no exception/trailing document text or duplicated/unknown
object key. If the pre-limit lower bound is present it must agree. A mismatch,
overflow, invalid body, or elapsed observer budget produces no rows.

The parser checks the public wire hash and exactly decodes the declared numeric
fields as decimal integers, with no null, float or unchecked width conversion.
The selected namespace and request IDs must match on **every** row. No completed
row is silently trimmed or deduplicated; exact repeats and distinct individually
valid same-ID variants survive to comparison. Any stale hash, malformed value or
extra row rejects the entire capture, not just the offending portion. Rows
outside the captured sample cannot be inferred.

Even a syntactically valid response returns an opaque **unqualified** capture,
not a `VerifyCHRead`. There is no API to unwrap the payload or convert that
capture into a verification receipt. The plan, frame and parsed rows sit one
pointer deeper than their outer handles, with safe direct formatting; malformed
format verbs may show a type or address, not the evidence. Never unwrap for
logs, serialization or reflective inspection. Query IDs and the response format
do not authenticate the source, prove permission,
table identity or that an intermediary returned the complete result. A future
independently authorized adapter must prove the actual narrow credential,
namespace/raw-table binding and exhausted read with its exact server/version
and transport. Do not instantiate an INSERT sink/client for this purpose, copy
an expected cohort into a receipt, grant broad Redis/DB credentials, select
from a canonical view or mark a transport capture exhausted yourself. Until
that work and isolated real CH acceptance pass, the live reader is **HOLD**.

Format and transport references: [ClickHouse JSON format](https://clickhouse.com/docs/reference/formats/JSON/JSON)
and [ClickHouse HTTP interface](https://clickhouse.com/docs/concepts/features/connect-to-clickhouse/protocols/http).
These document the protocol, not proof for the configured server or scope.

## Verification status

Added source-only synthetic tests for fixed SQL/typed parameters, target/secret
refusal, correlation, exact decoding and unequal same-ID variants, no proof
promotion, partial/malformed/oversize/cross-cohort results, finite observer budget, and
redaction of both value and pointer handles even for bad formatting verbs. The tests create no cluster, request or client. No test,
build, service, database query or endpoint call, production action or push was
performed for this patch. Existing exporter, delivery ACK, comparator and PG
wire-source helper are unchanged.
