# Plan: port the PHP API to Laravel Go, executed by Qwen4 on the gaming PC

Status: **approved by the owner on 2026-12-20** (Wave 0 and the pilot; see ADR 0104). Owner decision on 2026-12-20: Qwen4 on the PC does all of it, Wave 0 included, with no other machine involved (this overrides the recommendation in decision 6).
Written 2026-12-20.

## 1. Goal and scope

Rewrite `api/` (Laravel PHP) as a Laravel Go application, package by package. The work is
done by Qwen4 (Strata, 256k context) through Qwen Code on the gaming PC: one main agent
plus subagents. The owner only watches, through a browser and by attaching to the session.

Target fidelity, as set by the owner: about 90% of behaviour identical, the rest similar,
using what Laravel Go offers instead of copying PHP idioms.

Hard requirement: the result stays multi-tenant. Many domains hit one codebase, and each
domain is routed to its own database.

Out of scope: `front/`, `admin/`, the Node H5P service (`api/h5p`), the Node PDF service
(`api/pdf`), `adapt-builder`. They keep talking to the same REST API.

## 2. Facts this plan is built on

### 2.1 The PHP codebase (measured)

| Measure | Value |
|---|---|
| Packages in `api/packages` | 62 |
| Source PHP, without tests and migrations | 168,450 lines |
| Test PHP | 104,831 lines in 565 test files |
| `api/app`, `routes`, `config`, `database` | 12,747 lines |
| Route definitions | 595 |
| Models using `SoftDeletes` | 2 |
| OpenAPI annotations | none found |

Largest packages: `auth` 11.2k, `course-builder` 10.5k, `courses` 10.0k, `cart` 9.3k,
`living-course` 8.0k, `questionnaire` 6.3k, `topic-type-gift` 6.1k, `consultations` 5.5k.

**The dependency graph has one cycle of 30 packages (102k lines).** It contains `core`,
`auth`, `settings`, `courses`, `cart`, `tenancy`, `topic-types`, `templates`, `files` and
others. Go rejects import cycles at compile time, so this cycle has to be cut before any of
those packages can be ported. Outside the cycle: 3 packages below it (`ai`,
`przelewy24-php`, `shopping-cart`) and 31 above it.

### 2.2 Laravel Go (read from laravel.com/go/docs on 2026-12-20)

- **Beta**, branch `0.x`, first beta announced 2026-12-02. "Releases before 1.0 may include
  breaking changes." Requires Go 1.27. MIT. External PRs are not accepted.
- Compiles to a single binary with migrations and views built in.
- **A database is the only required service.** Queue, cache, locks and rate limits can all
  run on it. Redis is optional.
- **Packages**: a Go module that implements `laravel.Package` and is listed in
  `bootstrap/app.go`. Its `Register` adds routes, migrations, commands, jobs, listeners.
  This maps one to one onto our 62 packages.
- Registration is explicit. A listener that is not listed is silently ignored.
- Per-tenant databases are a documented pattern: open a pool with `db.Open`, keep it in a
  mutex-guarded map, and put it on the request with `conn.Context(ctx)`.

What Laravel Go does **not** have, and we use today:

| Missing | What we use in PHP | Plan |
|---|---|---|
| Official multi-tenancy | `gecche/laravel-multidomain` + `packages/tenancy` | Own `tenancy` package, see section 4 |
| API token issuance, OAuth2 server, JWT | `laravel/passport` | Own request guard and token issuer that read and write the existing Passport tables and keys |
| Roles and permissions | `spatie/laravel-permission` | Own `permissions` package on the existing tables |
| Soft deletes | Eloquent `SoftDeletes` | Small helper; only 2 models need it |
| Localisation | 87 lang files | Own minimal translator |
| API Resource classes | Laravel resources | Plain structs with `json` tags |
| SMTP mail transport | SMTP via mailhog/provider | Not documented. Resend, SES and `log` are. Verify in Wave 0 |
| Migration guide from PHP | - | None exists |

### 2.3 The gaming PC (checked over SSH, read-only)

