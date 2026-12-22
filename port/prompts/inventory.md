You are the PHP analyst for the Go port described in docs/plans/go-port.md. Do not read that plan; everything you need is here.

Task: write an inventory of ONE Laravel PHP package, `api/packages/{{PKG}}`, to the file `port/packages/{{PKG}}/inventory.md`. This inventory is the only thing later agents will read before porting the package to Go, so it must be exact. Read-only analysis: create or edit no file other than that inventory.

Rules
- Report only what you read in the files. Never guess. If something is unclear, write it under "Unknowns".
- Give file paths relative to `api/packages/{{PKG}}` and line numbers where useful.
- Keep your context small. Read routes, models, migrations and service provider files in full. For large controllers, services and tests, search for `function ` and class names first and read only what you need. Do not read `vendor/`.
- Other packages live in `api/packages/<name>` with PHP namespace `Ulams\<Name>`. Look into them only to identify what a dependency is.

The inventory must contain exactly these sections, in this order:

## Summary
What the package does, in 3 to 6 sentences. Source lines and test lines.

## Routes
Table: method, path, controller@method, middleware, permission or policy checked.

## Models
Per model: table, columns with types (from migrations), relations (type and target model, naming the package it lives in), casts, soft deletes, scopes, observers.

## Migrations
Tables created or altered, in order.

## Services
Public classes other code calls: class, public methods with one line each, contracts/interfaces they implement.

## Events, listeners, jobs, commands, schedule
What is dispatched, what listens, queued jobs, artisan commands, scheduled tasks. For every job, queued listener (`ShouldQueue`) and `afterResponse` dispatch, add a column "durable or in-process" with a short reason, using the rules in `port/LARAVEL-GO-NOTES.md` section 7 "Durable or in-process" (read only that subsection).

## Cross-package dependencies
Table: other package, which of its classes are used, for what, and whether the use is a hard call, a model relation, an event, or only a type hint. Also list which packages use THIS package if you can see it cheaply.

## Third-party libraries
Non-Laravel libraries used and for what.

## Config, settings, permissions, translations
Config keys, settings registered, permission names, language files.

## Tests
Test files with the number of test methods each and what they cover. Note any that need external services.

## Proposed task split
Split the port into tasks. Each task reads at most 1,500 lines of PHP and names the exact files it covers. Follow the size rules in `port/TASK-FORMAT.md`: at most 4 routes per handlers task, infrastructure (HTTP clients, streaming, file processing) in its own task. Use these types: migrations+models, services, handlers+routes, jobs+listeners+commands, tests. Give each task a number, a type, its files with line counts, and what it depends on.

## Unknowns
Anything you could not determine.

End the file with a line that is exactly:
INVENTORY-COMPLETE

When the file is written, stop.
