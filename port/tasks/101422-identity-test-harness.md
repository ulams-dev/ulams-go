needs: 101421
gate: port/gates/go.sh identity
mode: yolo
commit: test(identity): port the identity test harness — TestCase, the fake IdPs and the login/SCIM runners
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's test harness: the TestCase base, the in-memory
fake OIDC and SAML IdPs, and the three login/SCIM runner traits. This task
builds the harness the test tasks 101423-101429 use. Read
`port/LARAVEL-GO-NOTES.md` §12 and the `api-go/example/` test helpers first.

## PHP to read (line counts verified with `wc -l`)

- tests/TestCase.php (181)
- tests/Support/FakeIdp.php (209), FakeSamlIdp.php (313)
- tests/Support/RunsOidcLogin.php (93), RunsSamlLogin.php (84), RunsScim.php (85)

About 965 lines. The package code is tasks 101401-101421.

## What to build

- api-go/identity/testing/harness.go (or api-go/identity/identity_test helpers):
  the test app setup — seeds the auth and identity permissions, creates the
  admin/student/tutor roles, flushes the cache, pins SafeHttp to a fake
  resolver, binds the `identity.http_handler` seam to the fake IdPs, replaces
  the SpKeyGenerator with pre-generated key pairs, sets `app.frontend_url` and
  the trusted origins.
- api-go/identity/testing/fake_idp.go: the in-memory OIDC IdP (discovery,
  authorization, token, JWKS, userinfo endpoints) — no test needs an external
  service.
- api-go/identity/testing/fake_saml_idp.go: the in-memory SAML IdP (metadata,
  AuthnRequest, assertion signing, single logout).
- api-go/identity/testing/runners.go: the RunsOidcLogin, RunsSamlLogin and
  RunsScim helpers — the shared login and SCIM request flows the feature tests
  reuse.

## Tests

The harness is exercised by the test tasks 101423-101429; this task adds a
smoke test that the harness boots a tenant, seeds the permissions and roles,
and the fake IdPs answer a discovery and a metadata request.

## Deviations to record

- The `identity.http_handler` container binding becomes a SafeHttp fake the
  harness installs; production code always uses SafeHttp's default client.
- The categories and templates test providers (TestCase only) are faked or
  stubbed until those packages are ported.