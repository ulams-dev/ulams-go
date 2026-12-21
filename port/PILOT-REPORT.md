# Pilot report — tags, pages, bookmarks_notes

Task 100400-pilot-report, written 2026-12-21. Sources: the `review.md` and
`deviations.md` of the three packages under `port/packages/`, `port/logs/loop.log`,
the gate outputs in `port/logs/*.gate`, the attempt records in `port/state/*.attempts`,
the file list of `port/parked/`, and the git history of `api-go/`.

## 1. Results per package

| | tags | pages | bookmarks_notes |
|---|---|---|---|
| Tasks | 6 (100100–100104, 100199) | 6 (100200–100204, 100299) | 7 (100300–100305, 100399) |
| Attempts per task | 1 each | 1 each | 1 each; 100303 took 2 |
| Gate failures | 0 | 0 | 1 (100303, attempt 1) |
| Supervisor interventions | 0 | 0 | 0 |
| Parked work items | 0 | 0 | 0 |
| Wall clock, plan → review | 1h38m (10:38–12:16) | 1h35m (12:16–13:51) | 3h17m (15:20–18:37) |
| Routes in the inventory | 6 | 7 | 8 |
| Routes ported | 6 | 7 | 8 |
| PHPUnit test methods | 9 | 21 | 45 |
| Tests ported and passing | 9 ports + isolation, model, service and seeder tests (28 Go test functions) | 21 ports + isolation, permission, model, service and seeder tests (36) | 45 ports + two isolation tests + service, migration, morph and seeder tests (60) |
| Deviations recorded | 21 | 22 | 25 |

All 19 tasks finished (they are in `port/done/`) and all three review tasks
(100199, 100299, 100399) passed the full-suite gate and found nothing missing:
every route, migration, model, service surface, permission, seeder, contract
and test the inventory names is ported, with the same paths, verbs, guards,
JSON field names and status codes as the PHP. Every package carries a
two-tenant isolation test covering all of its endpoints.

`loop.log` also shows an earlier package-level loop iteration (2026-12-20,
17:27–18:07) that reported rc 0 for tags, pages and bookmarks_notes before the
task-level orchestrator took over at 18:07. Every commit in `api-go/tags`,
`api-go/pages` and `api-go/bookmarksnotes` dates from 2026-12-21, one per task;
the package-level iteration produced no committed port code.

## 2. The one failure: 100303 attempt 1

The gate (`port/gates/go.sh bookmarksnotes`) builds, vets and tests; the vet
step covers the whole repository. Attempt 1 failed there:

    vet: tags/service_test.go:43:44: cannot use fakeCourses{…} … as contracts.Courses
    value in argument to contracts.Provide[contracts.Courses]: fakeCourses does not
    implement contracts.Courses (missing method TopicData)

Task 100303 added `TopicData` to the shared `contracts.Courses` interface and
supplied a fake for its own tests, but the pre-existing `fakeCourses` in
`api-go/tags/service_test.go` did not implement the new method. The worker's
own package was fine; another package's test fake broke the repo-wide vet.
The retry fixed `api-go/tags/service_test.go` (the commit 824deb2ce carries
the 10-line change) and passed. Nothing was parked, no supervisor was involved.

## 3. port/parked/

`port/parked/` holds one file, `.gitkeep`; the directory was created 2026-12-20
18:07 and nothing was ever parked in it. No work item and no inventory hit the
parking path: no task exhausted its attempts and no supervisor decision parked
anything.

## 4. Supervisor interventions

Zero for all 19 pilot tasks. `port/state/` holds an `.interventions` file only
for wave-0 task 000060-auth-guard, the only task the supervisor split (into
three, after three failed attempts). The orchestrator restarts in `loop.log`
(23:26, 01:07, 05:13, 09:31, 13:00, 14:36) are infrastructure events; the two
inside the pilot window added wall clock between and around the waves — the
13:00 idle restart fell between two pages tasks, and the 14:36 cancellation
hit 000110-one-process, the non-pilot task that runs between the pages and
bookmarks_notes waves (it passed on its second attempt at 15:20).

## 5. What went wrong repeatedly

Patterns that recurred across the three packages, each re-derived and
re-recorded independently:

1. **A shared contract change broke a fake in another package** — the 100303
   failure above. The gate vets the whole repo, but a worker only checks its
   own package. One occurrence, the only hard failure, and the most expensive
   to rediscover: it costs a full retry.
2. **The morph-alias map was written twice** — tags deviation 3 and bookmarks
   deviation 2 are the same local `morph.go` (alias map plus
   `canonicalMorphType` and `morphClassOf`) for the same reason: compat has
   no morph helper yet (`port/packages/compat/deviations.md`, "Not yet
   ported").
3. **The policy→middleware mapping and its 403-before-404 edge were
   re-derived three times** — tags 14, pages 13–14, bookmarks 14–15. PHP
   FormRequests run `findOrFail` inside `authorize()` before the Gate check,
   so a user without the permission gets a 404 for a missing id; the Go
   `permissions.Require` middleware answers 403 first. The accepted
   resolution (keep the middleware; the handler loads the row first when the
   user holds the permission; record the edge as a deviation) was written
   from scratch in pages and again in bookmarks.
4. **Migration schema defaults were decided per package** — pages 22 (Go
   columns NOT NULL where the recorded PHP table is nullable) and tags 6
   (`table.ID()` bigint where the PHP migration uses an integer id). Each
   package re-derived the guard/no-op reasoning and the model-pointer
   consequence.
5. **Swagger annotations were deferred four times** — tags 13, pages 12,
   bookmarks 13 and 21. The handling is consistent (operationIds recorded for
   a future OpenAPI task), but the same note is rewritten per package.
6. **Factories became struct literals three times** — tags 2, pages 2,
   bookmarks 1. Harmless and now a settled house pattern, still recorded each
   time.
7. **The demo-seeder rule was made explicit only after the fact** — tags 19
   deferred the demo seeder (it needs the unported courses package), pages 19
   implemented it (self-contained). The rule — implement when the seeder needs
   nothing beyond the package and shared models, defer with a deviation naming
   the contract method it needs when it depends on an unported package — is
   stated in the pages deviations text, not in the skill.

## 6. Changes applied in this task

To `.agents/skills/porting-ulams-package/SKILL.md`:

- §3, policy row: the 403-before-404 ordering caveat and the accepted
  resolution, so the edge is not re-derived per package (item 3).
- §3, morph row: the established local `morph.go` pattern and the plan to
  move it into compat (item 2).
- §5 checklist: a new item — a change to a `contracts` interface must update
  every fake in every package, and the full gate (`port/gates/go.sh`, no
  argument) must pass, because `go vet ./...` covers the whole repo (item 1).
- §5 checklist: a new item — the demo-seeder decision rule (item 7).
- §5 "What goes in deviations.md": Swagger/OpenAPI deferrals go under
  "Not yet ported" with the operationIds, once per package (item 5).

To `port/LARAVEL-GO-NOTES.md`:

- §4 Migrations: the schema builder's nullability and id-type defaults differ
  from Laravel's; read the PHP migration and the real table before deciding,
  nullable columns are pointers, the guard makes the migration a no-op against
  a PHP-migrated database, and the choice is recorded as a deviation (item 4).
- §13 Open points: the morph-helper status — compat has none yet, packages
  keep a local minimal copy, the compat port provides the shared helper and
  later packages use it instead of copying again (item 2).

PILOT-REPORT-COMPLETE