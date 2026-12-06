# Native Chat transport and wire preparation, source-only

Parent: exact `60518e3db2eeb7b6a559283174734dfb0825ecae`.
These three files add an **uncalled** candidate preparation helper and source
fixtures. They do not issue a request, add credentials, affect startup, select
an account or channel, change billing, or open a live pilot. Native Chat
remains dormant; the existing selected fixture still terminates before
Distribute.

## Evidence this helper can provide

- The only non-test constructor takes no inputs. Its code-owned endpoint is
  exactly `https://api.openai.com/v1/chat/completions`; it does not consult
  headers, channel URLs, environment settings, or a caller's transport. No
  query, noncanonical path, userinfo, URL fragment, or explicit production port
  can enter this candidate. A distinct private fixture policy and synthetic CA
  exist only in the test source; the shared structural guard then demands an
  exact IPv4 loopback TLS host and canonical nonzero numeric port. No production
  loopback constructor or policy switch is implemented.
- The source can construct a fresh direct HTTP/1-only client with its own
  `http.Transport`, nil Proxy (no ProxyFromEnvironment), normal TLS hostname
  and certificate verification with minimum TLS 1.2, no cookie jar, and the
  existing no-redirect callback. No live handshakes, DNS, sockets or outbound
  tests occurred. A future live client must be owned/encapsulated by its
  qualified selected handler and never accept an arbitrary substituted client.
- After bounding the already-rendered JSON bytes to 1 MiB, the helper copies
  them, validates the duplicate-aware built-in plain-text shape, checks exact
  expected model, positive explicit numeric output cap and stream mode, and
  records its own issuer, canonical target and exact-byte SHA-256. It refuses
  an empty, foreign, mismatched or inconsistent receipt. A matching receipt
  from the same issuer can be rendered more than once; this is not one-use
  admission or an ingress or pricing receipt. The memory bound is on these decoded JSON copies, not
  all codecs, parser allocations or other middleware.
- The source-only renderer rechecks issuer, literal target, expected fields,
  bounded digest and shape before creating a native POST from a detached copy.
  It adds only canonical Content-Type/Accept and ContentLength, exposes no
  GetBody replay function or client-supplied headers, and never sends. The
  numerical cap can survive the already-rendered native alias
  max_tokens/max_completion_tokens, but the helper itself rewrites neither.
  The returned request object is not authority to dispatch and is not made
  immutable by this helper. A future actual sender must keep it private and
  reject any later mutation before opening the network boundary. The raw client
  and rendered request are separately mutable objects, not a paired capability.

## Actual integration boundaries to qualify later

1. Existing `controller/relay.go` runs request-plugin ingress **before** typed
   parsing, then initial billing before the attempt loop. A selected typed
   route passing the original pin/body/DTO check must consume a frozen negative
   plugin plan under a documented freshness policy and preserve built-in
   sensitive check and cancellation. It cannot merely call the legacy plugin
   code on a second snapshot or silently bypass moderation.
2. The original authenticated owner/Key, model, trusted initial channel,
   routing group and immutable request pricing need an explicit mandatory
   binding **before initial PrepareRequestBilling and before every retry
   PrepareTieredBillingForSelectedGroup**. Egress attempt/generation and actual
   channel must be revalidated between selection and repricing and again at
   dispatch. Do not use absence of a marker to fall into the legacy chain.
   Reject task/provider/custom, passthrough, Chat→Responses conversions,
   model aliases/mapping, overriding params/headers/system text, proxies and
   unsupported transport. A raw OpenAI-looking channel or the concrete Go
   adaptor class alone does not suffice: multiple channel types share it, and
   even an OpenAI-labeled channel can configure unrelated destinations.
3. Native typed OpenAI actually calls `relay/compatible_handler.go:TextHelper`
   → `relay/channel/openai/adaptor.go:DoRequest` →
   `relay/channel/api_request.go:doAdaptorHTTPRequest` →
   `doPreparedChannelHTTPRequest` → `http.Client.Do`. Current generic
   transport can use environment proxying despite empty channel proxy;
   current reservation validator works with a replay reader and can create
   an initial billing session at the final wire boundary. Neither is the
   selected proof. Before using these new pieces, add the original hold and
   selected-sender checks ahead of any final wallet adjustment, keepalive
   header write, attempt flag, and actual Do. Do not feed a rendered
   no-GetBody request to the generic validator or insert it as fallback.
4. Complete trusted provider policy (including canonical direct target and
   authorization ownership), disposable isolated TLS/capsule receipt and
   no-egress controls, no duplicate dispatch (including transport replay),
   response/stream use and disconnect policy, original hold settlement and
   unknown-delivery recovery. After an ambiguous send, do not assume an
   unused hold or start a second generation. No trusted attempt/hold,
   settlement, isolation, capacity, or runtime readiness is proved here.

Source fixtures cover exact owned JSON, body-size edge, strict mismatch/opaque
cases, model/budget/stream agreement, content headers, independent request
copy, closed custom destination variants, cross-issuer proofs, local TLS root
identity and redirect refusal by the callback. They do not start a loopback
service or call Do. The actual chain will later need isolated coverage for
initial/retry amount changes, stale attempts, changed policy/plug-ins,
redirect HTTP statuses, connect/write/read ambiguity, cancellation, and
stream and nonstream per-ID accounting. No test, build, SQL, CI, production
or mock upstream invocation was performed in this tranche.