| Item | State |
|---|---|
| OS, CPU, RAM | Windows 11 Home, Ryzen 5 1600 (6 cores, 12 threads), 48 GB |
| Disk | C: 183 GB free, D: 64 GB free |
| Docker | **Present inside WSL2**: Ubuntu 24.04, Docker Engine 29.1.3, service active. Not installed on Windows itself |
| WSL2 limits | 23 GB RAM (default half of host), 12 threads, no `.wslconfig` |
| In WSL already | `git`, `tmux`, `docker` |
| Missing in WSL | Go, Node (so no Linux Qwen Code), PHP, `kubectl` |
| On Windows | Qwen Code 0.29.8, OpenCode, Node, Git, Tailscale |
| Kubernetes | None. Not needed for the port |

### 2.4 Qwen Code (read from its docs)

- Subagents are Markdown files in `.qwen/agents/` with `name`, `description`, `model`,
  `tools`, `maxTurns`. A named subagent starts with a **fresh context window**.
- Headless: `qwen -p`, `--yolo`, `-o stream-json`, `--max-session-turns`,
  `--max-wall-time`, `--max-tool-calls`. Exit 53 = turn cap, 55 = time or tool budget.
- Context: `contextWindowSize` in the provider entry, `context.autoCompactThreshold`
  (default 0.85).
- Skills in the open `SKILL.md` format load from `.qwen/skills/` **and `.agents/skills/`**.
- `qwen serve`: an HTTP daemon with a browser Web Shell (chat, diffs, tool calls). A second
  client on the same workspace attaches to the same session. Marked experimental. Binds to
  `127.0.0.1:4170`.

## 3. Answer to "can it all run on the PC while I only watch": yes

| Need | How |
|---|---|
| Work runs on the PC | Everything inside WSL2 Ubuntu: repo clone, Go, Qwen Code, Docker services, in a `tmux` session that survives disconnects |
| View through www | `qwen serve` Web Shell on `127.0.0.1:4170`, reached from the Mac with `ssh -N -L 4170:127.0.0.1:4170 gaming`. No port is opened on the PC |
| Progress at a glance | A static `port/status.html` rebuilt after every task (queue, done, parked, pass rates, tokens), served on loopback next to it |
| Attach to the session | `ssh gaming -t "wsl tmux attach -t port"`, or a second browser tab on the daemon |

I read "Code Attach" as attaching to the running coding session. If it meant Claude Code
Remote Control (claude.ai/code): that only attaches to a Claude Code session, not to Qwen
Code. It would be usable for an optional Claude supervisor session on the PC.

One limitation: a headless `qwen -p` run is a separate process and cannot be attached to.
So the loop either drives the daemon over its REST API (attachable, experimental) or runs
headless inside `tmux` with logs on the status page (robust). The pilot picks one.

### PC changes this needs (shown here first, none applied)

1. Install inside WSL: Go 1.27, Node 22, Qwen Code (Linux build), the `laravel` installer.
2. Create `%USERPROFILE%\.wslconfig`: `networkingMode=mirrored` so WSL reaches Strata on
   `127.0.0.1:8090` without Strata listening on a public interface; `memory=28GB`;
   `vmIdleTimeout=-1` so WSL does not stop when nobody is attached. Needs `wsl --shutdown`
   once, not a PC restart.
3. Qwen Code provider entry: `contextWindowSize` 250000, request timeout raised from the
   120 s default, `agents.defaultBackground` off so subagents run one at a time (Strata
   serves one request at a time).
4. No Strata restart, no opened ports, no change to `OLLAMA_HOST`.

## 4. Multi-tenancy design

Today: `gecche/laravel-multidomain` picks `.env.<host>` per request. Each tenant has its own
Postgres database and role, its own S3 bucket, a Redis prefix, its own `APP_KEY` and
Passport keys. Workers and the scheduler are started once per domain. The `tenants` table
in the platform database already stores `db_name`, `db_user`, `db_password`, `app_key`,
the Passport keys, `bucket`, `redis_prefix`, `status`.

Target, same isolation model, no env file per tenant:

