# Ordinary upgrade package: exact-source review and remaining acceptance

## Status and source identity

This is a **source-review and acceptance checklist**, not a passing test report.
The reviewed integration base is
`4e5ff01db8820e385f5c3eb185587569ac7be3ad` (tree
`b1b1949fa5a123f669e069cdeb91976614f0e62d`). No tests, browser sessions,
Go/TypeScript builds, SQL, live requests, or remote pushes were executed for this
review. Previous-candidate results must not be attributed to this candidate.
The accompanying changes only add two regressions; they change no runtime,
pricing, authentication, database schema, or deployment configuration.

Source fingerprints at that base (SHA-256):

| File | SHA-256 |
| --- | --- |
| `web/src/extensions/chuanapi/help/components/docs-search.tsx` | `7be064793da368411126ea421a42b5b02581a89173ae753d0b6cee40e70593a4` |
| `web/src/extensions/chuanapi/help/lib/docs-search.ts` | `38b51b0e1615883bd470f6fe58c286da434857d0061dcdf9541bd9931c5cf4e3` |
| `web/src/features/keys/components/key-diagnostic-dialog.tsx` | `956c086cd11fcfc8dbc7d907d2ebe37822f5ebf32eb470c256b44af78e47c9ef` |
| `web/src/features/keys/components/api-keys-dialogs.tsx` | `b53ffc6b282ea6281dbd188987ef04b63b11e652f4dc82b79aacc3fed5920c45` |
| `web/src/features/keys/lib/key-diagnostic.ts` | `279315e0bca48b9d4affae0715d58ecee1dc839576d77aa988f542cbd4f38a26` |
| `relay/requestplugin/media.go` | `e4b464f8309b8052508ea62321ffd0acb1d330cbf41c0aaee8745a71d98ef5e6` |

Recompute identities from the final integrated commit, including its harness and
lockfile. If these files change, repeat review rather than silently carrying
this source qualification forward.

## What is already present in this checkout

### Documentation and Key diagnostics

- Documentation searches bundled guide pages, section bodies and API endpoints;
  a selected section has a route hash, and API matches have an endpoint selector.
  Keyboard opening, explicit touch close and empty-query reset are implemented.
- The API Key page owns one diagnostic host in `ApiKeysDialogs`, outside the Key
  table/row. A row trigger supplies the original Key ID; opening from the list
  allows selection. Selecting another Key clears model selection and consent.
- Options, model catalog, history and detail reads opt out of the application's
  global 500-error redirect. A setup read failure has a local retry action.
- Paid submission persists a session-bound UUID before POST. Double-clicks are
  guarded. Recovery polls/explicitly checks the same UUID by GET. An explicit
  same-ID POST retry is separate from automatic recovery; retired questions are
  read-only and cannot be replayed as a new question.
- Stored drafts contain identity/selection data, not API Key plaintext.
  SVG output is sanitized into an image data URL, not mounted as returned HTML.
- Tests already cover per-Key model selection, setup/detail errors, same-login
  recovery, changed login, stale/retired selections, ambiguous responses, rate
  refusal classification and isolated SVG handling. Their presence is not proof
  that they pass on this integration commit.

The added frontend regression specifically removes the row trigger while a
background task is active, asserts that the **same dialog DOM node** survives,
then obtains the completed result by GET with exactly one submission POST.

### Image pixel admission

`relay/requestplugin/media.go` has separate process-wide CPU and weighted pixel
admission for the `media.reencode` request-plugin effect. The default active
pixel budget is 80 MP; its configured value is clamped to at least the 40 MP
per-image limit. These limits apply to active source pixels, **not total RSS**,
request-body/base64 storage, every codec allocation, or all image forwarding.

Existing regressions cover overlapping requests, canceled pixel waiters,
queue fairness, decode/panic/encode failure release, the individual-size bound,
plugin-plan cancellation and an opt-in four-request real 30 MP PNG fixture.
The fixture overrides active capacity to 40 MP; its outcome must not be described
as a measurement of the 80 MP default.

The added Go regression cancels a request **after its decoder starts**. It proves
at the test's dispatch boundary that the decoder retains its pixels until it
returns; another decoder cannot start early; canceled work publishes no patch;
then the next request succeeds and all permits are restored. This does not claim
that a codec can be forcibly canceled during its decode/encode call.

