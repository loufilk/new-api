# Current worker custody, not a process split

This source inventory supplements the optional [six-route Caddy placement
experiment](README.md). Nothing imports it at startup. It does not change
gateway/admin exposure, worker ownership, migration, pool limits, or rollout.
`NEWAPI_PROCESS_ROLE` still accepts only unset or `combined`; `NODE_TYPE=slave`
keeps both HTTP surfaces and does **not** stop shared durable workers. The
legacy master flag is true for anything other than exact `slave`, so renaming
a container or inventing a new `NODE_TYPE` does not protect against two masters.

`worker-ownership.tsv` inventories direct `lifecycle.Group` registrations in
seven named functions in the combined source. The classes describe who owns
the work **today**, including feature-conditional registration:

- `node-local`: keep cache/policy/plugin refresh, subscriber, health and local
  metric/batch/quota-data flushing with each producer; don't hand them to an
  arbitrary worker host. Local flushing can still write shared databases.
- `shared-durable`: ordinary referrals, bonus maintenance, support outbox, and
  seven agent accounting passes may run in both master and slave. Keep
  current deduplication semantics; do not switch them off merely because a
  process receives only the six edge-routed reads.
- `legacy-master`: preserve settlement recovery, periodic plugin/Codex
  credentials, subscription/auth maintenance and the system-task runner.
  Do not move or duplicate this group without durable ownership/takeover proof.
- `request-attached`: key diagnostics and async image submit schedule additional
  billable work in the accepting instance. Retain their drain and uncertain
  delivery semantics even if an ingress path looks like a management route.

The source regression parses named functions and compares direct registration
names and the actual service master early-return placement to the inventory.
It is **not** automatic discovery, function/type analysis, a proof of the manual
node-local/shared/request classifications, or a catalogue of every nested job.
System-task handlers, startup/sync-topic hooks, dynamic extensions and detached
goroutines must be inspected separately before changing process roles. In
particular, `main.go` installs the task adaptor and scheduled jobs before
`runtime.go` starts their runner; `runtime.go` owns HTTP/worker joins and final
local flush before pools close. Do not use this source check to remove a role
guard, mark takeover complete, or claim a database writer fence.

Only after the current test hold is lifted, from the final pinned cloud checkout:

```sh
go test ./ops/server/isolation -run '^TestDeclaredWorkerOwnershipMatchesRegistrationSource$' -count=1
```

This check was added but not executed. No extra instance or permission is needed
to keep this source inventory; the separate real role rollout remains blocked.