| Concern | Go design |
|---|---|
| Resolve | Middleware reads `X-Forwarded-Host`, then `Host`, and looks the host up in a registry loaded from the platform `tenants` table (in memory, refreshed on a short timer and on tenant commands). Unknown host: 404, never the platform |
| Database | One pool per tenant from `db.Open`, kept in a mutex-guarded map with a small `MaxConnections` and idle eviction. The pool goes on the request with `conn.Context(ctx)`; models, queries and transactions follow it |
| Cache, locks, rate limits | `database` store on the tenant connection, so they are isolated by the database itself |
| Queue | One queue on the platform database. Every job carries the tenant id; a job middleware resolves the tenant and sets the connection before `Handle`. One worker pool instead of one process per tenant |
| Scheduler | One `schedule:run`; tenant tasks loop over the registry. `OnOneRunner` guards replicas |
| Storage | One disk per tenant built with `storage.Build`, same buckets as today |
| Secrets | `app_key` and Passport keys read from the `tenants` row |
| Commands | `tenant:create`, `tenant:migrate`, `tenant:list`, `tenant:delete` with the same resumable provisioning steps as `TenantProvisioner` |
| H5P service | It reads `.env.<host>` files today. The Go app keeps a `h5p:export-config` command that writes the same files, so the Node service does not change |

Rules every ported package follows, enforced by the reviewer and by tests:

1. No package opens a database connection or reads a global connection. It uses the
   context it is given.
2. Every job stores the tenant id.
3. Every new endpoint gets a tenant isolation test: data created under tenant A is not
   visible under tenant B (already a project non-negotiable).

Risk to watch: tenants x pool size against Postgres `max_connections`. Start with a pool of
5 and idle eviction; add PgBouncer only if measurements demand it.

### 4.1 One process: web, queue and scheduler (decision 2026-12-21)

The Go API is one long-lived process. PHP split the API into php-fpm, Horizon, per-tenant
queue workers and a scheduler loop only because a PHP request cannot keep working after its
response. The port removes that limit instead of copying it:

- One binary runs the HTTP server, the queue worker pool for all tenants and the scheduler
  loop, each in its own goroutine. Two config flags can switch the worker or the scheduler
  off when the API runs as several replicas; the scheduler keeps a one-runner lock.
- Every PHP job, queued listener and `afterResponse` dispatch is classified as **durable**
  or **in-process**. Durable work (entitlements from order events, mail, webhooks, LLM
  generation, H5P/SCORM/file processing, anything that retries) goes to the queue in the
  platform database, so it survives restarts and deploys. In-process work (cache, counters,
  rebuildable logs, index updates, broadcasting, fan-out) runs in goroutines or
  after-response listeners, bound to the tenant, with no queue.
- Graceful shutdown drains HTTP, running jobs and in-process work before exit.
- Rules for agents: `port/LARAVEL-GO-NOTES.md` section 7 "Durable or in-process"; Wave 0
  task `000120-one-process` builds the start-up and the tenant-bound background helper.

## 5. Migration strategy: strangler on the same databases

- New code lives in `api-go/` next to `api/`, so agents can read the PHP source.
- The Go app adopts the **existing schema**. Its baseline migration is generated from the
  current schema, so PHP and Go run against the same tenant databases at the same time.
- Caddy routes by path prefix: ported route groups go to Go, the rest stays on PHP. A
  package is cut over when its gates pass, and can be routed back in one line.
- Tokens stay valid across both: Go verifies the Passport JWTs with the tenant's public key
  (the Node H5P service already does this) and issues compatible ones.
- The PHP app is deleted only after the last package is cut over.

The 30-package cycle is cut with a `contracts` Go package: interfaces, shared ids and
events. Packages import `contracts`, never each other across a cycle edge. Cross-package
model relations become id fields plus a service interface.

## 6. Agents and the 250k context limit

### 6.1 Principle

No agent ever holds more than one small task. All state lives on disk and in git, so any
session can die and the next one continues. The outer loop is a plain shell script, not a
model: the model never has to remember what comes next.

```
port/run.sh  (shell loop, in tmux)
  └─ picks next package from port/queue.json
      └─ qwen main agent "orchestrator", one fresh session per package
          ├─ php-analyst       inventory + task files           (read-only)
          ├─ contract-recorder golden request/response fixtures (runs PHP in Docker)
          ├─ go-porter         one task file -> Go code
          ├─ go-tester         ports the PHPUnit tests of that task
          ├─ fixer             failing gate output -> fix, max 3 tries
          └─ reviewer          diff against PHP + rules checklist (read-only)
```

