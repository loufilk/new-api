# USDT wallet recharge: staged rollout only

This separate rail is disabled by default. It changes no existing fiat,
WeChat, invoice, agent or Waffo flow. Manage it under System Settings →
Billing → Payment Gateway → USDT recharge. A secret or recovery phrase for a
receiving address never belongs in New API.

- Managed migration adds only `usdt_top_up_configs` and `usdt_top_up_orders`.
  No historical wallet or fiat orders are rebuilt. Keep these tables on
  rollback. Drain/reconcile admitted orders before rolling back to a binary
  without the USDT webhook. **After migration and before enabling or upgrading
  receipt lookup, complete the [PostgreSQL index step](#receipt-indexes).**
- Orders and limits are in CNY. Each CNY of principal yields one internal wallet unit
  (`common.QuotaPerUnit` stored quota). The exact conversion is frozen in the
  order. Displayed units depend on site currency/quota settings; ensure staging
  labels match the deployed display configuration before enabling. Per-network
  bonus rounds down to a fen and posts to the restricted bonus balance.
  It does not change the charged amount. Fiat discounts, pricing groups,
  invite rebates, new-user promos, agent payout and invoice flow do not apply.
- Activation requires the current payment-compliance acknowledgement, a
  configured gateway, and at least one enabled network. Disabling blocks new
  admissions without preventing admitted orders from settling. Do not change
  provider origin, merchant ID or secret until open orders have been reconciled.
- Browser returns and public status checks cannot credit funds. A valid
  signed GMPay v2 callback must match the original network, merchant, trade
  ID, precise fiat and USDT amounts and address. Server-side detail and paid
  status must also match. No late payment or unclear order is credited
  automatically. A single transaction hash may credit only once per chain,
  because the upstream callback contains no transfer event index.
- Review expiry exceptions, wrong-network/amount evidence, and ambiguous
  create calls on the dedicated provider and ledger. Never send another order
  with the same idempotency key; replay only reads its recorded result.
  Never manually complete a USDT order via a fiat order operation.
- If checkout terms changed before admission, the server echoes an explicit
  rejection bound to the original request, network and amount. The wallet
  reloads the current options and asks the customer to review again.
  A lost response, an unrecognized error or a duplicate is **not** this signal.
  Check an uncertain request via the signed-in wallet (“Check order status”);
  this only reads the customer's receipt and does not create a provider order.
  A 404 does not prove that the original request will never commit. Keep the
  request reference for support, and do not send another payment. This lookup
  also works after the payment network is disabled and beyond the latest 50
  entries shown in history.

## Receipt indexes

For PostgreSQL, use a separate psql session against the approved **primary**
database after the order table exists. Set the expected database and schema
explicitly. First verify; on a new installation or upgrade, inspect existing
index definitions and obtain approval for the install command if missing:

```sh
psql -X -v usdt_db="$EXPECTED_DB" -v usdt_schema="$EXPECTED_SCHEMA" -f ops/upgrade/usdt-receipt-indexes.sql
psql -X -v usdt_db="$EXPECTED_DB" -v usdt_schema="$EXPECTED_SCHEMA" -v usdt_install=on -f ops/upgrade/usdt-receipt-indexes.sql
```

Require successful verification for rollout. Never use a transaction wrapper
or IM21/AutoMigrate: ordinary index builds block order writes. Run one installer
at a time, budget disk and I/O, monitor lock waits and replication lag. Failed
concurrent builds can leave invalid indexes; inspect and repair separately,
never drop by name automatically. Leave both indexes in place on app rollback.

The existing user-leading index cannot order all users. The second, partial
tree skips settled history when review candidates are sparse, at the cost of
index maintenance on status changes. It does not freeze time: recent creates
and unexpired confirmations are still filtered before the 50-row limit.
Recheck both plans with representative data. Limit 50 does not bound reads.

## Split-role ingress

The [speed-v1 sample](soleapi-speed-first.compose.yml) injects the four optional
USDT settings below into **admin only**. Use the same protected inputs for
every admin replica. Do not pass the whole env file to containers or Caddy,
or print rendered Compose secrets. Missing or invalid settings block new
checkout and prevent callback verification, even when `/api/readyz` returns
200. Check the saved switch **before** restoring credentials: an existing
enabled policy may resume admissions immediately. To pause new orders, turn
off the switch; keep the credentials and callback route for pending orders.

- Route `/api/user/usdt/...` (including `POST /api/user/usdt/notify`),
  `/api/option/usdt` and `/api/option/usdt/orders` to admin, not the gateway
  (404) or worker. Preserve methods, request bodies and paths; do not cache,
  redirect or retry payment POSTs. On a dedicated callback host expose only
  the exact notify POST, not the console or management API.
- The [same-origin Caddy example](../server/Caddyfile) defaults to combined
  on loopback port 3000. For split roles, set `NEWAPI_USDT_ADMIN_PORT` in
  **Caddy's** environment to the published `SPEED_ADMIN_PORT` (default 3001),
  validate the rendered config and apply through the normal change process.
  Compose does not set this for Caddy. This override only selects the USDT
  upstream. Keep the rest of the [role routing](core-process-roles.md#ownership)
  in place, including sign-in, console assets and other control APIs on admin.
- After IM21, verify the [separate indexes](#receipt-indexes). Through the
  intended ingress, check Root's `GET /api/option/usdt` for `configured: true`,
  no missing settings, the exact notify URL and the intended switch state.
  Check signed-in `GET /api/user/usdt/options` against the expected networks.
  Test signed callbacks in staging as below; HTTP readiness alone checks
  neither configuration nor delivery.

## Provider and staging

Pin [EPUSDT v2.1.5](https://github.com/GMWalletApp/epusdt/releases/tag/v2.1.5),
commit `56e2c2dfc09b8667d4a3c085ca542ee8c4bcfaa5`, and verify its image digest.
Use a dedicated merchant, native USDT only, with strict chain verification
and reviewed confirmation depths. New API is not an independent chain/RPC
verifier; it independently compares its frozen order with signed and status
responses from that pinned provider.

Set `USDT_GMPAY_ORIGIN`, `USDT_GMPAY_PID`, `USDT_GMPAY_SECRET`, and
`USDT_CALLBACK_ORIGIN` via the server's secret configuration. Only canonical
HTTPS origins are accepted. Set up the callback route
`POST /api/user/usdt/notify` at the callback origin. The secret must not be
stored in options, the database, the browser, or logs.
The Compose serving service passes these optional environment values through;
supply them through protected deployment configuration only. The managed
migrator does not need them, and managed startup does not load an application
`.env` file. Missing values leave this rail unavailable. Supplying them does
not enable payment: the admin switch is separate and defaults to off.

EPUSDT v2.1.5's callback requires publicly validated destination IPs and does
not follow redirects. A loopback TLS mock exercises New API only; it does not
prove provider-to-merchant delivery. Test the pinned image, public HTTPS,
proxy and callback retries on an isolated staging installation first.
The customer wallet shows the locally generated QR and lets the customer copy
the original address only after confirming the order. The hosted cashier URL
and provider trade ID stay internal and do not appear in customer responses.
Do not switch network, renew the quote, or submit after the local expiry: only
the original address, selected chain, exact amount and deadline apply. Do not
accept off-order transfers.

New API has no automatic payouts, wallet-key custody, or manual-credit button
for this rail. Root users can compare the local records in Payment Gateway → EPUSDT / GMPay →
USDT orders with the pinned provider's console. The last 50 matching receipts
can be filtered by exact order ID, numeric user ID or manual review. The
manual review filter includes stale creation and expired confirmation states.
This view does not contact the provider, change orders, reveal receiving
addresses or manually credit a balance.

The setup panel lists missing server variables and the derived callback URL.
A configured state confirms only the local configuration format. Before
activation, verify a signed sandbox callback, a duplicate delivery, a pending
receipt and a wrong amount against the dedicated installation. Development
Compose uses the four optional settings with a DEV_ prefix (for example,
DEV_USDT_GMPAY_ORIGIN) so normal production variables cannot turn on the
sandbox. Use a separate test merchant.
