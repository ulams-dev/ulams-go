needs: 101705
gate: port/gates/go.sh files
mode: yolo
commit: feat(files): port the access_to_directories event listeners
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `files` package's event listeners: seven synchronous listeners that
add or remove an `access_to_directories` entry on a user. The service
functions come from 101702; the directory-name constants from 101703.

## PHP to read (line counts verified with `wc -l`)

- `api/packages/files/src/Providers/EventServiceProvider.php` (85) — seven
  closure listeners registered with plain `Event::listen` in `boot()`. Each
  calls `addUserAccessToDirectory` or `removeUserAccessToDirectory` with a
  directory path built from `DirectoryNamesEnum` + `/` + the entity id.

| Event (package) | Action | Directory path | Ported to Go? |
|-----------------|--------|----------------|---------------|
| `Ulams\Auth\Events\AccountConfirmed` | add | `avatars/<userId>` | YES — `api-go/auth/events.go` |
| `Ulams\Courses\Events\CourseTutorAssigned` | add | `course/<courseId>` | no |
| `Ulams\Courses\Events\CourseTutorUnassigned` | remove | `course/<courseId>` | no |
| `Ulams\Webinar\Events\WebinarTrainerAssigned` | add | `webinar/<webinarId>` | no |
| `Ulams\Webinar\Events\WebinarTrainerUnassigned` | remove | `webinar/<webinarId>` | no |
| `Ulams\StationaryEvents\Events\StationaryEventAuthorAssigned` | add | `stationary-events/<id>` | no |
| `Ulams\StationaryEvents\Events\StationaryEventAuthorUnassigned` | remove | `stationary-events/<id>` | no |

About 85 lines in total.

## Durable or in-process (notes §7)

All seven are **in-process**: synchronous closure listeners in PHP, a fast
database update, no `tries`/`backoff`. Register them with `laravel.Listen`
(after the response) — there is no queue. Record each decision in
`deviations.md` as one line: PHP class, in-process, reason.

## Go files to create or change

- `api-go/files/listeners.go` — the listeners. Wire `AccountConfirmed` now
  (the event exists in `api-go/auth`); the other six events belong to the
  courses, webinar and stationary-events packages, which are NOT ported yet,
  so their listeners cannot be registered until those packages land. For each
  unported event, either leave a commented stub naming the event and the
  directory path, or record it under "Not yet ported" in `deviations.md` —
  decide and write the decision down.
- `api-go/files/package.go` — extend `Package.Register` with
  `app.Listeners(filesListeners...)` (the pattern in
  `api-go/auth/package.go` l.110). Register stays idempotent.
- `port/CONTRACTS.md` — add an exception row: `files` imports `app/auth` for
  the `AccountConfirmed` event type (auth imports no files code, so no cycle;
  the identity package already imports `app/auth`).
- `api-go/files/listeners_test.go` — the tests below.

## Routes, tables, JSON

No routes, no response JSON. Table: `users.access_to_directories` (the
listeners write it through the 101702 service functions).

## Tests

- An `AccountConfirmed` event for a user adds `avatars/<userId>` to that
  user's `access_to_directories` (dispatch with `eventtest.New(client)` and
  assert the column, the pattern in `api-go/auth` tests).
- The listener is registered and runs after the response (in-process, not
  queued).
- If a stub is left for an unported event, note that its test lands with the
  courses/webinar/stationary-events package.

## Deviations to record (append to port/packages/files/deviations.md)

- Each of the seven listeners: PHP class, in-process, reason (one line each,
  per notes §7).
- The six listeners whose events are not ported yet: "Not yet ported", naming
  the event and the package that will provide it.
- The `files` → `app/auth` import exception.