Each subagent is a file in `.qwen/agents/` with an allowlist of tools and `maxTurns`.
The orchestrator only reads task files and progress, delegates, and records results. It
never reads PHP or Go source itself.

### 6.2 Task size rules

| Rule | Limit |
|---|---|
| PHP source a task may read | 1,500 lines (about 20k tokens) |
| Go output per task | about 600 lines, one commit |
| Contract and interface context | only the `contracts` files the task names |
| Target peak context per subagent | under 100k tokens, auto-compact threshold 0.6 |
| Budgets per run | `--max-session-turns`, `--max-wall-time`, `--max-tool-calls` |
| Failures | 3 fixer attempts, then the task is parked in `port/parked.md` and the loop moves on |

Standard task types per package: `inventory`, `migrations+models`, `services` (split by
class group), `handlers+routes` (split by controller), `jobs+listeners+commands`, `tests`
(split by test file group), `review`. A 10k-line package becomes about 20 tasks; a
1k-line package about 5.

Estimated volume: about 140 implementation tasks, 70 test tasks and 124 inventory and
review tasks, so **roughly 300 to 400 tasks** before retries.

Measured after the pilot and `core` (2026-12-22): small packages took 1.5 to 3.5 hours with
one attempt per task, but `101005-core-http` (four routes plus services, an SSRF-guarded
client and an SSE stream in one task) needed six attempts. `port/TASK-FORMAT.md` now caps
handler tasks at 4 routes, gives infrastructure its own task, and lets a review hand large
gaps to follow-up tasks. After three watchdog interruptions the loop sends a task to the
supervisor, which can split it.

### 6.3 Files on disk

```
port/
  queue.json            ordered packages with status
  status.html           generated dashboard
  parked.md             tasks that need a human or a stronger model
  packages/<name>/
    inventory.md        routes, models, services, events, jobs, external libs, cross-package calls
    tasks/NN-<type>.md  one small task each: inputs (file + line ranges), outputs, gate
    fixtures/           recorded request/response pairs from the PHP app
    deviations.md       where Go behaves differently on purpose
    progress.md         task status, attempts, tokens, time
```

### 6.4 Gates (run by scripts and hooks, never judged by the model)

1. `go build ./...` and `go vet ./...`.
2. Ported tests for the package pass.
3. Contract replay: the recorded PHP request/response pairs are replayed against Go and
   compared on status code and JSON shape (keys and types, not values). **Pass mark: 90% of
   cases per package**; every failing case is listed in `deviations.md`.
4. Tenant isolation test passes for every endpoint.
5. Reviewer verdict has no blocking finding.

Fixtures are recorded by a middleware in the PHP test environment that dumps every
request/response pair while the existing PHPUnit suite runs. No OpenAPI spec exists, so
this is the only machine-readable contract.

### 6.5 Skills

| Skill | Source | Note |
|---|---|---|
| 8 official Laravel Go skills (writing apps, database and models, validation, auth, queues and workflows, testing, inertia, upgrading) | Shipped in `.agents/skills/` by `laravel new --go` | Qwen Code loads this path natively. Version-matched docs are bundled in the Go module |
| `laravel-docs` | `laravel.com/.well-known/agent-skills/index.json`, plus `llms.txt` and `.md` pages | For doc lookups |
| Laravel Boost (PHP) | `composer require laravel/boost --dev` | Optional, for the analyst: schema and route tools over MCP. Adds a dev dependency, so it needs approval |
| General Go skills (`samber/cc-skills-golang` and similar) | Third party | Not verified. Read before installing; skip if they conflict with Laravel Go conventions |
| `porting-ulams-package`, `ulams-tenancy-go`, `ulams-compat` | Written by us in Wave 0 | The procedure, the tenancy rules, and the helpers for tokens, permissions, soft deletes, response envelope |

Qwen4 has never seen Laravel Go (it is three weeks old), so the bundled docs and skills
are the only source of truth for the API. Tasks must tell the agent to read them, not to
guess.

## 7. Waves

