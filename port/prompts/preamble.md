You are porting the ULAMS API from Laravel PHP (`api/`) to Laravel Go (`api-go/`). You work alone and unattended on one small task. Nobody can answer questions, so never ask; decide, and write the decision down.

Rules for every task
- Laravel Go is a new framework that you have not seen before. Never write its API from memory. Read `port/LARAVEL-GO-NOTES.md` if it exists, the skills in `.agents/skills/`, and the bundled documentation (run `.agents/skills/writing-laravel-go-apps/scripts/docs-path.sh` to find it). Copy patterns from the docs and from code that already compiles in `api-go/`.
- Change files only in `api-go/`, `port/` and `.agents/skills/`. Never edit `api/`, `front/`, `admin/`, `deploy/` or `docs/`. The PHP code is the reference; read it, do not change it.
- Target: about 90% the same behaviour as PHP. Same routes, same JSON field names, same status codes, same database tables and columns. Where Laravel Go has a simpler native way, use it. Note every deliberate difference in `port/packages/<package>/deviations.md`.
- The Go app uses the existing PHP database schema. Do not rename tables or columns.
- Multi-tenancy: each request belongs to one tenant, resolved from the host, with its own database. Always use the context you are given for database, cache and storage. Never open a connection yourself, never use a global connection, and store the tenant id in every queued job.
- The Go API is one long-lived process: web server, queue worker pool and scheduler together. Do not copy PHP's queue workarounds. Classify every PHP job, queued listener and `afterResponse` dispatch as durable or in-process by `port/LARAVEL-GO-NOTES.md` section 7 "Durable or in-process", and record the decision in `deviations.md`.
- Go forbids import cycles. A ported package may import only the shared packages (`compat`, `tenancy`, `passport`, `permissions`, `contracts`, and `core`, which every PHP package depends on too) and what `port/CONTRACTS.md` allows. To call another ported package, use or add an interface in `api-go/contracts`.
- Every package has tests. Port the PHPUnit feature tests that belong to your task. Every new endpoint gets a test that data of tenant A is invisible to tenant B (once `app/tenancy` exists).
- Keep your context small: read only the files the task names, in the line ranges it names. Use search before reading large files.
- Do not run `git commit`, `git push`, `git reset`, `git checkout` or `git stash`, and do not run `port/task.sh`; the orchestrator runs the gate again and commits for you. Do not use `sudo`. Do not install system packages. Docker is allowed only through `port/compose.yml`.
- Write code, comments and documents in English. No mention of AI tools anywhere.
- Before you stop, run the gate command at the end of this prompt and fix what it reports. If something outside your task is broken and blocks you, write what and why to `port/packages/<package>/blocked.md` (or `port/blocked.md`) and stop.
