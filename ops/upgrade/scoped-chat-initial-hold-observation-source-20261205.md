# Scoped Chat initial hold acknowledgement (source only)

Baseline: `882f1e084ae1a2ca1c030748d8fa6ed0e196071c`.

An existing transaction returns an acknowledged initial result or a replay of
an already-held owner. Its data layer retains the distinction, but normal
billing previously did not retain it in the session after the call returned.
The new private observation records only the following cases, for already
positive-pinned ordinary HTTP Chat with an enforced, positive initial source
and Key hold, and a finite-Key flag **at the authenticated RelayInfo snapshot**.
The flag and acknowledged hold are not proof of current locked Key state or
revision. Existing-hold replay can return without reading the Key again. This
observation does not enable any route or pricing policy.

- Only after `ReserveBillingFinalization` returns no error, its existing result
  is applied, and `applyHeldReceipt` publishes the original local row, the
  unpublished normal `BillingSession` may associate the classification and
  the receipt reference with the existing request lineage. The optional
  ingress context is supplied only by normal `preConsume` and not retained.
- `Applied && FreshInitialPrepared` is a fresh writer **acknowledgement**.
  Neither flag is an independent commit witness: in particular a transaction
  nested in an outer transaction need not have a durable outer commit. A
  non-nil error never reaches the observer even if preparation had succeeded.
- Both flags false with the published successful result is an acknowledged
  replay of the existing hold. A mixed pair, invalid binding, or missing
  observation is unavailable. Recovery/readback and subsequent reserve
  calls do not rewrite the original classification or create new evidence.
- Lookup is intentionally uncalled, read-only, and uses the original session
  mutex. It requires the exact same RelayInfo/session and paired pin lineage;
  the original published receipt (pointer, matched original user/request/Key
  fingerprint/source and exact positive full source/Key target); and no
  in-process uncertainty, settlement intent, refund, task/unknown ownership, or
  supersession by a different receipt. Both observation and lookup require the
  ordinary server-generated RequestId middleware values in Gin and the request
  context, equal to actual RelayInfo and original captured/held ID. They do not
  infer an ID from the lineage alone or the client header. Either trusted Key
  diagnostic marker (including malformed presence) excludes the diagnostic
  engine even at the same registered path, without invoking its callback.
  No stored or returned Key plaintext, log, replacement identity, new query,
  or recovery inference is introduced.
- The observed receipt is local state, not authoritative current database
  state. Another process or a nested persistence boundary may change external
  outcomes; the method never looks those up. Repeated reads do not consume
  the fact, and unknown or sticky existing state cannot become fresh merely
  because an amount matches. A simultaneous fresh acknowledgement does not
  prove exactly one upstream call, nor grant even a first dispatch.

Existing wallet/subscription policy, ordinary reservation results, retry
behavior, recovery, and initial failed-ACK refund logic are unchanged. Realtime,
Midjourney, retry, and legacy routes do not issue new evidence. There is no
sender, body/tariff authorization, retry permission, or activation. A future
adapter must bind the original byte/DTO proof, frozen tariff and current
server-authorized channel, group, Key generation/attempt, and separate one-use
dispatch authority. It must not use the acknowledgement as a substitute.

The new regressions exercise category and fail-closed structure in synthetic
local fixtures. No real database transaction, outer-transaction isolation,
duplicate dispatch, or uncertain COMMIT was run. Only gofmt, Git source/diff
checks and private archival were executed; no tests, build, runtime, SQL,
production action or push.