| Wave | Content | Size |
|---|---|---|
| 0. Foundation | Skeleton app, `tenancy`, `contracts` (cut the cycle), token guard and issuer, `permissions`, compat helpers, test harness, fixture recorder, contract replayer, loop script, agents, skills, dashboard | new code |
| Pilot | `tags`, `pages`, `bookmarks_notes` | 3.8k lines |
| 1. Kernel | `core`, `settings`, `auth`, `files`, `uploads`, `model-fields`, `categories`, `translations`, `templates`, `notifications`, `images`, `dictionaries` | about 30k |
| 2. Courses | `courses`, `topic-types`, `topic-type-*`, `h5p`, `scorm`, `laravel-scorm`, `cmi5`, `lrs`, `course-access`, `courses-import-export`, `interactive`, `liascript`, `adapt`, `video` | about 40k |
| 3. AI | `ai`, `course-builder`, `living-course`, `demo` | about 21k |
| 4. Commerce | `cart`, `shopping-cart`, `payments`, `przelewy24-php`, `vouchers`, `invoices`, `commerce`, `assign-without-account` | about 22k, see decision 2 |
| 5. Events and integrations | `consultations`, `consultation-access`, `webinar`, `stationary-events`, `jitsi`, `youtube`, `pencil-spaces`, `mattermost`, `mailerlite`, `bulk-notifications`, `questionnaire`, `tasks`, `csv-users`, `lti`, `reports`, `templates-email`, `templates-pdf`, `templates-sms`, `example-plugin` | about 45k |

**Go/no-go after the pilot.** The pilot measures tokens and hours per 1,000 lines, the
first-pass gate rate and the parked rate. If more than a third of pilot tasks end parked,
stop and rethink before spending weeks of GPU time.

Time: unknown until the pilot. A rough guess, assuming about 50 tokens/s and a 5 to 10x
overhead for reading, retries and tests: several weeks of continuous running for all
waves. This is an assumption, not a measurement.

## 8. Third-party PHP libraries and Go candidates

Each one is confirmed in its own task, with licence and maintenance checked, before use.

| PHP | Used by | Go candidate |
|---|---|---|
| `laravel/passport` | auth | own guard and issuer with `golang-jwt` |
| `spatie/laravel-permission` | everywhere | own package on the same tables |
| `laravel/socialite` | auth | built-in social login (Google, GitHub, Microsoft); others by hand |
| `maatwebsite/excel` | 8 packages | `excelize` |
| `barryvdh/laravel-dompdf` | invoices | existing Node PDF service |
| `smalot/pdfparser` | course-builder, topic-types | a Go PDF text extractor, or the PDF service |
| `pbmedia/laravel-ffmpeg` | video, core, topic-types | call the `ffmpeg` binary |
| `intervention/image`, image optimizer | images | `imaging` |
| `packbackbooks/lti-1p3-tool` | lti | **no mature Go library found; write on JWT/JWKS. Highest-risk package** |
| `omnipay/stripe` | payments | `stripe-go` |
| `anthropic-ai/sdk` | ai | official Go SDK |
| `google/apiclient`, `kreait/laravel-firebase` | youtube, bulk-notifications | official Google and Firebase Go clients |
| `qferr/mjml-php` | templates-email | a Go MJML renderer if one holds up, else keep the MJML container |
| `ezyang/htmlpurifier` | templates | `bluemonday` |
| `opis/json-schema` | ai, interactive, living-course | `santhosh-tekuri/jsonschema` |
| `league/html-to-markdown` | living-course | `html-to-markdown` |
| `twilio/sdk`, `tzsk/sms` | no usage found | drop |

## 9. Can the stack shrink: yes

Production today (`deploy/vps-cloudflare/compose.yml`): 10 containers, 11 with MinIO.
Kubernetes (generated by `front/cli/src/stack/kubernetes.ts`): 10.

| Service | After the port | Why |
|---|---|---|
| `api` (php-fpm + Horizon + per-tenant workers + scheduler under supervisor) | **One Go binary** | Web, queue worker and scheduler ticks in one image; one worker pool for all tenants |
| `valkey` | **Removable for the API** | Queue, cache and locks move to Postgres. The H5P service references Redis in 10 source files; check whether it can run without it before removing the container |
| `mjml` | **Removable if a Go renderer passes** | Otherwise it stays |
| `soketi` (dev) | **Removed** | Laravel Go includes a Reverb server |
| `mailhog`, `adminer` (dev) | Optional | `log` mailer for dev |
| `postgres`, `caddy`, `h5p`, `pdf`, `web`, `admin` | Stay | |
| `cloudflared`, object storage | Stay where used | Not needed with external S3/R2 |

