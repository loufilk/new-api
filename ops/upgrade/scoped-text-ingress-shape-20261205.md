# Scoped text ingress shape (source only)

`service.ValidateScopedTextIngressShape` is a bounded validator of the original
JSON bytes. This source has no caller and does not enable reservation, send a
request, run a hook, estimate tokens, change pricing, or read a database. It
does not replace the existing global-mode parser or affect non-target traffic.

The initial compatible subset is intentionally narrow:

| Protocol | Required | Optional |
| --- | --- | --- |
| Chat Completions | Model, nonempty message list, exactly one of `max_tokens` and `max_completion_tokens` | Boolean `stream`, `stream_options` containing only `include_usage: true` when streaming, `store: false` |
| Claude Messages | Model, nonempty user/assistant message list, `max_tokens` | Boolean `stream`, text or text-block `system` |
| Responses | Model, string input or nonempty list of text messages, `max_output_tokens` | Boolean `stream`, string `instructions`, `store: false` |

Messages allow strings and type-tagged text blocks, not file/reference objects.
Chat accepts system, developer, user and assistant roles with an optional
conventional ASCII author name. Responses accepts those four roles and an
optional explicit `type: "message"`; its content blocks are `input_text` for
input roles and `output_text` for assistant history. URL strings in plain
message text remain text. URL-as-media, inline media, tools (even empty),
previous response IDs, prompt objects, vendor controls and other unknown
fields are rejected rather than dropped. It does not rewrite a store setting
or opt a customer out of provider retention.

Native model identifiers in the initial subset use at most 256 ASCII
letters/digits or `._:/-`, beginning with a letter/digit. This excludes request
model modifiers and search-preview names. The shared pure provider-family
parsers also reject recognized bare or slash-prefixed legacy reasoning aliases
and malformed Claude/Gemini budgets, regardless of case or live alias
exceptions. Unrelated punctuation and effort-like tails outside the supported
parser families are not generally forbidden. This does not authenticate a
model or tariff, and it does not validate a different server-selected model.
A cap is a positive decimal JSON integer no greater than
`common.MaxRequestTokens`, not a string, fraction or exponent. Field names are
exactly case-sensitive. Duplicate decoded keys, malformed UTF-8, trailing JSON
and decoded U+FFFD (including that produced by lone escaped surrogates) are
rejected. Fixed errors do not include fields, request text or secrets.

The limits are one MiB of decompressed bytes, eight levels of recursion and
8,192 JSON values. Future consumers must bound their read of the original body
before allocating a copy, use only the authenticated pinned exact HTTP route,
and reject active-plugin or task/provider diversion separately. Passing this
classifier is not admission: the copied final wire body can change during
conversion, parameter override or provider selection, so it still requires
its own validated bound, pinned original billing owner/model, and a successful
durable reservation before sending. Current Go tests are source only, not run.
