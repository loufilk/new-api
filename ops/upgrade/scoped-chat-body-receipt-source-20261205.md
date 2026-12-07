# Scoped Chat body-to-DTO receipt (source only)

Baseline: `60518e3db2eeb7b6a559283174734dfb0825ecae`.

This uncalled service seam proves a **bounded body/DTO correspondence**, not a
successful admission. The route guard is still default off and hard-refuses
its selected path. Normal billing, routing and moderation remain unchanged.

## Capture and verification contract

- A trusted future selected ingress must capture immediately after
  `common.GetBodyStorageLimit` installs the original decoded body, before any
  body rewrite, plugin work, side effect or fallback. No caller-supplied bytes,
  digest, model, cap or validation result is accepted. Capture does not read the
  live request stream or create storage. The immutable pin proves scope and
  identity, not when other middleware populated the shared storage.
- Both ends require the already positive exact POST Chat/OpenAI pin, genuine
  authenticated owner and original Key, same Gin request and request-context
  lineage. Detached, canceled, missing, wrong-identity, wrong-route, non-JSON
  and unselected requests refuse. Neither end re-Pins or reads live policy.
- Capture and verification use a cache-only type check requiring the exact
  native nonnil memory or disk implementation before any storage method. A
  wrapper or typed nil fails before `Size` or `NewReader`, even when it claims
  the `BodyStorage` interface. The bounded independent reader must return the
  exact stored count, and the one-MiB raw grammar (including decoded duplicate
  keys) must pass. Type recognition does not attest when or by whom the native
  object was installed. Ordinary shared body APIs and callers are unchanged.
- The receipt stores a private SHA-256 of the exact decoded bytes, size, exact
  storage identity, format, interpreted original model name, cap value and cap
  field, and stream semantics. It contains no new whole-body copy. Do not log,
  serialize or retain a receipt beyond the request. The public handle carries
  only a pointer to private state, so standard fmt diagnostics that skip custom
  formatting do not traverse private fields. Direct String/GoString and valid
  fmt calls use a fixed redacted label. Bad-verb and pointer diagnostics can
  still show types or addresses; this is not a guarantee for deliberate
  reflective dumps or unsafe inspection. The host keeps ownership of storage
  and its lifecycle; inspection only closes its independent reader.
- Before estimation, verification requires the actual RelayInfo owner, Key,
  format/mode, original model, stream flag and actual concrete parsed Chat DTO.
  It rereads the same cached object using a bounded cursor and verifies exact
  byte digest and size, then re-decodes those raw bytes into closed standard
  primitives. No custom DTO/content method, media path, Body seek, estimator,
  pricing, network request or wallet operation is used. Explicitly constructing
  the expected DTO from that primitive projection lets deep equality check
  every field, including hidden parsed media caches, without remarshal loss.
- Verification is a synchronous pre-effect observation, not a frozen DTO or
  transport guard. Callers must not modify storage or DTO concurrently or later
  treat a mutated object, fallback, retry, or raw passthrough as authorized.

## Still required before connecting it

Trusted earliest capture/caller ordering and stale/missing arm-proof refusal;
qualified immutable plugin plan plus existing moderation; selected native
sender/channel/attempt and final-wire proof; compatible pricing and original
owner/Key hold; no unsafe retry; cancellation/unknown-send/settlement evidence.
A successful body/DTO check alone permits none of these operations.

## Evidence

Source regressions exercise the actual reusable memory and disk decode seams,
cursor preservation, context lineage, owner/Key/receipt loss, typed nils and
method-bearing wrappers, exact-storage replacement with equal bytes, native
same-object digest change, size bound, direct and invalid-verb format redaction, escaped duplicate
keys, cap mutation, media cache, changed message and arbitrary-method content.
They are not a route, PG/Redis, upstream or end-to-end test result. Only existing
`gofmt`, Git diff/source checks and private archival were used. No tests, build,
SQL, live request, deployment, or push was executed.
