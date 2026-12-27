needs: 101420
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the identity wiring — commands, event, service provider, config and routes
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's wiring: the two scheduled commands, the
SamlMetadataNeedsAttention event, the service provider (config, rate limiters,
route loading, migration loading, command and schedule registration) and the
config file. Read `port/LARAVEL-GO-NOTES.md` §7 (jobs, scheduler, events) and
§8 (config) first.

## PHP to read (line counts verified with `wc -l`)

- src/Console/PruneIdentityCommand.php (24), RefreshMetadataCommand.php (39)
- src/Events/SamlMetadataNeedsAttention.php (15)
- src/UlamsIdentityServiceProvider.php (47)
- src/config.php (64)
- src/routes.php (80)

About 269 lines. The services and handlers are tasks 101402-101420.

## What to build

- api-go/identity/commands.go: `identity:refresh-metadata {--provider=}` and
  `identity:prune` as `laravel.Command`s. The refresh command fetches IdP
  metadata over HTTP and writes certificates/audit rows; the prune command
  deletes expired saml_replays rows and identity_sessions older than 60 days.
- api-go/identity/events.go: the SamlMetadataNeedsAttention event (providerId,
  slug, reason) as an event struct dispatched with event.Dispatch.
- api-go/identity/package.go (extend): Register registers the config
  (`ulams_identity`), the two rate limiters (`ulams-identity` per IP at
  public_rate_limit/min, `ulams-identity-admin` per user at admin_rate_limit/
  min), the routes, the migrations, the commands and the schedule
  (`identity:refresh-metadata` daily at `saml.metadata_refresh_at` '03:30',
  `identity:prune` daily at '03:50', both withoutOverlapping).
- api-go/identity/config.go: the config defaults (enabled, max_providers 10,
  oidc.*, saml.*, scim.*, allow_insecure_urls, public_rate_limit 30,
  admin_rate_limit 60) read through the config helper / config.Env.
- api-go/identity/routes.go (finalise): the full route table from the
  inventory, with the `config('ulams_identity.enabled')` guard on the public
  sign-in and SCIM groups.

## Durable or in-process

The two commands are scheduled tasks, not queue jobs — register them with the
scheduler (DailyAt, withoutOverlapping). SamlMetadataNeedsAttention is
dispatched synchronously in-process (no listener). Record the classification
in port/packages/identity/deviations.md.

## Contracts

No new contracts interface. The config reads the env values; the rate limiters
use the framework rate limiter.

## Tests

Go tests (package identity_test) covering the wiring: the config defaults, the
two rate limiters, the schedule registration, and the prune command (deletes
expired replay rows and old sessions). The full feature tests are ported in
tasks 101423-101429.

## Deviations to record

- The two commands are scheduled tasks registered with the scheduler, not
  queue jobs.
- SamlMetadataNeedsAttention is dispatched with event.Dispatch and has no
  listener.