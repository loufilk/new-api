# Strict startup option load prerequisite

Source-only change. `InitOptionMapStrict` is not wired into startup; the
existing `InitOptionMap()` keeps its signature, current logging and
best-effort continuation. No runtime or SQL test was run.

For a future opted-in caller, open the intended database and choose the strict
function **instead of** ordinary initialization. Both seed the same local
defaults and call the same `LoadOptionsFromDatabase()` once. Do not initialize
twice to obtain an error. The strict call returns a fixed error on unavailable
database, apply/read failure, uninitialized or invalid group runtime state, or
invalid quota reservation fields. It reuses the existing quota validators.
Valid global empty/off/observe/enforce are not rewritten; resolving conflicts
between global and scoped policy belongs to the future caller.

The option loader still has its existing logging and tolerance for optional
display data and other legacy fields. A sanitized **return value** does not
promise that all legacy diagnostics are redacted or that every stored option
is valid. Missing rows retain current process defaults/values; an empty
output mode is not proof of an explicitly persisted off entry. Do not reuse
this helper after a partial load or to refresh a live service in place.

The loader applies options and dependent state incrementally; on error it
may have published some values. Call the strict function before any serving
producer or listener. If it fails, abort startup rather than serving from
the partial state, falling back to ordinary initialization, or loading again
in-process. A successful local check does not prove atomic memory publication,
snapshot freshness, or agreement with other nodes after the read.

The new callback-based regression source checks initialization order, one
load, sanitized failure, and valid/invalid observed group and quota state.
It does not exercise PostgreSQL or prove integrations start/stop correctly.
