# Direct model identity for scoped text reservation

Source-only guard on the account-and-endpoint scoped pilot. The pilot is still
not wired into ordinary startup. No rollout or test result follows from the
presence of this guard. Global off/observe/enforce and unselected requests keep
their previous behavior.

- At preparation, pin the request's authorized origin and effective billed
  model as one exact nonempty identity. For expression pricing require the
  captured snapshot's model to agree. Reject mismatch before creating a hold.
- Check the scoped Prepare marker before initial/retry validation and before
  final-wire validation. A wrong marker type, missing/replaced state or mode
  downgrade cannot opt out of scoped validation. A configured target with an
  unbound state must fail closed; a positively prepared original global
  reservation retains its prior behavior after a global mode change.
- On every supported direct OpenAI or Anthropic HTTP attempt, compare that pin
  to the current origin, billed identity, original expression snapshot (if
  any), server-selected post-conversion upstream model and canonical top-level
  JSON `model`. Reject before final-wire re-quote, final-wire hold adjustment
  or the native HTTP sender dispatch. The ordinary initial hold and an earlier
  selected-group adjustment can already exist; this guard does not undo them
  or prove that nothing has been reserved.
  Duplicate selectors, case variants, missing/non-string model or a changed
  model are not normalized. A nested model is not the top-level selector.
- Model mapping, virtual prices and reasoning-suffix families are not asserted
  equivalent across different names, even if an administrator configured the
  mapping. For the scoped pilot an exact identity is allowed; identity changes
  are refused. This does not reprice or silently fall back to ordinary billing.
  A separate policy would be needed to allow verified non-identical aliases.
- Existing unsupported-payload checks still run first. The change does not
  certify alternate provider selector fields, arbitrary proxy/channel behavior,
  conflicting or duplicate *other* pricing-sensitive fields, option effects,
  or a connected provider's actual metering. Keep activation on hold until
  those paths are qualified with isolated end-to-end evidence. Separately
  exercise the real PostgreSQL unsent ordinary refund boundary against the
  original owner/Key with a network-observed zero-arrival rejection and durable
  same-owner replay, following any earlier initial or selected-group hold.
  That gate has not been run.

The new sources cover exact identity, ambiguous final selectors, retry route
changes, preserved quote snapshot and sanitized refusal without final-wire
hold adjustment. Stub calls are not a proof of real refund or ledger outcome.
Neither these sources nor prior regression scripts were executed in this step.
