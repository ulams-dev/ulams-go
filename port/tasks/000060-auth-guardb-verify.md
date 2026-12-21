needs: 000050 000060-auth-guarda
gate: port/gates/go.sh passport
mode: yolo
commit: feat(passport): verify Passport access tokens
---
Build `Verify` in `api-go/passport/` (Go package `passport`): the function that decides whether a bearer token issued today by Laravel Passport is acceptable for the current tenant. The middleware and HTTP behaviour come in task 000060-auth-guardc; this task is the verification logic and its tests. Task 000060-auth-guarda left the `AccessToken`/`Client` models and the `oauth_access_tokens`/`oauth_clients` migrations in place; use them.

PHP reference — Passport access tokens are RS256 JWTs with claims `aud` (client id), `jti` (token id), `sub` (user id), `scopes` (JSON array of strings), `exp`. They are signed with a private key stored per tenant, so tokens of one tenant are rejected by every other: see api/packages/tenancy/src/Services/TenantProvisioner.php lines 283-319 (`passportKeys`) and api/packages/tenancy/src/Models/Tenant.php lines 20-90 (the `passport_private_key`/`passport_public_key` encrypted columns). The Go side already maps them: `tenancy.Tenant.PassportPublicKey` is a `*crypt.Encrypted[string]` (api-go/tenancy/tenant.go lines 42-43). The token rows live in the tenant database table `oauth_access_tokens` (`id` = jti, `user_id`, `client_id`, `revoked`, `expires_at`).

Build `api-go/passport/verify.go`:
1. `Verify(ctx context.Context, tokenString string)` returning the user id and the scopes (the exact signature is yours to choose; document it). In order:
   - get the current tenant with `tenancy.From(ctx)`; parse its `PassportPublicKey` PEM as an RSA public key;
   - parse and verify the JWT with `github.com/golang-jwt/jwt/v5` (RS256, the tenant's public key; the module is already in go.mod);
   - check `exp` (missing or past is rejected);
   - look up the `oauth_access_tokens` row with `id` = `jti` in the tenant database; reject when the row is missing or `revoked`;
   - return `sub` as the user id and the `scopes` claim as a scope list.
   Every failure returns an error; task 000060-auth-guardc turns it into a 401.

Tests in `api-go/passport/verify_test.go` (the gate runs them): generate an RSA key pair in the test, sign tokens with `golang-jwt/jwt/v5`, and set the tenant's `PassportPublicKey` to the generated public key. The `tenancy.Tenant` values returned by `tenancytest.TwoTenants` carry no keys: set the key on the struct you pass to `tenancy.Run` and persist it on the tenant row so HTTP-driven requests see it too. See api-go/tenancy/tenancy_test.go and api-go/tenancy/connections_test.go for how tests create tenants and run code in a tenant context. Prove:
- a token signed with the test private key, with a matching unrevoked `oauth_access_tokens` row, is accepted: Verify returns the row's user id and scopes;
- an expired token (`exp` in the past) is rejected;
- a token whose row is `revoked` is rejected;
- a token signed with a different key (wrong signature) is rejected;
- a token of tenant A verified in tenant B's context (different public key) is rejected;
- a token whose `jti` has no row is rejected.

Before you stop, run the gate: port/gates/go.sh passport