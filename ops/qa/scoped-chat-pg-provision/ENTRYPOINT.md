# Scoped Chat checked guest entrypoint

**Dormant source only.** `CAPSULE_ENTRYPOINT_ENABLED`, the bootstrap gate and
the runner gate remain false. The guarded main is not a production entrypoint.
This change was not invoked or tested. A suitable approved OCI image, pristine
staging, host/guest launch integration and live PostgreSQL qualification are
still required. Never enable the gate merely to run a smoke test.

## Exact launcher handoff

Only the independently reviewed guest loader may pass control to `provision.py`.
It must establish the fixed private no-network capsule, hash the exact approved
`provision.py` source before compilation, then place one immutable-per-run
handoff record in its fresh `__main__` namespace at
`__scoped_chat_capsule_launch__` before executing those bytes. The keys are:

| Key | Origin |
| --- | --- |
| `run_id` | Host's fresh 64-lowercase-hex run identity |
| `outer_deadline_monotonic_ns` | Host's fixed absolute monotonic deadline, Linux same time namespace |
| `launcher_sha256` | SHA-256 of the exact stage launcher bytes approved by the host |
| `guest_receipt_sha256` | SHA-256 of the newly created exact mode-0600 guest receipt bytes |
| `contract_sha256` | Owner-approved SHA-256 of the complete raw manifest |

The record is not an operator CLI override or a cryptographic signature.
Environment variables alone, mutable files, command-line flags, or a receipt
copied from a different run cannot substitute for this launch boundary. Trust
still depends on the exact launcher, immutable approved image and snapshot,
private output custody, and independent host verification. A privileged host
or malicious approved module is not defended against by these checks alone.

The guest uses the fixed isolated Python `-I -B` interpreter and argv
`[/fixture/source/ops/qa/scoped-chat-pg-provision/provision.py,
/fixture/contract.json, /output]`. Its scrubbed environment has only fixed
PATH/HOME/locale/timezone, `QA_SCOPED_PROVISION_AUTHORIZED`,
`QA_APPROVED_CONTRACT_SHA256`, `QA_SOURCE_SHA`, `QA_SOURCE_TREE`,
`QA_RECEIPT_RUN_ID` and `QA_OUTER_DEADLINE_MONOTONIC_NS`. No inherited DSN,
credentials, proxy, provider, Python-path, or arbitrary test arguments.

## Composition without runtime activation

The entrypoint rechecks the raw approved manifest using the existing parser,
compares the exact guest receipt bytes/digest, and reuses the reviewed launch
file's immutable snapshot and full-stage validators. It then checks the exact
approved runtime/dependency inventories and all 24 source/artifact pins using
the existing lifecycle and renderer validators. Helper modules are selected
only from a closed filename set. Each is opened without following symlinks,
bounded, hashed, and compiled from those exact same bytes; no staged import
path, unverified bytecode or dynamic module supplied by the caller.

Once qualified, the only call is the fixed [same-capsule runner](RUNNER.md),
using the [owned PostgreSQL capability](BOOTSTRAP.md), with the original
absolute deadline and run ID. It must independently finish five fixed psql
stages, remove privileged access, run the one exact prebuilt test, check the
distinct outer marker `scoped_chat_external_e2e_wrapper_verified_v1` and reap
the same owned instance. Only then is the redacted runner receipt available
for independent host verification. The receipt is hash-bound, not a signature
or proof of persistent crash/production acceptance. The outer launcher must
check deadline and no cancellation/OOM/force, verify all receipt bindings and
remove only its proved capsule. An exit code or receipt file alone does not
qualify.
