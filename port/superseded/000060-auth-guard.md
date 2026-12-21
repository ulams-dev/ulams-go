needs: 000050
gate: port/gates/go.sh passport
mode: yolo
commit: feat(passport): accept access tokens issued by the PHP API
---
Build `api-go/passport/` (Go package `passport`): a guard that accepts the bearer tokens issued today by Laravel Passport, so that the frontends work against Go and PHP at the same time.

PHP reference: Passport access tokens are RS256 JWTs with claims `aud` (client id), `jti` (token id), `sub` (user id), `scopes`, `exp`. They are signed with a private key that is stored per tenant (see the Passport key columns of the `tenants` table and how `api/packages/tenancy` loads them; search for `passport` in `api/packages/tenancy/src` and `api/packages/auth/src`). Token rows live in the tenant database table `oauth_access_tokens` (`id` = jti, `user_id`, `client_id`, `revoked`, `expires_at`).

Build:
1. `Verify(ctx, tokenString)`: verifies the signature with the current tenant's public key, checks `exp`, then checks that the `oauth_access_tokens` row exists and is not revoked. Returns the user id and scopes.
2. Middleware `passport.Auth`: reads `Authorization: Bearer`, verifies, loads the user from the tenant `users` table, stores it in the context; 401 JSON `{"message":"Unauthenticated."}` otherwise. `passport.User(ctx)` returns the user. Integrate with the framework's own auth so that the framework's "current user" helpers work, if the docs show a supported way.
3. Minimal `users`, `oauth_access_tokens` and `oauth_clients` models and test migrations with the PHP column names (read the PHP migrations; do not invent columns).
4. Use a maintained JWT library (`github.com/golang-jwt/jwt/v5`, MIT) and record the dependency and its licence in `port/DEPENDENCIES.md`.

Tests: a token signed in the test with a generated RSA key and a matching row is accepted; expired, revoked, wrong-signature, wrong-tenant (token of tenant A sent to host `b.test`) and missing tokens are rejected with 401.
