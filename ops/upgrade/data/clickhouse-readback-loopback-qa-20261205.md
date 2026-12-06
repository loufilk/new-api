# ClickHouse readback HTTP boundary: tagged loopback fixture (not run)

Base `fb6abeb95ec13a94149f9ad6ad8d12ad85058785`.
This adds one **test-only**, build-tagged fixture. It cannot enter the application
binary. The synthetic server emits ClickHouse-shaped responses; it is not a real
ClickHouse server, credential, query execution, profiling run or ACL check. No
existing scanner, exporter, ACK, startup hook, comparator or PG port is changed.

## Explicit scope

- Only the tagged test can construct the fixture. It opens its own IPv4 TCP
  listener on literal `127.0.0.1`, with an OS-chosen port, checked before use.
  It never takes a caller URL/socket, environment variable, inherited DSN,
  credentials, custom transport, host-name lookup, configured server or proxy.
  No system CA trust is used. Each case generates a unique in-memory synthetic
  CA and leaf for `127.0.0.1` only. Normal TLS verification and an exact leaf
  fingerprint are both required; do not replace with `InsecureSkipVerify` or
  any shared built-in fixture credential. The positive proof is loopback TLS
  transport only, not any production remote identity or authority.
- The selected URL, fixed compiled raw SELECT, exact cohort, typed parameters,
  readonly/overflow settings and fresh query ID are frozen in the test's
  one-shot request closure. Only a caller with a live bounded context (at most
  three seconds) submits. The only dial is direct to the just-created literal
  endpoint on TCP4 over HTTPS. No proxy, DNS substitution, redirects, alternate
  HTTP protocol, authentication header, re-selection, retry or fallback.
  IDs and request text here are synthetic; never log these values or adapt this
  test to real traffic without separate authorization and review.
- Response header collection is bounded, bodies are read with a hard cap plus
  one byte, and headers and framing are rejected if ambiguous. A declared
  length mismatch, read failure, late trailer, query-ID mismatch or non-200
  cannot produce a capture. Each response body is closed exactly once,
  including error paths. Close failure invalidates an otherwise successful
  capture. Underlying transport errors may contain request text; propagate
  only the fixed error classes. The existing parser checks
  the strict JSON envelope and wire hash and retains every same-ID variant.

## Intended source regressions

The positive case submits once, reads a complete synthetic format, and retains
an identical replay and a different valid variant for the same ID. The result
is the existing opaque unqualified capture, never a `VerifyCHRead` or a read
port. The fixture also rejects a cancelled context before a request, duplicate
submission, redirect (no second dial/request), mismatched query ID, late
exception trailer, oversized headers, oversized chunked body, truncated body,
and an incorrect peer fingerprint even against the temporary trusted CA.
An in-flight cancellation case waits for the server's successful header flush
and a real read of the body prefix before cancelling the client; the server
never sends the remainder. It requires the receive and peer handler to finish
under independent bounded observation, without a usable capture or retry.

After separately authorizing tests, run only the named test in the isolated
cloud workspace, not production or a real service. It requires a loopback
listener on the test host but no external network capability:

```sh
go test -tags clickhouse_readback_loopback_qa ./pkg/billingprojection \
  -run '^TestClickHouseReadbackExplicitLoopbackBoundary$' -count=1 -timeout=45s
```

**Not executed for this patch.** No build, test, database query, actual listener,
HTTP request, external traffic, deployment or push was performed. Real readback
still requires an independently approved direct CH endpoint and true dedicated
SELECT-only permission for the exact raw table, query/format and saturation
acceptance on the pinned version, and proof of an exhausted raw read. This
fixture grants none of these. The PG side and the CH synthetic response must
not be combined and labeled production verification; any later comparison is
limited to the exact cohort after independently qualified database reads.
