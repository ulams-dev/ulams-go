needs: 101324
gate: port/gates/go.sh auth
mode: yolo
commit: feat(auth): port the admin token audit handlers (usage, audit, agent-audit)
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `auth` package's admin token audit handlers. Read
`port/LARAVEL-GO-NOTES.md` §3 and §12 first.

## Routes (from the inventory)

- GET `api/admin/tokens/{id}/usage` — TokenAdminController@usage, auth:api,
  throttle:60,1, ApiTokenPolicy@viewUsage.
- GET `api/admin/tokens/{id}/audit` — TokenAdminController@audit, auth:api,
  throttle:60,1, ApiTokenPolicy@viewAudit. The token's agent audit log.
- GET `api/admin/agent-audit` — TokenAdminController@agentAudit, auth:api,
  throttle:60,1, ApiTokenPolicy@manage. The whole agent audit log.

## PHP to read (line counts verified with `wc -l`)

- Http/Controllers/Admin/TokenAdminController.php (83) — read only the usage,
  audit and agentAudit method ranges.
- Http/Requests/Tokens/TokenUsageRequest.php (17), TokenAuditRequest.php (17),
  AgentAuditListRequest.php (27)
- Http/Resources/AgentAuditResource.php (36)

About 200 lines in total. The TokenUsage and the AgentAuditLog model are tasks
101305 and 101301; the policies are task 101309.

## JSON shapes

AgentAuditResource: the audit row's id, token_id, user_id, agent_name, client,
user_agent, method, route_name, path, route_params, status, dry_run,
idempotency_key, request_id, duration_ms, ip, created_at. Match the PHP field
names.

## What to build

- `api-go/auth/handlers_admin_token_audit.go`: the three handlers as
  `func(r *web.Request) *web.Response`; the input structs with `Rules()`; the
  policy checks; the responses through the compat envelopes. Register the
  routes in `api-go/auth/routes.go`.

## Go files to create or change

- api-go/auth/handlers_admin_token_audit.go, api-go/auth/routes.go (append),
  api-go/auth/resources.go (append)
- port/packages/auth/deviations.md — append

## Tests

Go feature tests: usage (the daily counters), audit (the token's audit rows),
agent-audit (the whole log, the filters). Plus the two-tenant isolation test —
the audit rows of tenant a are invisible to tenant b. The full 1:1 port of
tests/API/TokenUsageApiTest.php happens in task 101339.

## Deviations to record

- The agent audit log is append-only (the AgentAuditLog model).