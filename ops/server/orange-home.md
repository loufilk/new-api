# Optional independent public homepage

The apex homepage is served by **Caddy**, not by the embedded New API dashboard.
This integration stages one static page beside the existing marketing site. It
does not modify the Go binary, dashboard bundle, database, sign-in flow, relay,
billing, DNS, or existing marketing files. Checking out this branch does not
publish anything.

## Package boundary

Use the **integrated** build of the separately supplied homepage. The Caddy
reader needs a directory containing `index.html` and `assets/`; its HTML and
JavaScript must reference assets under `/orange-home/assets/` even when opened
at `/`. Do not use the snapshot-only offline build here. Only stage static,
regular files from the build, not source files, dependencies, symlinks, environment
files or source maps. Do not copy this directory over the legacy web root.

| Caddy adaptation setting | Exact GET/HEAD `/` | GET/HEAD `/orange-home/` and `/orange-home/assets/*` |
| --- | --- | --- |
| `CHUANAPI_ORANGE_HOME` unset, `off`, or any unrecognized value | Original marketing page | Original site behavior; orange files not served |
| `preview` | Original marketing page | Orange preview; no indexing |
| `live` | Orange page if its entry exists | Orange preview; no indexing |

`CHUANAPI_ORANGE_DIR` defaults to `/opt/middle/orange-home/current`. It is an
independent, read-only release directory. Both settings are resolved when Caddy
**adapts the Caddyfile**. To change a mode, validate and readapt the Caddyfile with
the intended environment in the existing release workflow. A request header or
query parameter cannot enable the feature. Preview is not access control: keep
it on a private or otherwise access-controlled staging origin if needed.

## Verify before a separately authorized cutover

1. Build the integration package and stage the complete immutable release directory.
   Request each JS, CSS and image referenced by the built page before promotion.
   Change the release symlink atomically; keep the previous directory and retain
   prior hashed chunks for already-open tabs. Only the build's assets belong here.
2. Validate the candidate Caddyfile and serve it on an isolated origin in
   `preview`. Open `/orange-home/`, including a narrow viewport. Confirm
   `X-Robots-Tag: noindex, nofollow`, and check that the exact root and
   `/index.html` are still the old pages. The build's canonical URL targets the
   real public root, not the preview.
3. The homepage reads **only** the anonymous, read-only `/public-api/pricing`
   and `/public-api/status` endpoints; the existing origin handlers strip
   credentials before proxying. Check a real catalogue/empty catalogue and an
   unavailable response. The page must identify the date of any fallback snapshot.
   It should not call a model, create keys, register a user, or create a payment
   just because somebody opened it.
4. In an isolated `live` rehearsal, open exact `/` and `/?aff=test`. Check the
   original sign-in, sign-up, dashboard, keys, help, model-pricing, docs, robots
   and sitemap URLs. Everything outside the root and the reserved namespace stays
   with its existing owner. If the staged `index.html` is absent, the root
   remains with the original marketing site; a missing asset returns 404, not a
   different application's HTML.
5. Rollback: set `CHUANAPI_ORANGE_HOME=off` (or unset it), then use the normal
   validated Caddy config reload. The old marketing files never moved. If a CDN
   overrides origin cache headers, check its behavior for `/` and
   `/orange-home/*` as part of any separately approved rollout/rollback.

### Example for an operator (not executed by this change)

For a host that normally reloads from a Caddyfile using the local admin endpoint,
supply the two variables to **both** commands. Substitute the reviewed config
path and pre-staged directory. This example does not install files, restart the
gateway or migrate a database. If the site uses a deployment manager or different
admin address, apply the same settings through its established reload mechanism.

```sh
cfg=/absolute/path/to/reviewed/Caddyfile
export CHUANAPI_ORANGE_DIR=/opt/middle/orange-home/current
export CHUANAPI_ORANGE_HOME=preview   # live only after staging acceptance
caddy validate --adapter caddyfile --config "$cfg" &&
  caddy reload --adapter caddyfile --config "$cfg"
```

For rollback, set the same variable to `off` and repeat the same validate/reload
pair. Reapplying the same mode is safe. Do not delete either release directory as
a rollback step.

## Local regression

With a Caddy 2 binary on PATH, or an explicit absolute `CADDY_BIN`:

```sh
python3 -m unittest discover -s ops/server/tests -p test_dashboard_route_contract.py -v
CADDY_BIN=/path/to/caddy python3 -m unittest discover -s ops/server/tests -p test_orange_home.py -v
```

The second suite starts real Caddy processes against temporary static fixtures
and a loopback-only New API double to compare off/preview/live behavior, missing
builds, public credential stripping, and route ownership. It skips if no Caddy
binary is available; a skipped test is not a successful edge rehearsal.