Result: production goes from 10 to **7 containers** (8 if MJML stays), local dev from 15 to
about 8. Fewer processes too: per-tenant queue workers disappear.

For the port itself the PC runs: Postgres, MinIO, H5P, and the PHP API with Valkey as the
oracle for fixtures. Kubernetes is not needed on the PC.

## 10. Risks

| Risk | Mitigation |
|---|---|
| Laravel Go is a three-week-old beta with breaking changes | Pin the version; upgrade only between waves with the official upgrade skill |
| Qwen4 does not know the framework | Bundled docs and skills; small tasks; compile and test gates |
| Local model quality on the large packages | Pilot gate; parked list; optional stronger-model review of parked tasks |
| Wave 0 mistakes spread to all 62 packages | Wave 0 is split into small gated tasks with two-tenant isolation tests; the owner can review it at any time on the branch |
| 30-package cycle | `contracts` package in Wave 0 |
| LTI 1.3 without a library | Port last; keep on PHP behind Caddy if it fails |
| No SMTP transport documented | Verify in Wave 0; fall back to SES/Resend or a small SMTP mailer |
| Throughput | Measure in the pilot before committing to all waves |
| The roadmap stalls while the port runs | Decision 1 |

## 11. Conflicts with the current spec

`CLAUDE.md` and `docs/ROADMAP-PROMPT.md` say: follow existing package patterns as composer
packages, existing tests stay green, H5P and SCORM behaviour unchanged. A Go port with a
90% fidelity target changes all three. Approving this plan means an ADR
("Port the API to Laravel Go") and a spec edit, both of which need the owner's decision.

## 12. Decisions needed from the owner

1. **Roadmap.** Does feature work on the PHP API freeze during the port, or continue in
   parallel (then every merged PHP change must be re-ported)? Recommended: freeze packages
   as their wave starts.
2. **Commerce.** The spec moves commerce to Sylius. Port `cart`, `payments`, `vouchers`,
   `invoices`, `shopping-cart`, `przelewy24-php` (about 20k lines), or retire them?
   Recommended: do not port; keep on PHP until Sylius replaces them.
3. **Packages to drop.** Candidates: `mattermost`, `mailerlite`, `pencil-spaces`,
   `templates-sms`, `example-plugin`. Each dropped package saves tasks.
4. **Strangler on the same schema** (recommended) or a big-bang switch with a data
   migration.
5. **Location**: `api-go/` during the port, renamed to `api/` at the end.
6. **Wave 0 author.** The request is that Qwen4 does everything. Recommended exception:
   tenancy, the token guard and `contracts` are designed and reviewed with a stronger model
   and the owner, then Qwen4 ports the packages. Errors there multiply by 62.
   **Decided 2026-12-20: no exception. Qwen4 does Wave 0 too.**
7. **PC changes** in section 3: approve the `.wslconfig` and the installs.
8. **Fidelity gate**: is 90% of recorded cases matching on status and JSON shape the right
   pass mark?

## 13. Running unattended: never stops, Qwen supervises and intervenes

### 13.1 Three layers, because a model cannot rescue itself while it hangs

| Layer | What it is | What it guarantees |
|---|---|---|
| 1. Service | `ulams-port.service`, a systemd unit in WSL with `Restart=always` that runs `port/start.sh` (tmux) | The watchdog comes back after a crash, an out-of-memory kill or a WSL restart |
| 2. Orchestrator | One Qwen session on the local `qwen serve` daemon, "port: orchestrator N", with `port/prompts/orchestrator.md`. It hands each work item to the `port-worker` subagent (`.qwen/agents/port-worker.md`, fresh context) and drives `port/task.sh next / prepare / finish / decide` | Work is chosen, delegated, checked and committed; visible live in the Web Shell |
| 3. Watchdog | `port/run.sh`, plain shell, checks the orchestrator every minute | A new orchestrator starts when the last one stopped, errored or made no `task.sh` call for 100 minutes. This is not a model, so it works when the model is stuck |