## Commands reserved for the final coordinated validation phase

Run only after the integrated source is saved under the user's checkpoint/push
policy and the coordinator opens the test phase. Record the final commit/tree,
clean-worktree status, installed Go/Bun/Node versions, lockfile SHA, command,
exit code and unabridged output. Do not install a different dependency resolution
or silently substitute a historical build. `web/package.json` currently pins
`bun@1.4.4`; use the repository's supported Go toolchain (currently 1.27.4).

```sh
# From web/, using the checked-in bun.lock:
bun install --frozen-lockfile
bun run test src/features/keys/components/__tests__/key-diagnostic.test.tsx \
  src/features/keys/lib/__tests__/key-diagnostic-svg.test.ts \
  src/extensions/chuanapi/help/components/__tests__/docs-search.test.tsx \
  src/extensions/chuanapi/help/lib/__tests__/docs-parity.test.ts \
  src/components/layout/components/__tests__/top-nav-docs.test.tsx
bun run typecheck
bun run lint:ci
bun run build

# From the repository root, no database or real inference is needed by these cases:
go test ./relay/requestplugin -run '^TestMediaReencodePixelBudget' -count=1 -v
NEWAPI_LARGE_IMAGE_ACCEPTANCE=1 go test ./relay/requestplugin \
  -run '^TestMediaReencodePixelBudgetRealLargeImages$' -count=1 -v
```

The ordinary invocation skips the opt-in large-image fixture. Preserve skipped
status rather than adding it to passed cases. Run the opt-in case separately
with adequate isolated memory; record sampled Go heap **and** external process
RSS, duration, cancellation outcome and post-drain permits. No sustained
throughput or tail-latency claim follows from this image test.

## Browser and backend acceptance matrix

Use the **final built frontend served by the matching Go candidate**, isolated
PostgreSQL 18.6 / Redis 8.8.0 and a local deterministic mock upstream. A mocked
frontend API can qualify presentation-only failure handling, but cannot prove
worker restart behavior, current Key eligibility or one settlement. Do not
send a paid request, use production credentials, or contact a real provider.

Repeat the following at desktop 1440×1000 and mobile 390×844, in light/dark mode;
include Chinese labels and one English pass:

1. `/keys`: list entry and row entry, original Key ID locking, per-Key searchable
   models, valid/invalid selection after switching Key, fixed question/output
   limits, and explicit paid consent. Opening, choosing, closing and pressing
   Escape must produce zero submission POSTs.
2. Submit once/double-click, keep the result open, refresh/filter/paginate the Key
   table so the initiating row is unmounted. The dialog must not disappear or
   submit again. Also tap/click outside the dialog while a task is active.
3. Close, reopen and refresh the full page. Recover the same task UUID, then
   result/request ID. Interrupt the worker after dispatch with a mock upstream:
   unknown execution stays pending/unknown and never causes automatic dispatch.
   Confirm task ID, gateway request ID and upstream dispatch ID together.
4. Inject options 500, model 503, result 429/500 and an accepted-but-lost POST
   response. Verify local errors/recovery and no global redirect. Distinguish
   known pre-save rejection from an ambiguous edge/network error.
5. Complete one mock answer. Compare displayed usage and settled generation
   charge to the authoritative isolated ledger. Exactly one original request
   settles; rejected-undispatched requests settle zero; unknown charges are not
   displayed as zero/refunded. Check a different authenticated user's request
   cannot retrieve the result. No plaintext Key in storage, API response or logs.
6. Use an SVG/HTML reply containing script, external image/style and iframe
   attempts. Confirm preview rendering, zero external-resource requests, no script
   execution, explicit original-source copy and malformed-preview fallback.
7. `/help`: keyboard shortcut and touch entry, title/body/API-route searches,
   no-match state, section deep-link, closing/reopening with a clear query. Check
   actual browser URL/hash and visible target heading, not only a mock navigate.
8. Capture screenshots of setup/running/result/error and documentation search at
   both sizes. Check horizontal overflow, scroll reachability, focus restoration,
   visible Close/Check result controls, uncaught JS errors and failed assets.

Preserve the final exact SHA and screenshot/API evidence in the unified
acceptance record. If any required flow is not run, label it **not run**, not
passed. These ordinary packages do not qualify all-protocol reservation,
ClickHouse delivery, multi-shard funds ownership or production rollout.
