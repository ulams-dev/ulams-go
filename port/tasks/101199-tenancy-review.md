needs: 101101 101102 101103 101104 101105 101106 101107 101108 101109 101110 101111 101112 101113 101114 101115 101116 101117 101118 101119 101120 101121
gate: port/gates/go.sh && port/gates/file.sh port/packages/tenancy/review.md REVIEW-COMPLETE
mode: yolo
commit: docs(tenancy): review the tenancy port against the inventory
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Review the Go port of the `tenancy` package (`api-go/tenancy/`) against
`port/packages/tenancy/inventory.md`, route by route, table by table and
test by test. Write `port/packages/tenancy/review.md` ending with the line
`REVIEW-COMPLETE`.

## What to check

- Every route in the inventory exists with the same path, verb, middleware
  chain (EnsurePlatformApi, passport auth, the ulams-platform throttle),
  route parameter constraints (the slug and operation-id patterns), JSON
  field names and status codes (the 202s, the 409 conflict bodies with their
  `code` keys, the plain-text metrics 404).
- Every table and column matches the PHP schema (the five registry tables;
  the `tenants` table was ported by tasks 000030–000050 — verify the parity
  list in deviations.md still holds).
- Every command in the provider's registration list exists
  (`ulams:tenant:create|delete|list|sync-env|set-env|template|
  ensure-buckets|commerce-channel|seed-demo`, `ulams:h5p:export-config`,
  `ulams:tenant:schedule-loop`, `ulams:tenant:work-once`, `ulams:upgrade`,
  `ulams:db:recreate-views`).
- Both jobs are durable and carry their tenant; the upgrade registry, the
  metrics collector and the config keys match the inventory.
- `port/packages/tenancy/deviations.md` exists and records every deliberate
  difference the tasks noted (the in-process command runner, the tenants-
  table domain registry, the contracts.Settings stand-in, the aws-sdk-go-v2
  dependency, the durable-job decisions, the deferred isolation coverage).
- `port/DEPENDENCIES.md` carries the rows the tasks added.
- The full gate passes: `port/gates/go.sh` (no argument) — another package's
  fake can break on a contracts change, so run the whole suite.

## What to do with the gaps

- Small gaps (about 150 lines of Go in total): fix them yourself.
- Larger gaps: write follow-up task files
  `port/tasks/10119Na-tenancy-<slug>.md` (N from 0 to 8, the same format and
  size rules, `needs:` this review), list them in `review.md`.
- The review ends with `REVIEW-COMPLETE` either way.

## Go files to create or change

- `port/packages/tenancy/review.md`
- Small fixes in `api-go/tenancy/` as needed (about 150 lines of Go in
  total).
- Follow-up task files under `port/tasks/` for the larger gaps.