Gates stay scripts: `task.sh finish` runs the task's gate and commits only when it exits 0, so
the model never declares its own success. After 12 work items `task.sh next` answers
`HANDOFF`; the orchestrator stops and the watchdog starts a fresh one, which keeps its context
small. When the gate fails three times, `finish` answers `SUPERVISE` with a dossier, the
orchestrator runs the worker in the supervisor role (`port/prompts/supervisor.md`), and
`task.sh decide` applies its retry, split or park decision. If the daemon is down, the
watchdog runs the same orchestrator prompt headless with `qwen -p`.

This is the layout that worked for the doom2-clone port (orchestrator session plus
milestone-worker subagent), with one change taken from its report: a model that is stuck
loops instead of stopping, so a script, not the model, restarts it.

"Never stops" means the queue never blocks. A task that cannot be fixed is parked and the
loop continues with the next task that does not depend on it. The run ends only when the
queue is empty.

### 13.2 What counts as stalled

| Signal | Detected by |
|---|---|
| `port/heartbeat` not touched for 20 minutes (the loop touches it on every tool call via a hook) | Watchdog |
| Exit code 53 (turn cap) or 55 (time or tool budget) | Loop |
| The same gate fails 3 times in a row | Loop |
| No new commit and no change in the working tree after a finished run | Loop |
| The same tool call repeated 5 times in the stream log | Loop |
| Strata does not answer `GET /v1/models` | Loop: waits with backoff up to 30 minutes between tries, forever. It never restarts Strata |

### 13.3 How the supervisor intervenes

The loop starts a fresh Qwen session with the `supervisor` agent and a small dossier: the
task file, the last 200 log lines, the failing gate output, `git diff --stat`, and the
attempt history. The supervisor does not edit code. It writes one decision to
`port/packages/<name>/tasks/NN.decision.json`, and the loop executes it:

| Decision | When | Loop action |
|---|---|---|
| `retry_with_hint` | The agent misread the task or a framework API | Reset the working tree, rerun with the hint appended |
| `split` | The task was too big for the context | Replace it with 2 to 4 smaller task files |
| `add_prerequisite` | Something it depends on is missing (a `contracts` interface, a helper) | Insert a new task before it |
| `relax_fixture` | A recorded case cannot match by design | Add the case to `deviations.md`, rerun the gate |
| `park` | None of the above worked | Write the reason to `port/parked.md`, move on |

Limits: 2 interventions per task, then `park` is forced. If every remaining task of a
package depends on a parked one, the whole package is parked and the next package starts.
A parked item is the only thing that ever waits for a human.

### 13.4 Keeping the PC itself alive (Windows changes, to approve first)

1. `.wslconfig`: `vmIdleTimeout=-1` (already in section 3).
2. A Task Scheduler entry at boot that runs `wsl -d Ubuntu-24.04 --exec /bin/true`, so WSL
   and the service start without a login session.
3. Power plan: sleep and hibernate off while on AC.
4. Windows Update active hours set so it does not reboot mid-run. After a reboot the
   service resumes by itself, but Strata has to be up; the loop waits for it.

### 13.5 Commands

On the PC, inside WSL, once:

```
sudo systemctl enable --now ulams-port.service ulams-port-watchdog.timer
```

From the Mac:

```
ssh -N -L 4170:127.0.0.1:4170 -L 4171:127.0.0.1:4171 gaming   # 4170 Web Shell, 4171 status page
ssh gaming -t "wsl tmux attach -t port"                        # attach; detach with Ctrl-b d
ssh gaming "wsl systemctl status ulams-port"                   # is it running
ssh gaming "wsl sudo systemctl stop ulams-port"                # stop on purpose
ssh gaming "wsl port/unpark.sh <package> <task>"               # send a parked task back to the queue
```

To intervene by hand: attach, or edit the task file or add a hint file next to it. The loop
picks the change up on the next attempt. Nothing needs a restart.

### 13.6 What the owner sees

`port/status.html`: current package and task, tasks done / queued / parked, interventions
with their decisions, gate pass rates, tokens and hours per package, last heartbeat, Strata
state. Optional: a push message when a package is parked or a wave finishes.

## 14. First steps after approval

1. ADR and spec edit.
2. PC setup (section 3), verified by running one Qwen Code task against Strata from WSL.
3. Wave 0, reviewed by the owner.
4. Pilot on three small packages, with the measured numbers reported.
5. Go/no-go for Waves 1 to 5.
