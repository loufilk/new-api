# Scoped Chat startup provenance: source-only HOLD

Base: `cf3d08cf2d68de9154b3d30cc87b301ad4afb9f4`.
This adds only an uncalled, pure launch-capture/policy-description unit and source
regressions. It does **not** enable reservation, mount an ingress, modify
`main.go`/`model/option.go`, start a worker, certify a capsule or change ordinary
startup. No tests, build, SQL, process launch or network acceptance ran here.

## Original launch, not dotenv or derived defaults

A future separately reviewed coordinator would call
`captureScopedChatLaunchBeforeDotenv(os.LookupEnv)` exactly once **before**
`loadStartupDotenv`. The helper itself does not read the environment or load a
file. It copies the original values/presence bits and retains no mutable lookup.
It reads the existing two reservation variables, once each:

- `BILLING_TEXT_OUTPUT_RESERVATION_LAUNCH`
- `BILLING_TEXT_OUTPUT_RESERVATION_TARGETS`

It freezes the existing role/node/mode/bind/HOST/admin-read/desktop predicates in
the same capture. No new environment flag is introduced. Do not add these
reservation variables to `loadStartupDotenv`'s skip list: unrelated legacy dotenv
behaviour must stay unchanged. An absent, empty or `off` original arm ignores
stale targets; a later dotenv value cannot arm it. An explicit arm with missing
original targets cannot borrow targets from dotenv.

Evaluate only after the current migration-mode/argument checks and existing
plugin CLI/help/version exits. Those checks are not replaced or weakened.
`planFor(false, mode)` and migration remain no-ops even with invalid launch
values or no capture. An explicit serving request requires:

- Existing exact `scoped-text-v1` arm and valid nonempty original target list.
  This first composition restricts that list to `account:chat`. It does not alter
  the shared three-protocol parser or claim Responses/Claude ingress is ready.
- Original explicit `CORE_IM21_MIGRATION_MODE=serve`, plus the actual classified
  mode `serve`; not an unmanaged normal launch or a migrator.
- Original exact `NEWAPI_PROCESS_ROLE=combined`, `NODE_TYPE=master`, rather than
  default/typo values treated as master. Master identity is needed for existing
  recovery duties. The current serving capability descriptor is reused without
  making its descriptive bits into worker switches.
- Original literal `HTTP_BIND_ADDRESS=127.0.0.1`; HOST absent/empty or the same
  literal. Hostnames, wildcard addresses, embedded ports and other bind forms are
  outside this narrow source composition.
- Admin-read ingress absent/off and no nonempty desktop startup proof.

Errors and `%v`/`%+v`/`%#v` descriptions do not echo raw targets, IDs or accidental
secrets. The plan returns aggregate pair count and copied qualification
obligations, not a live configuration closure.

## Valid input is still HOLD, not isolated or ready

A loopback listener does not restrict outbound calls. A `managed serve` string,
container name, test stub, private IP or environment boolean is not capsule
proof. This helper intentionally has **no activation operation or capsule-proof
constructor**. Every valid armed plan remains `HOLD`; there is no ready state.

Before a future startup caller can be approved, an independent executor boundary
must actually enforce no external egress and isolate PG, Redis and mock upstream
in the intended loopback namespace. Its evidence must identify the running
executable, original launch and disposable dependencies, and remain valid for the
process lifetime. No such authority is supplied here. The actual launch must
match the captured settings; mutable environment/readiness observations cannot
substitute for that identity. Existing `InitIM21Databases(serve)` executable,
release-window and schema-receipt checks remain mandatory and cannot be replaced
by this descriptor.

## Future single-load/ownership sequence (not implemented)

1. Capture original launch before dotenv; preserve existing CLI/migration exits.
   Reject malformed explicit intent without resource/producer side effects.
2. Verify independently enforced capsule and actual immutable launch identity.
   Until such proof exists, do not call the scoped configurator or expose an
   armed route. Runtime qualification stays HOLD.
3. If and only if later approved, prepare the existing scoped startup policy and
   call its `bindBeforeResources` **once before resources**, on the startup
   goroutine. Do not move that method behind resources without a separate
   contract review. Retain its post-option callback for step 5.
4. Retain the **same** `applicationRuntime` and its existing startup-failure
   `drainStartupWorkers` handling, ordinary worker group and separately owned
   provider-plugin refresh group. Attach any approved immediate-refund owner to
   this same runtime before its possible producers; never instantiate a second
   runtime and lose already-bound ownership. Keep real managed DB receipts.
5. In the existing option-load slot, use `model.InitOptionMapStrict()` in place
   of `InitOptionMap()`, **not in addition to it**. Seed/load exactly once.
   A strict error aborts before admitting requests or starting later producers;
   it must drain already-admitted startup plugin work before shared-resource
   closure. The strict loader is not transactional all-or-nothing publication,
   and existing earlier master authz initialization can write the disposable DB.
   A startup error therefore does not mean no writes occurred.
6. Only after strict persisted load succeeds, verify actual global reservation
   mode is empty/off. Do not mistake the old conflict-logging callback for a
   rejection of observe/enforce. Then invoke the existing post-option callback,
   once. Revalidate selected plugin/moderation and complete the authenticated
   Chat body/DTO, tariff, sender, unknown-delivery and original-owner settlement
   proofs before any request can forward. A frozen absence-of-enabled-plugins
   observation is not authority to bypass a later required live policy.
7. On failure/shutdown, retain existing HTTP and scheduled-worker drain, separate
   plugin-refresh admission/join, original-owner immediate-refund drain and only
   then safe shared-resource closure. Unjoined work must keep pools open; a
   diagnostic writer observation is not resource-close permission.

The peer route source is separately default-off and selected-fail-closed. This
unit neither calls it nor changes its private fixture gate. The peer pre-estimate
handoff, optional refund owner and strict option sibling are not activated here.

## Added source regressions, not executed

Pure map fixtures cover original pair reads exactly once, mutation after capture,
dotenv-like later arm/target injection, absent/off stale inputs, CLI/migration
exemption, missing capture, exact combined master/managed mode, loopback/HOST and
conflicting ingress/desktop rejection, Chat-only scope, sanitized errors, copied
obligations and the fact that even valid input remains HOLD. They do not call
real environment readers, config loaders, resource clients or startup code.
Runtime/PG/Redis/refund/HTTP acceptance and the real capsule proof are unrun and
must not be inferred from these source fixtures.
