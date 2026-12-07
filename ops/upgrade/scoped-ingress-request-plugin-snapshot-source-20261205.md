# Scoped ingress request-plugin snapshot: private source seam

Base: `941d9bce14bac3d709c59863814914a738b12177`. The scope-file preimage is
identical to the original `8bec0d657b1bced8db1c3727bee1c96cbbb24ae3` assignment.

This is not activation or production acceptance. No router, startup, existing
caller, request-plugin runtime, wallet, sender, settings publication or price
code is changed. No tests, builds, application, SQL or load runs were executed
for this source-only patch. The prospective ingress pin and the new plugin gate
remain uncalled by runtime code.

## Frozen decision

`PinTextOutputReservationIngress` samples mode, immutable parsed target pointer
and **whether any configured request-plugin instance is enabled** in the same
`config.Snapshot` callback. The plugin slice exists only during this callback;
only the boolean is retained, plus a private known-state bit. Names, IDs, groups,
models, raw configuration and loaded hook implementations are not retained or
logged. No hook is resolved or run.

The same `GlobalConfig` read lock covers the callback. `Update` and `LoadFromDB`
hold its write lock through final field publication (`reflect.Set`); the
request-plugin decoder's own lock alone does not establish that guarantee.
The callback does not take the manager lock again. This proves ordering against
those manager-mediated publication paths, **not arbitrary future writers or
direct mutation of the shared instance list**. The target configuration remains
startup-only and immutable after publication; this patch does not add dynamic
cross-field transactions.

Every enabled instance rejects a selected scoped request, even if unloaded,
unresolved, channel-only, apparently assigned to another model/group, or covered
by plugin scope. Neither optionality nor matching predicts a safe hook. This
must not become a way to bypass moderation or any other configured plugin.

Disabled-only or empty instances produce known negative-plan evidence in the
existing decision, tied to the exact registered protocol/route, authenticated
owner and Key, and original logical request lineage. Repeated pin/read calls
reuse it. Derived cancellation contexts retain that lineage. Missing, wrong
typed, unknown, cross-request, wrong-owner/Key and lost-lineage evidence rejects.
Known nonselected/global-legacy requests return false from the new gate and
still require their ordinary plugin processing.

## Configuration changes and future wiring

This is a **per-request configuration snapshot**, not a current-policy check or
immediate revocation mechanism. Enabling a plugin after a known-negative pin
does not rewrite that request; a new request sees the new enabled instance and
is rejected from scoped selection. Likewise, disabling a plugin cannot reopen
an already rejected request. Mode and targets follow the same pinned policy.

`PinnedTextOutputReservationRequestPluginGate(c, format, ownerID, keyID)` must be
checked on the actual pinned logical request immediately before any future
prehook/plan use. Its boolean is not a portable permission or a reusable permit.
Future wiring must carry the very same negative plan through all stages, not
construct a second live plan from then-current settings. A missing/corrupt pin
is a refusal, not a reason to retry through a different billing/plugin owner.
This patch provides that source check only; it does not install a neutral plan
in the actual plugin runtime and does not authorize skipping an enabled plugin.

No inference is made about media probes, fetchers, channel/adaptor code, remote
tools, vendor execution or other billable sends. Those remain separate coverage
and capability gates. This change does not enable the pilot or certify it for
production, and cannot by itself close a time-of-check/time-of-use boundary in
callers that are not yet wired.

## Added, not executed regressions

`service/text_output_reservation_plugin_snapshot_test.go` adds synthetic option
fixtures for all three exact native routes; enabled/unresolved/global/group/
channel/scope instances; empty/disabled lists; changing settings after pinning;
fresh requests; legacy nonselection and global-mode precedence; missing/typed
corruption; owner/Key/protocol mismatch; derived and replaced context lineage;
and copying a decision into a separate same-owner/same-Key request. Fixtures
restore process-global settings and are deliberately not parallel.

These are source additions only. Passing tests, race freedom, build success,
live hook behavior and performance have **not** been claimed.
