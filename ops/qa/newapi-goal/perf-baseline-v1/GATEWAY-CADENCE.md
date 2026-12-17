# Native Chat hop witness (one isolated offer)

Opt-in fixture adapter, **not a launcher**, not wired into campaign.py. No URL,
live account, key or provider option. Do not run this against an existing site.
Its only route is one POST /v1/chat/completions into the owner's disposable
gateway at 127.0.0.1:56563; that gateway submits to the paired synthetic
source at 127.0.0.1:56564. No model calls outside the fixture. No retries.
One mode per fresh fixture: clean, tail, error, absent. Never combine those
controls with a measured campaign or inherit their data for a benchmark.

## Required independent owner

Use Python 3.11+ with aiohttp. An independently reviewed supervisor must
perform the following steps; the adapter does not set up a fixture or confer
authority to run one. The current baseline runner is **not** this supervisor.

1. Pin the clean, pushed and read-back full revision, immutable script and
   runtime bytes (including aiohttp and dependencies) **before importing**.
   Validate Go build provenance as in campaign.py: Go 1.27.5 linux/amd64,
   same clean revision, gateway api_only and seed core_upgrade_qa. Use an
   isolated import path for this directory. Check actual loaded paths.
2. Create a fresh private Linux network namespace with only loopback up,
   no external routes, no inherited network sockets, proxies, live secrets or
   other workloads. Record the parent and child network namespace inodes.
   Run unprivileged with zero capabilities and NoNewPrivs. Exclusively own
   the baseline fixture lock and verify the fixed ports are vacant. Observe
   the same disk/FD/durability/process gates as campaign.py. In the namespace
   own fresh direct PostgreSQL 18.6, Redis 8.8.0 and combined speed_first
   gateway children; migrate and seed as in the baseline. Use only synthetic
   test accounts and a single enabled type-1 channel 5501 with the seed's
   dummy upstream key. No aliases, header overrides, conversion or plugins.
   Require the exact synthetic ability, no other channel, an empty queue
   and zero prior receipts. Never start a second mock or the normal load.
3. Generate admission_bytes as UTF-8 JSON from the supervisor's measurements,
   not constants. The exact keys and value constraints are in admit(). Retain
   underlying readbacks and process evidence separately. PostgreSQL fields:
   version number, fsync, synchronous_commit, full_page_writes. Redis fields:
   version, appendonly, appendfsync. Queue: XLEN, XPENDING count, DLQ length.
   Use exact seed-generated fixture.private.json bytes as fixture_bytes.
   Do not print, commit or share that file, credentials or application logs.
4. Freeze plan bytes and store the independent SHA-256 outside the run before
   offering. See profile() for the exact keys. Use coreqa-chat-hop-v1, one
   fresh coreqa:<12 random lowercase hex>:hot:long:0 identifier, one mode,
   full revision and offer_us on the same monotonic clock (e.g. now()+5000000,
   after the fixture is ready). Bind outer_ns, inner_ns and direct child
   pids keyed by postgres, redis, gateway. All pins are SHA-256 of the real
   bytes: producer, receiver and recorder (cadence_gateway.py), cadence (cadence.py),
   supervisor (Python main file), python (interpreter), seed, postgres, redis,
   gateway (executables), fixture and admission. Preflight files and pins
   must be from an independent trusted source. Self-supplied digests cannot
   prove authenticity, runtime isolation, binary provenance or database state.

## Call contract and review

Use a fresh absolute physical path in an owned private 0700 directory
outside the checkout. Do not reuse a run path. The supervisor calls the following coroutine once under a finite outer deadline,
passing its live subprocess.Popen handles by role, not detached process IDs:

    close_pin = await capture(raw, external_pin, fixture_bytes, admission_bytes,
                              children, seed_path, directory)

Externally seal the returned close_pin before inspecting results. Preserve
the plan, start, close and both trace files even on failures. A cancelled call
propagates cancellation; no close pin is returned. After a recorded start,
the adapter attempts to save cancelled.json, both partial traces and an
invalid close record. Missing or partial files still invalidate the run;
retain them privately, and externally seal any diagnostic evidence separately.
Do not derive a validation pin from the run files. Invoke check(directory, external_pin, close_pin) offline
with the same approved script bytes. An exception, missing seal, late start,
incomplete exchange, lost offer, changed role or unexpected output invalidates
the observation. No replacement attempt. Always stop only owned processes.
Verify all observations against the original plan and owner evidence. Run
test_cadence and test_cadence_gateway offline only after checkpoint readback.

* The upstream witness observes the exact request marker and mints a separate
  response ID and content nonce. It paces seven marks at 128 ms from source
  readiness (not from client arrival) and reports a synthetic 128+16 usage.
  The receiver separately records HTTP request ID, actual complete SSE
  boundaries, content and wire IDs. PING comments do not start the clock.
  Do not overwrite IDs. Stable rewritten IDs retain timing evidence but
  require separate explanation; native identity is unverified in that case.
* Require expected_control=true for every mode. Only clean has clean_cadence.
  Clean and tail require full text, finish, usage and one [DONE]. Tail holds
  marks 2..7 until tick 8. Error emits a metered error after output; absent
  emits stop and usage, holds the connection open for at least 16 ms after
  writing that frame, then ends without [DONE]. Both negative ends must
  surface an explicit client error carrying the local gateway request ID.
  In the absent case the error must follow observed stop and usage and must not
  precede the source's write_eof invocation. It may precede write_eof return.
* Component times are offer-relative. Source jitter and hop windows are
  relative to source readiness. Reject late source writes instead of attributing
  sender-side delays to the gateway. Capture both source write_eof invocation
  and completion. The latter is successful HTTP emission, not proof of remote
  receipt or kernel close. The terminal deadline is the earlier of generation
  +80 ms and scheduled tick 8 +96 ms; client EOF must be by scheduled tick 9.
  This test
  does not use v2's minimal source shape or require byte-identical output.
  One clock and one Python event loop do not imply independent authorities.
  Never infer capacity, long-stream performance or local charges. Inspect
  PG receipts, wallet, API key and Redis drain separately against the real
  gateway request ID, including after negative controls.
