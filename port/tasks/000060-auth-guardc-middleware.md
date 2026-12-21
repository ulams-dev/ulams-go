needs: 000050 000060-auth-guardb
gate: port/gates/go.sh passport
mode: yolo
commit: feat(passport): accept access tokens issued by the PHP API
---
Build the middleware `passport.Auth` in `api-go/passport/` (Go package `passport`): it accepts the bearer tokens issued today by Laravel Passport on Go routes, so the frontends work against Go and PHP at the same time. Task 000060-auth-guarda built the models and migrations, task 000060-auth-guardb built `Verify`. This task turns them into HTTP behaviour.

Framework reference — read the "Stateless authentication" section of `docs/authentication.md` (find the docs with `.agents/skills/writing-laravel-go-apps/scripts/docs-path.sh` run from api-go/); the auth-and-authorization skill covers the same ground. It answers the open point in port/LARAVEL-GO-NOTES.md §12: a request guard is `func(r *web.Request) (*models.User, error)` returning nil, nil when the request cannot be authenticated; `auth.Via(guard)` runs it per request; afterwards `r.User[models.User]()` and `auth.User[models.User](ctx)` return the guard's user. `r.BearerToken()` reads the `Authorization: Bearer` header; `auth.Found` turns a model lookup into a guard result.

Build `api-go/passport/middleware.go`:
1. A request guard that reads `r.BearerToken()`, calls `Verify` (task 000060-auth-guardb) with the request context, loads the user from the tenant `users` table by id with `models.User`, and returns it; nil, nil when the token is missing or Verify fails.
2. `passport.Auth` — the middleware routes attach, built on `auth.Via` with that guard, so the framework's current-user helpers work. Unauthenticated requests must get status 401 with body `{"message":"Unauthenticated."}`; check what the framework's default 401 body is and make the middleware return exactly this JSON if it differs.
3. `passport.User(ctx)` returns the current user (`*models.User`), delegating to `auth.User[models.User](ctx)` since the docs say it sees the guard's user; if a compiling test shows otherwise, store the user in the passport package's own context value and return it from there. Record the outcome in `port/packages/passport/deviations.md` if it differs from the plan.

Tests in `api-go/passport/middleware_test.go`: add a minimal route protected by `passport.Auth` that returns the current user (routes live in api-go/routes/api.go; tests build a client with `tests.New(t)` and call `client.GetJSON` — see api-go/tests/feature/api_test.go and api-go/tenancy/tenancy_test.go), and prove over HTTP:
- a valid token (signed in the test with a generated RSA key, matching unrevoked `oauth_access_tokens` row, tenant `PassportPublicKey` set) reaches the handler and the current-user helpers return the user;
- a missing token gets 401 with body `{"message":"Unauthenticated."}`;
- expired, revoked, wrong-signature and wrong-tenant (token of tenant A sent to host `b.test`) tokens get the same 401.
Set the tenant keys before requests reach the registry cache, or call `tenancy.RegistryFrom(ctx).Forget(host)` after changing a tenant row.

Before you stop, run the gate: port/gates/go.sh passport